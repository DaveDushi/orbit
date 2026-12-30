package external

// External agents' push (external_push.rs): Orbit sends each input of an external agent with a Push URL to that
// URL, signed like chat webhook events (HMAC-SHA256 of `v0:{ts}:{body}` in X-Orbit-Signature and
// X-Slack-Signature), https on a public address only, no redirects, 3 s. The body is a Slack event_callback with
// event_id = Ev<input id>.
//
//   - Tries: at once, then after 10 s, 60 s and 5 min. A 2xx sets delivered_at and acknowledges the input. After
//     the last try the input stays for wait_for_messages and the card shows "push failing". Each try is claimed
//     with one UPDATE, so several servers on one database never send the same try twice.
//   - LogicPair (push_format = 'logicpair'): signed for LogicPair's automation trigger (X-LP-Timestamp,
//     X-LP-Signature, Idempotency-Key = event_id) with the secret LogicPair made. A 2xx sets delivered_at but does
//     not acknowledge the input: the routine reads it with wait_for_messages.
//   - Local receivers: ORBIT_AGENT_PUSH_ALLOW_LOCAL=1 lets the URL be http and local, development only.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// AllowLocalEnv is ALLOW_LOCAL_ENV.
const AllowLocalEnv = "ORBIT_AGENT_PUSH_ALLOW_LOCAL"

const (
	// MaxPushes are the sends of one input at most: the first, then one after each delay.
	MaxPushes = 4
	// leaseMillis: a claimed try that never ends (the server stopped) is due again after this long.
	leaseMillis = 30_000
	pushTick    = 2 * time.Second
	// maxDeliveries are the tries kept per agent for its card.
	maxDeliveries = 20
)

var retryDelaysMillis = []int64{10_000, 60_000, 300_000}

// AllowLocalFromEnv is allow_local_from_env: whether pushes may reach http and local URLs (development only).
func AllowLocalFromEnv(development bool) (bool, error) {
	value, set := os.LookupEnv(AllowLocalEnv)
	return allowLocal(value, set, development)
}

func allowLocal(value string, set, development bool) (bool, error) {
	value = strings.TrimSpace(value)
	switch {
	case !set || value == "" || value == "0":
		return false, nil
	case value == "1" && development:
		return true, nil
	case value == "1":
		return false, fmt.Errorf("%s lets external agents' pushes reach local addresses: it works only with ORBIT_ENV=development", AllowLocalEnv)
	}
	return false, fmt.Errorf("%s must be 1 or 0", AllowLocalEnv)
}

// Pusher runs the push loop.
type Pusher struct {
	service *Service
	appKey  *[32]byte
	sender  *chat.AgentPushSender
}

// NewPusher: without an app key no push is sent (the secrets cannot be read).
func (s *Service) NewPusher(appKey *[32]byte, allowLocal bool) *Pusher {
	return &Pusher{service: s, appKey: appKey, sender: chat.NewAgentPushSender(allowLocal)}
}

// Run is run_service: a round every 2 s until ctx ends. Never fatal: a locked or busy database is tried again on
// the next round.
func (p *Pusher) Run(ctx context.Context) error {
	ticker := time.NewTicker(pushTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					slog.Error("external agent push panicked", "panic", fmt.Sprint(r))
				}
			}()
			if _, err := p.RunRound(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("external agent push", "error", err.Error())
			}
		}()
	}
}

