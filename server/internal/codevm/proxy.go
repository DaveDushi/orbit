package codevm

// proxy.go: the only Orbit route a project VM calls. Claude Code on the VM sends its Anthropic Messages calls here
// (ANTHROPIC_BASE_URL = <origin>/api/v1/code-vm/anthropic, ANTHROPIC_AUTH_TOKEN = the task's model token). The token
// is one task's, kept as a hash, valid only while that task runs (from its start on the VM) and until its expiry. The call then goes through the
// agents' workspace-key proxy (agent.ProxyWorkspaceAnthropic): the model list, the workspace budget and the usage
// rows are the same, counted for the person who asked and their agent. A task's own model cap is checked here too.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const (
	// ProxyBase is the base URL path the VM's Claude Code gets.
	ProxyBase = "/api/v1/code-vm/anthropic"
	// ProxyPath is its Messages endpoint.
	ProxyPath = ProxyBase + "/v1/messages"
	// ModelTokenPrefix starts every task model token.
	ModelTokenPrefix = "orbit-code."
)

func proxyError(c *httpx.Ctx, status int, kind, message string) error {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.WriteHeader(status)
	_, _ = c.W.Write([]byte(`{"type":"error","error":{"type":"` + kind + `","message":"` + message + `"}}`))
	return nil
}

func (s *Service) modelProxy(c *httpx.Ctx) error {
	token := c.R.Header.Get("X-Api-Key")
	if auth := c.R.Header.Get("Authorization"); token == "" && len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		token = strings.TrimSpace(auth[7:])
	}
	if !strings.HasPrefix(token, ModelTokenPrefix) || len(token) > 200 || s.agent == nil {
		return proxyError(c, http.StatusUnauthorized, "authentication_error", "This model token is not valid.")
	}
	ctx := c.Context()
	task, err := s.taskOfToken(ctx, token)
	if err != nil {
		return proxyError(c, http.StatusServiceUnavailable, "api_error", "Orbit is busy. Try again in a moment.")
	}
	if task == nil {
		return proxyError(c, http.StatusUnauthorized, "authentication_error", "This model token is not valid.")
	}
	if task.cost >= task.budget*10_000 {
		return proxyError(c, http.StatusPaymentRequired, "billing_error", "This code task used its model budget.")
	}
	return s.agent.ProxyWorkspaceAnthropic(c, task.workspaceID, task.user, task.agentUser, func(micros int64) {
		if _, err := s.db.Pool().ExecContext(context.WithoutCancel(ctx), "UPDATE code_tasks SET model_cost_micros = model_cost_micros + $1 "+
			"WHERE id = $2", micros, task.id); err != nil {
			s.warn("model cost", err)
		}
	})
}

// tokenTask is the task of a model token.
type tokenTask struct {
	id, workspaceID, user id.ID
	agentUser             *id.ID
	cost, budget          int64
}

// taskOfToken is the task a model token belongs to while it may use it; nil otherwise.
func (s *Service) taskOfToken(ctx context.Context, token string) (*tokenTask, error) {
	if !strings.HasPrefix(token, ModelTokenPrefix) || len(token) > 200 {
		return nil, nil
	}
	t := &tokenTask{}
	err := s.db.Pool().QueryRowContext(ctx, "SELECT code_tasks.id, code_tasks.workspace_id, code_tasks.requested_by, "+
		"code_tasks.agent_user_id, code_tasks.model_cost_micros, COALESCE(code_vm_settings.task_budget_cents, 500) "+
		"FROM code_tasks LEFT JOIN code_vm_settings ON code_vm_settings.id = 1 "+
		// The person who asked is still an active member (not a guest).
		"JOIN users ON users.id = code_tasks.requested_by AND users.suspended_at IS NULL "+
		"JOIN memberships ON memberships.user_id = code_tasks.requested_by AND "+
		"memberships.workspace_id = code_tasks.workspace_id AND memberships.role <> 'guest' "+
		"WHERE code_tasks.model_token_hash = $1 AND code_tasks.model_token_expires_at > $2 "+
		"AND code_tasks.status IN ('preparing', 'running') AND code_tasks.cancel_requested = 0", hashToken(token),
		s.now()).Scan(&t.id, &t.workspaceID, &t.user, &t.agentUser, &t.cost, &t.budget)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return t, err
}
