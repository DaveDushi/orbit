package scheduled

// Routine runs of an external agent (agent/external): Orbit does not run them. The run is an event for the agent
// (pull or push) with the routine's prompt; the agent answers in the run's thread and acknowledges the event, which
// ends the run here. A run it never acknowledges fails after an hour (FailStaleRuns), as any run.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// ExternalRunAnswered ends a run whose event the external agent acknowledged: done, and its "is starting" header
// says that it ran. Never fatal: a failure leaves the run to FailStaleRuns.
func (r *Runner) ExternalRunAnswered(ctx context.Context, runID id.ID) {
	if err := r.externalRunAnswered(ctx, runID); err != nil {
		slog.Warn("external routine run", "error", err.Error())
	}
}

func (r *Runner) externalRunAnswered(ctx context.Context, runID id.ID) error {
	pool := r.store.db.Pool()
	var workspace, agentUser, name string
	var message sql.NullString
	err := pool.QueryRowContext(ctx, "SELECT r.workspace_id, r.agent_user_id, r.name, rr.message_id "+
		"FROM agent_routine_runs rr JOIN agent_routines r ON r.id = rr.routine_id "+
		"JOIN agent_profiles p ON p.user_id = r.agent_user_id AND p.kind = 'external' "+
		"WHERE rr.id = $1 AND rr.status = 'started'", runID).Scan(&workspace, &agentUser, &name, &message)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	output := "The external agent answered in the run's thread."
	finished, err := FinishRun(ctx, r.store.db, runID, RunReport{Status: "done", Output: &output}, now())
	if err != nil || !finished || !message.Valid || r.agent == nil {
		return err
	}
	workspaceID, e1 := id.Parse(workspace)
	agentID, e2 := id.Parse(agentUser)
	messageID, e3 := id.Parse(message.String)
	if e1 != nil || e2 != nil || e3 != nil {
		return nil
	}
	return r.agent.EditAgentMessage(ctx, workspaceID, agentID, messageID,
		"✅ Routine **"+strings.ReplaceAll(name, "*", "")+"** ran: the answer is in this thread.")
}

// externalAgent: the agent is an external agent; powers is its card's scopes.
func externalAgent(ctx context.Context, q db.Querier, agentID id.ID) (bool, string, error) {
	var scopes string
	err := q.QueryRowContext(ctx, "SELECT scopes FROM agent_profiles WHERE user_id = $1 AND kind = 'external' "+
		"AND deleted_at IS NULL", agentID).Scan(&scopes)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil
	}
	return err == nil, scopes, err
}

// externalRoutines: an external agent may own routines only with routines on its card.
func externalRoutines(scopes string) bool {
	return agent.HasScope(scopes, "routines")
}
