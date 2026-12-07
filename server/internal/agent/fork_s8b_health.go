package agent

// Fork (S8b): the sidecar's health report (Rust agent/presence.rs report): the end of one run. A failure on the
// model provider's usage limit takes the agent offline; a run that succeeds brings it back. Other failures change
// nothing. The presence rules themselves are in agent/external (presence.go).

import (
	"context"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/internal/agent/health", s.healthReport)
	})
}

type healthBody struct {
	// AgentUserID is a custom agent; none: the default agent.
	AgentUserID *id.ID `json:"agent_user_id"`
	// Error is why the run failed; none: it succeeded.
	Error *string `json:"error"`
}

func (s *Service) healthReport(c *httpx.Ctx) error {
	var body healthBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	ctx := c.Context()
	agent := body.AgentUserID
	if agent == nil {
		bot, err := BotUserID(ctx, s.db.Pool())
		if err != nil {
			return unavailable(err)
		}
		agent = bot
	}
	if agent == nil {
		return c.NoContent()
	}
	now := int64(timestamp.Now())
	limited, resetsAt := false, (*int64)(nil)
	if body.Error != nil {
		limited, resetsAt = external.UsageLimit(*body.Error, now)
	}
	changed := false
	switch {
	case limited:
		if _, err := s.db.Pool().ExecContext(ctx, "INSERT INTO agent_usage_limits (agent_user_id, limited_at, resets_at) "+
			"SELECT id, $2, $3 FROM users WHERE id = $1 "+
			"ON CONFLICT (agent_user_id) DO UPDATE SET limited_at = $2, resets_at = $3", *agent, now, resetsAt); err != nil {
			return unavailable(err)
		}
		if resetsAt != nil && *resetsAt-now <= external.LongestResetTimerMillis {
			userID, database := *agent, s.db
			time.AfterFunc(time.Duration(max(*resetsAt-now, 0)+1_000)*time.Millisecond, func() {
				external.Announce(context.Background(), database, userID)
			})
		}
		changed = true
	case body.Error == nil:
		result, err := s.db.Pool().ExecContext(ctx, "DELETE FROM agent_usage_limits WHERE agent_user_id = $1", *agent)
		if err != nil {
			return unavailable(err)
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return unavailable(err)
		}
		changed = rows > 0
	}
	if changed {
		external.Announce(ctx, s.db, *agent)
	}
	return c.OK(map[string]any{"usage_limited": limited})
}
