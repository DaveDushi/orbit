package tasks

// Fork (S4b): the team agent's rules in task writes (Rust repositories/tasks.rs validate_agents_usable,
// starts_agent_runs). The hooks are S7's (hooks/zz_s7.go).

import (
	"context"
	"database/sql"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// startsAgentRuns: a person's write starts agent runs; an agent session's or a service account's does not.
func (s *Store) startsAgentRuns(ctx context.Context) bool {
	return agentctx.Of(ctx) == nil && s.serviceAccount() == nil
}

// validateAgentsUsable: nobody assigns a task to an agent they may not use. It answers like an unknown assignee,
// so it does not tell that the agent exists.
func validateAgentsUsable(ctx context.Context, tx *sql.Tx, actorID id.ID, ids []id.ID) error {
	for _, userID := range ids {
		ok, err := hooks.AgentMayUse(ctx, tx, userID, actorID)
		if err != nil {
			return err
		}
		if !ok {
			return Invalid("assignee_ids")
		}
	}
	return nil
}