// RunRound is run_round: sends every due push once; the number delivered.
func (p *Pusher) RunRound(ctx context.Context) (int, error) {
	if p.appKey == nil {
		return 0, nil
	}
	database := p.service.db
	rows, err := database.Pool().QueryContext(ctx, "SELECT id, push_url, push_secret, push_since, push_format "+
		"FROM agent_profiles WHERE kind = 'external' AND deleted_at IS NULL AND push_url IS NOT NULL "+
		"AND push_secret IS NOT NULL")
	if err != nil {
		return 0, err
	}
	type agent struct {
		profileID id.ID
		url       string
		sealed    []byte
		since     int64
		logicpair bool
	}
	var agents []agent
	for rows.Next() {
		var raw, url, format string
		var sealed []byte
		var since sql.NullInt64
		if err := rows.Scan(&raw, &url, &sealed, &since, &format); err != nil {
			rows.Close()
			return 0, err
		}
		if profileID, err := id.Parse(raw); err == nil {
			agents = append(agents, agent{profileID, url, sealed, since.Int64, format == "logicpair"})
		}
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	// The agents in parallel (join_all), each one's inputs in order.
	type result struct {
		delivered int
		err       error
	}
	results := make(chan result, len(agents))
	for _, a := range agents {
		go func() {
			n, err := p.pushAgent(ctx, a.profileID, a.url, a.sealed, a.since, a.logicpair)
			results <- result{n, err}
		}()
	}
	delivered := 0
	var first error
	for range agents {
		r := <-results
		delivered += r.delivered
		if r.err != nil && first == nil {
			first = r.err
		}
	}
	return delivered, first
}

// pushAgent sends the due inputs of one agent, oldest first. A failed try ends this agent's round, so a receiver
// that is down costs one timeout per round.
func (p *Pusher) pushAgent(ctx context.Context, profileID id.ID, url string, sealed []byte, since int64,
	logicpair bool) (int, error) {
	s := p.service
	principal, err := s.PrincipalOf(ctx, profileID, profileID)
	if err != nil || principal == nil {
		return 0, err
	}
	limits := principal.Agent
	// Task assignments and mentions become inputs here too (wait_for_messages does it for pull).
	if s.Hooks.StartQueuedTaskRuns != nil {
		if err := s.Hooks.StartQueuedTaskRuns(ctx, limits.UserID); err != nil {
			slog.Warn("external agent task runs", "error", err.Error())
		}
	}
	secret, err := secretbox.DecryptSecret(p.appKey, sealed)
	if err != nil {
		slog.Warn("external agent push secret cannot be read with this app key", "agent", profileID.String())
		return 0, nil
	}
	now := int64(timestamp.Now())
	events, err := s.Pending(ctx, principal, limits, &PushDue{Since: since, MaxAttempts: MaxPushes, Now: now})
	if err != nil {
		return 0, err
	}
	delivered := 0
	pool := s.db.Pool()
	for _, event := range events {
		messageID := strings.TrimPrefix(event.EventID, "Ev")
		attempt := event.PushAttempts + 1
		claimed, err := pool.ExecContext(ctx, "UPDATE agent_inputs SET push_attempts = $1, push_next_at = $2 "+
			"WHERE message_id = $3 AND push_attempts = $4 AND acked_at IS NULL AND delivered_at IS NULL",
			attempt, now+leaseMillis, messageID, event.PushAttempts)
		if err != nil {
			return delivered, err
		}
		if n, _ := claimed.RowsAffected(); n != 1 {
			continue
		}
		body, err := sortedBody(payload(principal.WorkspaceID, profileID, &event))
		if err != nil {
			return delivered, err
		}
		var key *string
		if logicpair {
			key = &event.EventID
		}
		started := time.Now()
		status, reason := p.sender.PostSigned(ctx, url, secret, key, string(body))
		durationMS := time.Since(started).Milliseconds()
		ok := reason == "" && status >= 200 && status < 300
		done := int64(timestamp.Now())
		if ok {
			if _, err := pool.ExecContext(ctx, "UPDATE agent_inputs SET delivered_at = $1, push_next_at = NULL "+
				"WHERE message_id = $2", done, messageID); err != nil {
				return delivered, err
			}
			if !logicpair {
				if parsed, err := id.Parse(messageID); err == nil {
					if err := s.acknowledge(ctx, limits.UserID, parsed); err != nil {
						return delivered, err
					}
				}
			}
			delivered++
		} else {
			// After the last try: no next one; the input stays for wait_for_messages.
			var next *int64
			if index := attempt - 1; index >= 0 && index < int64(len(retryDelaysMillis)) {
				at := done + retryDelaysMillis[index]
				next = &at
			}
			if _, err := pool.ExecContext(ctx, "UPDATE agent_inputs SET push_next_at = $1 WHERE message_id = $2",
				next, messageID); err != nil {
				return delivered, err
			}
		}
		var statusValue *int64
		var errorValue *string
		if reason == "" {
			value := int64(status)
			statusValue = &value
		} else {
			errorValue = &reason
		}
		flipped, err := recordDelivery(ctx, s.db, profileID, event.EventID, attempt, statusValue, errorValue,
			durationMS)
		if err != nil {
			return delivered, err
		}
		if flipped {
			Announce(ctx, s.db, limits.UserID)
		}
		if !ok {
			break
		}
	}
	return delivered, nil
}

func deliveredStatus(status *int64) bool { return status != nil && *status >= 200 && *status < 300 }

// recordDelivery keeps one try for the card and drops the ones past the newest 20. True when the push state
// changed between delivered and failed: the agent shows as online or offline now.
func recordDelivery(ctx context.Context, database *db.Database, profileID id.ID, eventID string, attempt int64,
	status *int64, reason *string, durationMS int64) (bool, error) {
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var before *int64
	beforeFound := true
	err = tx.QueryRowContext(ctx, "SELECT status FROM agent_push_deliveries WHERE agent_id = $1 "+
		"ORDER BY created_at DESC, id DESC LIMIT 1", profileID).Scan(&before)
	if errors.Is(err, sql.ErrNoRows) {
		beforeFound = false
	} else if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_push_deliveries (id, agent_id, event_id, attempt, status, "+
		"error, duration_ms, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)", id.New(), profileID, eventID,
		attempt, status, reason, durationMS, int64(timestamp.Now())); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_push_deliveries WHERE agent_id = $1 AND id NOT IN "+
		"(SELECT id FROM agent_push_deliveries WHERE agent_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2)",
		profileID, int64(maxDeliveries)); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	// No try before: the agent showed as online.
	wasDelivered := !beforeFound || deliveredStatus(before)
	return wasDelivered != deliveredStatus(status), nil
}

