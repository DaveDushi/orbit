package huddles

// sweep.go: the loop that keeps the huddles true without their clients: it removes participants that sent no
// heartbeat (a closed tab, a lost network) and counts the estimate of the egress that Cloudflare bills. Every server
// of a cluster runs it; each step is safe to run twice.

import (
	"context"
	"log/slog"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// The bit rates of the estimate, in bits per second for each receiver of a track. They are the limits the clients
// set (.ai/huddles.md), so the estimate is an upper bound.
var estimateBitsPerSecond = map[string]int64{KindAudio: 40_000, KindVideo: 400_000, KindScreen: 1_500_000}

// maxUsageGap is the longest time one step counts: after a longer stop of every server the rest is not counted.
const maxUsageGap = 5 * time.Minute

// RunSweeper sweeps until ctx ends. An error of one round is logged and the next round tries again: a lock
// timeout or a database that is busy must not stop the server.
func (s *Store) RunSweeper(ctx context.Context) error {
	ticker := time.NewTicker(HeartbeatEvery)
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
	return s.countUsage(ctx, now)
}

// countUsage adds the egress estimate of every live huddle since its usage_at. It reads first: with no huddle it
// writes nothing.
func (s *Store) countUsage(ctx context.Context, now time.Time) error {
	type live struct {
		id           id.ID
		usageAt      int64
		participants int64
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT h.id, h.usage_at, "+
		"(SELECT COUNT(*) FROM huddle_participants p WHERE p.huddle_id = h.id) FROM huddles h WHERE h.usage_at <= $1",
		now.Add(-HeartbeatEvery).UnixMilli())
	if err != nil {
		return err
	}
	var huddles []live
	for rows.Next() {
		var h live
		if err := rows.Scan(&h.id, &h.usageAt, &h.participants); err != nil {
			rows.Close()
			return err
		}
		huddles = append(huddles, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, h := range huddles {
		var bitsPerSecond int64
		if h.participants > 1 {
			tracks, err := s.db.Pool().QueryContext(ctx, "SELECT t.kind, COUNT(*) FROM huddle_tracks t "+
				"JOIN huddle_participants p ON p.id = t.participant_id WHERE p.huddle_id = $1 GROUP BY t.kind", h.id)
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
				bitsPerSecond += count * (h.participants - 1) * estimateBitsPerSecond[kind]
			}
			tracks.Close()
			if err := tracks.Err(); err != nil {
				return err
			}
		}
		// The claim: only the server that moves usage_at counts this time.
		claimed, err := s.db.Pool().ExecContext(ctx, "UPDATE huddles SET usage_at = $1 WHERE id = $2 AND usage_at = $3",
			now.UnixMilli(), h.id, h.usageAt)
		if err != nil {
			return err
		}
		if n, err := claimed.RowsAffected(); err != nil || n == 0 {
			if err != nil {
				return err
			}
			continue
		}
		elapsed := min(now.Sub(time.UnixMilli(h.usageAt)), maxUsageGap)
		bytes := bitsPerSecond / 8 * elapsed.Milliseconds() / 1000
		if bytes <= 0 {
			continue
		}
		if _, err := s.db.Pool().ExecContext(ctx, "INSERT INTO huddle_usage (month, egress_bytes) VALUES ($1, $2) "+
			"ON CONFLICT (month) DO UPDATE SET egress_bytes = huddle_usage.egress_bytes + excluded.egress_bytes",
			month(now), bytes); err != nil {
			return err
		}
	}
	return nil
}
