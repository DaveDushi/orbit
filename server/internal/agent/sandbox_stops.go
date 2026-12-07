package agent

// The parts of the agent sandboxes (Rust agent/sandbox.rs) that the inputs poll and chat need: the pending
// sandbox stops and the typed yes. The broker, egress and usage routes come with the sandbox port.

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// typedYes is the words a driver types to say "allow" (lower case; mentions and end punctuation are removed first).
var typedYes = []string{"yes", "y", "yeah", "yep", "ok", "okay", "sure", "allow", "allow it", "allow once",
	"allow all", "approve", "approved", "approve it", "go ahead", "yes please", "yes allow it", "yes go ahead"}

// IsTypedYes: a chat message is only a "yes" (`Yes!`, `@Agent allow it`, `ok.`): mentions, emphasis and end
// punctuation do not count; anything more is an instruction for the model.
func IsTypedYes(body string) bool {
	var text strings.Builder
	rest := body
	// Mentions are tokens: <@id>, <!here>.
	for {
		start := strings.IndexByte(rest, '<')
		if start < 0 {
			break
		}
		text.WriteString(rest[:start])
		end := strings.IndexByte(rest[start:], '>')
		if end < 0 {
			rest = ""
			text.WriteByte('<')
			break
		}
		rest = rest[start+end+1:]
	}
	text.WriteString(rest)
	cleaned := strings.NewReplacer(",", " ", "*", " ", "_", " ").Replace(strings.ToLower(text.String()))
	cleaned = strings.TrimFunc(cleaned, func(r rune) bool { return unicode.IsSpace(r) || r == '.' || r == '!' || r == '👍' })
	return slices.Contains(typedYes, strings.Join(strings.Fields(cleaned), " "))
}

// SandboxStop is one stop of an agent's thread sandboxes.
type SandboxStop struct {
	ID          string `json:"id"`
	AgentUserID string `json:"agent_user_id"`
	Reason      string `json:"reason"`
}

// pendingSandboxStops is the stops the sidecar has not done yet (oldest first).
func pendingSandboxStops(ctx context.Context, q db.Querier) ([]SandboxStop, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, agent_user_id, reason FROM agent_sandbox_stops ORDER BY created_at, id LIMIT 50")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stops := []SandboxStop{}
	for rows.Next() {
		var stop SandboxStop
		if err := rows.Scan(&stop.ID, &stop.AgentUserID, &stop.Reason); err != nil {
			return nil, err
		}
		stops = append(stops, stop)
	}
	return stops, rows.Err()
}

// stopDone: the sidecar asked the broker to stop an agent's thread sandboxes.
func (s *Service) stopDone(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	if _, err := s.db.Pool().ExecContext(c.Context(), "DELETE FROM agent_sandbox_stops WHERE id = $1",
		c.Path("stop_id")); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}

// SandboxTool is the tool that runs commands in the agent's sandbox (Rust sandbox::TOOL).
const SandboxTool = "sandbox_shell"

// sandboxLifeMs is a thread sandbox's longest life.
const sandboxLifeMs = 4 * 60 * 60 * 1_000

// interruptCalls ends the running sandbox calls (of agent, or all when nil) and their sessions.
func interruptCalls(ctx context.Context, q db.Querier, agent *string, reason string, now int64) (int64, error) {
	if _, err := q.ExecContext(ctx, "DELETE FROM sessions WHERE id IN (SELECT session_id FROM agent_sandbox_calls "+
		"WHERE status = 'running' AND (CAST($1 AS TEXT) IS NULL OR agent_user_id = $1))", agent); err != nil {
		return 0, err
	}
	result, err := q.ExecContext(ctx, "UPDATE agent_sandbox_calls SET status = 'done', ended_at = $2, session_id = NULL, "+
		"interrupted = $3 WHERE status = 'running' AND (CAST($1 AS TEXT) IS NULL OR agent_user_id = $1)", agent, now, reason)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// SwitchOffSandbox is the kill path (Rust sandbox::switch_off), in the caller's transaction: the agent's running
// calls end now, and when a thread sandbox of the agent may still live, a stop for the broker is queued (the sidecar
// takes it with its inputs).
func SwitchOffSandbox(ctx context.Context, q db.Querier, agent id.ID, reason string, now int64) error {
	text := agent.String()
	if _, err := interruptCalls(ctx, q, &text, reason, now); err != nil {
		return err
	}
	var recent db.Flag
	if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_sandbox_calls WHERE agent_user_id = $1 "+
		"AND started_at > $2)", text, now-sandboxLifeMs).Scan(&recent); err != nil {
		return err
	}
	if recent {
		_, err := q.ExecContext(ctx, "INSERT INTO agent_sandbox_stops (id, agent_user_id, reason, created_at) "+
			"VALUES ($1, $2, $3, $4)", id.New(), text, reason, now)
		return err
	}
	return nil
}
