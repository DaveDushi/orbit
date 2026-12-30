package huddles

// sweep.go: the loop that keeps the huddles true without their clients: it removes participants that sent no
// heartbeat (a closed tab, a lost network) and counts the estimate of the egress that Cloudflare bills. Every server
// of a cluster runs it; each step is safe to run twice.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// The bit rates of the estimate, in bits per second for each receiver of a track. They are the limits the clients
// set (.ai/huddles.md), so the estimate is an upper bound.
var estimateBitsPerSecond = map[string]int64{KindAudio: 40_000, KindVideo: 400_000, KindScreen: 3_000_000}

// adapterBitsPerSecond is one listened microphone: 48 kHz, 2 channels, 16 bits, and a little for the packets.
const adapterBitsPerSecond = 1_600_000

// maxUsageGap is the longest time one step counts: after a longer stop of every server the rest is not counted.
const maxUsageGap = 5 * time.Minute

const sweepEvery = 5 * time.Second

// RunSweeper sweeps until ctx ends. An error of one round is logged and the next round tries again: a lock
// timeout or a database that is busy must not stop the server.
func (s *Store) RunSweeper(ctx context.Context) error {
	// Every 5 seconds: a ring ends about 30 seconds after it began.
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		if err := s.Sweep(ctx, time.Now()); err != nil && ctx.Err() == nil {
			level := slog.LevelWarn
			if db.IsTransientLockError(err) {
				level = slog.LevelInfo
			}
			slog.Log(ctx, level, "huddle sweep", "error", err.Error())
		}
	}
}

// Sweep is one round at now: stale participants go, and the estimate grows by the time since the last round.
func (s *Store) Sweep(ctx context.Context, now time.Time) error {
	// After a start (a deploy) the clients first need the time to send a heartbeat again.
	if now.Sub(s.started) > StaleAfter {
		stale, err := participantsWhere(ctx, s.db.Pool(), "p.last_seen_at < $1",
			timestamp.FromMillis(now.Add(-StaleAfter).UnixMilli()))
		if err != nil {
			return err
		}
		for _, p := range stale {
			if err := s.Remove(ctx, p, "timeout", nil, ""); err != nil {
				return err
			}
		}
	}
	if err := s.expireRings(ctx, now); err != nil {
		return err
	}
	if err := s.sweepNotes(ctx, now); err != nil {
		return err
	}
	return s.countUsage(ctx, now)
}

// countUsage adds the egress estimate of every live huddle since its usage_at. It reads first: with no huddle it
// writes nothing.
func (s *Store) countUsage(ctx context.Context, now time.Time) error {
	ids, err := s.liveHuddles(ctx, "h.usage_at <= $1", now.Add(-HeartbeatEvery).UnixMilli())
	if err != nil {
		return err
	}
	for _, huddleID := range ids {
		if err := s.settle(ctx, huddleID, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) liveHuddles(ctx context.Context, where string, args ...any) ([]id.ID, error) {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT h.id FROM huddles h WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []id.ID
	for rows.Next() {
		var huddleID id.ID
		if err := rows.Scan(&huddleID); err != nil {
			return nil, err
		}
		ids = append(ids, huddleID)
	}
	return ids, rows.Err()
}

// settle adds the egress estimate of one huddle from its usage_at to now, with the participants and tracks it has
// now. The sweeper calls it every round, and every change of a huddle (a join, a publish, an unpublish, a removal)
// calls it before the change, so each stretch of time is counted with the state it had.
func (s *Store) settle(ctx context.Context, huddleID id.ID, now time.Time) error {
	var usageAt, participants int64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT h.usage_at, "+
		"(SELECT COUNT(*) FROM huddle_participants p WHERE p.huddle_id = h.id) FROM huddles h WHERE h.id = $1",
		huddleID).Scan(&usageAt, &participants)
	if errors.Is(err, sql.ErrNoRows) || err == nil && usageAt >= now.UnixMilli() {
		return nil
	}
	if err != nil {
		return err
	}
	var bitsPerSecond int64
	if participants > 1 {
		tracks, err := s.db.Pool().QueryContext(ctx, "SELECT t.kind, COUNT(*) FROM huddle_tracks t "+
			"JOIN huddle_participants p ON p.id = t.participant_id WHERE p.huddle_id = $1 GROUP BY t.kind", huddleID)
		if err != nil {
			return err
		}
		for tracks.Next() {
			var (
				kind  string
				count int64
			)
			if err := tracks.Scan(&kind, &count); err != nil {
				tracks.Close()
				return err
			}
			// Each track goes to every other participant.
			bitsPerSecond += count * (participants - 1) * estimateBitsPerSecond[kind]
		}
		tracks.Close()
		if err := tracks.Err(); err != nil {
			return err
		}
	}
	// The listening agent (.ai/huddle-voice.md): each person's microphone also goes to Orbit as PCM, which Cloudflare
	// bills as egress.
	var listened int64
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM huddle_tracks t JOIN huddle_participants p "+
		"ON p.id = t.participant_id JOIN huddle_voices v ON v.huddle_id = p.huddle_id AND v.state = 'on' "+
		"WHERE p.huddle_id = $1 AND p.agent = 0 AND t.kind = 'audio'", huddleID).Scan(&listened); err != nil {
		return err
	}
	bitsPerSecond += listened * adapterBitsPerSecond
	// The claim: only the caller that moves usage_at counts this time (another server, or a change at the same moment).
	claimed, err := s.db.Pool().ExecContext(ctx, "UPDATE huddles SET usage_at = $1 WHERE id = $2 AND usage_at = $3",
		now.UnixMilli(), huddleID, usageAt)
	if err != nil {
		return err
	}
	if n, err := claimed.RowsAffected(); err != nil || n == 0 {
		return err
	}
	elapsed := min(now.Sub(time.UnixMilli(usageAt)), maxUsageGap)
	bytes := bitsPerSecond / 8 * elapsed.Milliseconds() / 1000
	if bytes <= 0 {
		return nil
	}
	_, err = s.db.Pool().ExecContext(ctx, "INSERT INTO huddle_usage (month, egress_bytes) VALUES ($1, $2) "+
		"ON CONFLICT (month) DO UPDATE SET egress_bytes = huddle_usage.egress_bytes + excluded.egress_bytes",
		month(now), bytes)
	return err
}

// settleNow is settle before a change of the huddle. A failure costs only a part of the estimate: it is logged, and
// the change goes on.
func (s *Store) settleNow(ctx context.Context, huddleID id.ID) {
	if err := s.settle(context.WithoutCancel(ctx), huddleID, time.Now()); err != nil {
		slog.Warn("huddle egress estimate", "error", err.Error())
	}
}
