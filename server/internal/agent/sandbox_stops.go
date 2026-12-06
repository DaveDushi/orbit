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
