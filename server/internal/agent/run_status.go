package agent

// Fork: whether an agent can run for the person who looks at Settings → Agents, as the sidecar decides it
// before a run (apps/agent/src/agent.ts `blockedRun`): the agent's monthly token limit, then who pays.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// The values of an agent card's run_status.
const (
	// RunReady: a personal agent and the viewer's ChatGPT sign-in works.
	RunReady = "ready"
	// RunNeedsSignIn: a personal agent and the viewer has no working ChatGPT sign-in.
	RunNeedsSignIn = "needs_signin"
	// RunWorkspace: the workspace pays with its model key, and its budget is not used up.
	RunWorkspace = "workspace"
	// RunNoWorkspaceKey: the workspace pays, but no owner or admin set its model key.
	RunNoWorkspaceKey = "no_workspace_key"
	// RunBudgetSpent: the agent's monthly tokens or the workspace's monthly budget are used up.
	RunBudgetSpent = "budget_spent"
)

// payer is what decides a run for one viewer in one workspace.
type payer struct {
	signedIn, keySet, budgetSpent bool
}

// status is the run status of an agent with billing; tokensSpent: the agent used its monthly tokens.
func (p payer) status(billing string, tokensSpent bool) string {
	switch {
	case tokensSpent:
		return RunBudgetSpent
	case billing == BillingWorkspace && !p.keySet:
		return RunNoWorkspaceKey
	case billing == BillingWorkspace && p.budgetSpent:
		return RunBudgetSpent
	case billing == BillingWorkspace:
		return RunWorkspace
	case p.signedIn:
		return RunReady
	}
	return RunNeedsSignIn
}

// viewerPayer reads the viewer's own ChatGPT sign-in and the workspace's key and budget (never another person's data).
func (s *Service) viewerPayer(ctx context.Context, workspaceID, viewer id.ID) (payer, error) {
	pool := s.db.Pool()
	connection, err := credentialStatus(ctx, pool, viewer)
	if err != nil {
		return payer{}, err
	}
	result := payer{signedIn: connection.Connected && !connection.Invalid}
	var budget sql.NullInt64
	err = pool.QueryRowContext(ctx, "SELECT budget_micros FROM agent_model_keys WHERE workspace_id = $1 AND provider = $2",
		workspaceID, ProviderAnthropic).Scan(&budget)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return payer{}, err
	}
	result.keySet = true
	if budget.Valid {
		spent, err := monthSpent(ctx, pool, workspaceID, month(timestamp.Now().Int64()))
		if err != nil {
			return payer{}, err
		}
		result.budgetSpent = spent >= budget.Int64
	}
	return result, nil
}

// agentTokensSpent: the agent (its bot user) used its monthly model tokens (agent_sandbox_settings), as pendingInputs
// reads it.
func agentTokensSpent(ctx context.Context, q db.Querier, agentUserID string) (bool, error) {
	var limit sql.NullInt64
	var used int64
	err := q.QueryRowContext(ctx, "SELECT ss.model_tokens_month, COALESCE(su.model_tokens, 0) FROM agent_sandbox_settings ss "+
		"LEFT JOIN agent_sandbox_usage su ON su.agent_user_id = ss.agent_user_id AND su.month = $2 "+
		"WHERE ss.agent_user_id = $1", agentUserID, month(timestamp.Now().Int64())).Scan(&limit, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return limit.Valid && used >= limit.Int64, err
}

// Why a scheduled run (routine, trigger event, heartbeat, follow-up) cannot start, as ScheduledBlock answers it.
const (
	BlockNoSignIn = "no_signin"
	// BlockBudget: the workspace pays and its monthly budget is used.
	BlockBudget = "budget"
	// BlockTokens: the agent used its own monthly model tokens.
	BlockTokens = "tokens"
)

// ScheduledBlock is why agentID (a custom agent, or the default agent's bot user) cannot run for userID now, in the
// order of the sidecar's blockedRun; "" when it can. A scheduled run that is blocked is skipped without a message:
// it starts again by itself when the budget is raised or the month changes.
func ScheduledBlock(ctx context.Context, q db.Querier, workspaceID, agentID, userID id.ID) (string, error) {
	// The token limit is a custom agent's (the sidecar reads it for input.agent only).
	bot, err := BotUserID(ctx, q)
	if err != nil {
		return "", err
	}
	if bot == nil || *bot != agentID {
		if spent, err := agentTokensSpent(ctx, q, agentID.String()); err != nil || spent {
			if spent {
				return BlockTokens, nil
			}
			return "", err
		}
	}
	pays, err := WorkspacePays(ctx, q, workspaceID, agentID)
	if err != nil {
		return "", err
	}
	if !pays {
		var ok db.Flag
		if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_credentials WHERE user_id = $1 "+
			"AND invalid_at IS NULL)", userID).Scan(&ok); err != nil || ok {
			return "", err
		}
		return BlockNoSignIn, nil
	}
	// Without a key the run goes on: the sidecar tells the driver that none is set.
	spent, err := WorkspaceBudgetSpent(ctx, q, workspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil || !spent {
		return "", err
	}
	return BlockBudget, nil
}

// WorkspaceBudgetSpent: the workspace's model cost this month reached its budget; sql.ErrNoRows without a model key.
func WorkspaceBudgetSpent(ctx context.Context, q db.Querier, workspaceID id.ID) (bool, error) {
	var budget sql.NullInt64
	if err := q.QueryRowContext(ctx, "SELECT budget_micros FROM agent_model_keys WHERE workspace_id = $1 AND provider = $2",
		workspaceID, ProviderAnthropic).Scan(&budget); err != nil || !budget.Valid {
		return false, err
	}
	spent, err := monthSpent(ctx, q, workspaceID, month(timestamp.Now().Int64()))
	return spent >= budget.Int64, err
}

// NextMonthStart is the 1st of the month after now (UTC, milliseconds): when a monthly limit starts again.
func NextMonthStart(now int64) int64 {
	t := time.UnixMilli(now).UTC()
	return time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
}