// payload is the Slack Events API body of one input: api_app_id is the agent, ts the message, thread_ts where to
// answer.
func payload(workspaceID, agentID id.ID, event *Event) map[string]any {
	messageID := strings.TrimPrefix(event.EventID, "Ev")
	name := event.AuthorName
	channelType := "channel"
	switch event.ConversationType {
	case "im", "mpim":
		channelType = event.ConversationType
	case "private":
		channelType = "group"
	}
	inner := map[string]any{
		"type":         event.Kind,
		"channel":      event.ConversationID,
		"channel_name": event.ConversationName,
		"channel_type": channelType,
		"user":         event.AuthorID,
		"user_profile": map[string]any{"name": name, "display_name": name, "real_name": name},
		"text":         event.Text,
		"ts":           messageID,
		"event_ts":     messageID,
	}
	if event.ThreadTS != nil {
		inner["thread_ts"] = *event.ThreadTS
	}
	if event.Task != nil {
		inner["task"] = event.Task
	}
	if event.Routine != nil {
		inner["routine"] = event.Routine
	}
	if len(event.Files) > 0 {
		inner["files"] = event.Files
	}
	if event.FollowedThread {
		inner["followed_thread"] = true
	}
	return map[string]any{
		"type":       "event_callback",
		"team_id":    workspaceID.String(),
		"api_app_id": agentID.String(),
		"event_id":   event.EventID,
		"event_time": event.CreatedAt / 1000,
		"event":      inner,
	}
}

// sortedBody is Value::to_string: compact JSON with every object's keys sorted.
func sortedBody(value any) ([]byte, error) {
	encoded, err := jsonx.Marshal(value)
	if err != nil {
		return nil, err
	}
	var generic any
	if err := jsonx.Decode(encoded, &generic); err != nil {
		return nil, err
	}
	return jsonx.Marshal(generic)
}
