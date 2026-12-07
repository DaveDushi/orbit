package agent

// Fork: which agent each person's Ask bar uses in a workspace. The bar is a person's DM with that agent; it lists the
// agents the person may use (access list; no external agents) and whether each can run for them now: a personal
// agent needs their ChatGPT sign-in, a workspace agent the workspace's key with budget left. A person may choose one
// (agent_ask_choices); without a usable choice PickAskAgent decides.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		// Under /agent: agent sessions never reach it (scope.go `denied`).
		r.HandleUndocumented("GET /api/v1/workspaces/{workspace_id}/agent/ask", s.readAsk)
		r.HandleUndocumented("PUT /api/v1/workspaces/{workspace_id}/agent/ask", s.saveAsk)
	})
}

// AskAgent is one agent the Ask bar can use.
type AskAgent struct {
	UserID    string  `json:"user_id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatar_url"`
	// Default: the workspace's default agent.
	Default bool   `json:"default"`
	Billing string `json:"billing"`
	// Ready: it can run for this person now; else Reason says why not.
	Ready  bool    `json:"ready"`
	Reason *string `json:"reason"`
}

type askView struct {
	Agents []AskAgent `json:"agents"`
	// Choice is the person's own choice; null: automatic.
	Choice *string `json:"choice"`
	// Agent is the agent the bar uses now; null: none can run for the person (the bar does not show).
	Agent *string `json:"agent"`
}

// PickAskAgent is the agent the Ask bar uses: the person's choice when it can run; else the default agent when it
// can (with a ChatGPT sign-in, today's default); else the first workspace-paid agent that can (no sign-in needed);
// else any agent that can. nil when none can.
func PickAskAgent(agents []AskAgent, choice *string) *string {
	pick := func(ok func(AskAgent) bool) *string {
		for _, agent := range agents {
			if agent.Ready && ok(agent) {
				userID := agent.UserID
				return &userID
			}
		}
		return nil
	}
	if choice != nil {
		if chosen := pick(func(agent AskAgent) bool { return agent.UserID == *choice }); chosen != nil {
			return chosen
		}
	}
	if chosen := pick(func(agent AskAgent) bool { return agent.Default }); chosen != nil {
		return chosen
	}
	if chosen := pick(func(agent AskAgent) bool { return agent.Billing == BillingWorkspace }); chosen != nil {
		return chosen
	}
	return pick(func(AskAgent) bool { return true })
}

// askAgents is the agents userID may use in the workspace, the default one first, each with whether it can run.
func (s *Service) askAgents(ctx context.Context, q db.Querier, workspaceID, userID id.ID) ([]AskAgent, error) {
	bot, err := EnsureBot(ctx, s.db)
	if err != nil {
		return nil, err
	}
	status, err := credentialStatus(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	chatgpt := status.Connected && !status.Invalid
	keyReady, keyReason := false, "The workspace has no model key."
	if key, err := s.workspaceKeyState(ctx, q, workspaceID); err != nil {
		return nil, err
	} else if key != nil {
		keyReady, keyReason = !key.spent, "The workspace used its model budget for this month."
	}
	ready := func(agent *AskAgent) {
		switch {
		case agent.Billing == BillingWorkspace && !keyReady:
			agent.Reason = &keyReason
		case agent.Billing != BillingWorkspace && !chatgpt:
			reason := "Connect your ChatGPT account first."
			agent.Reason = &reason
		default:
			agent.Ready = true
		}
	}
	defaultAgent := AskAgent{UserID: bot.String(), Default: true}
	var avatarAt sql.NullInt64
	if err := q.QueryRowContext(ctx, "SELECT u.display_name, a.updated_at FROM users u LEFT JOIN user_avatars a "+
		"ON a.user_id = u.id WHERE u.id = $1", bot).Scan(&defaultAgent.Name, &avatarAt); err != nil {
		return nil, err
	}
	defaultAgent.AvatarURL = identity.AvatarURL(bot, nullInt(avatarAt))
	if defaultAgent.Billing, err = AgentBilling(ctx, q, workspaceID, nil); err != nil {
		return nil, err
	}
	ready(&defaultAgent)
	agents := []AskAgent{defaultAgent}
	rows, err := q.QueryContext(ctx, "SELECT p.user_id, u.display_name, a.updated_at, p.billing FROM agent_profiles p "+
		"JOIN users u ON u.id = p.user_id LEFT JOIN user_avatars a ON a.user_id = p.user_id "+
		"WHERE p.workspace_id = $1 AND p.deleted_at IS NULL AND p.kind <> 'external' "+
		"AND (p.selected_users_only = 0 OR EXISTS (SELECT 1 FROM agent_profile_users pu "+
		"WHERE pu.agent_id = p.id AND pu.user_id = $2)) ORDER BY lower(u.display_name), p.user_id", workspaceID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			agent AskAgent
			at    sql.NullInt64
		)
		if err := rows.Scan(&agent.UserID, &agent.Name, &at, &agent.Billing); err != nil {
			return nil, err
		}
		if parsed, err := id.Parse(agent.UserID); err == nil {
			agent.AvatarURL = identity.AvatarURL(parsed, nullInt(at))
		}
		ready(&agent)
		agents = append(agents, agent)
	}
	return agents, rows.Err()
}

// workspaceKeyState is whether the workspace has a model key, and whether its budget is used; nil: no key.
func (s *Service) workspaceKeyState(ctx context.Context, q db.Querier, workspaceID id.ID) (*struct{ spent bool }, error) {
	var budget sql.NullInt64
	err := q.QueryRowContext(ctx, "SELECT budget_micros FROM agent_model_keys WHERE workspace_id = $1 AND provider = $2",
		workspaceID, ProviderAnthropic).Scan(&budget)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	state := &struct{ spent bool }{}
	if budget.Valid {
		spent, err := monthSpent(ctx, q, workspaceID, month(int64(timestamp.Now())))
		if err != nil {
			return nil, err
		}
		state.spent = spent >= budget.Int64
	}
	return state, nil
}

func (s *Service) askView(ctx context.Context, workspaceID, userID id.ID) (*askView, error) {
	pool := s.db.Pool()
	agents, err := s.askAgents(ctx, pool, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	var choice *string
	var stored string
	err = pool.QueryRowContext(ctx, "SELECT agent_user_id FROM agent_ask_choices WHERE workspace_id = $1 AND user_id = $2",
		workspaceID, userID).Scan(&stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		// A choice of an agent the person can no longer use counts as none.
		for _, agent := range agents {
			if agent.UserID == stored {
				choice = &stored
			}
		}
	}
	return &askView{Agents: agents, Choice: choice, Agent: PickAskAgent(agents, choice)}, nil
}

// readAsk is the person's Ask bar agents and the one it uses (members; 404 for guests and outsiders).
func (s *Service) readAsk(c *httpx.Ctx) error {
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return err
	}
	view, err := s.askView(c.Context(), workspaceID, actor.UserID)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}

type askBody struct {
	// AgentUserID is the chosen agent; null: automatic.
	AgentUserID *id.ID `json:"agent_user_id"`
}

// saveAsk keeps the person's choice: one of the agents they may use (it may not run now; the bar then falls back).
func (s *Service) saveAsk(c *httpx.Ctx) error {
	var body askBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	pool := s.db.Pool()
	if body.AgentUserID == nil {
		if _, err := pool.ExecContext(ctx, "DELETE FROM agent_ask_choices WHERE workspace_id = $1 AND user_id = $2",
			workspaceID, actor.UserID); err != nil {
			return unavailable(err)
		}
	} else {
		agents, err := s.askAgents(ctx, pool, workspaceID, actor.UserID)
		if err != nil {
			return unavailable(err)
		}
		known := false
		for _, agent := range agents {
			known = known || agent.UserID == body.AgentUserID.String()
		}
		if !known {
			return apiError(http.StatusUnprocessableEntity, "invalid_agent", "Choose one of the agents you may use.")
		}
		// One statement on the person's own row of this workspace.
		if _, err := pool.ExecContext(ctx, "INSERT INTO agent_ask_choices (workspace_id, user_id, agent_user_id, updated_at) "+
			"VALUES ($1, $2, $3, $4) ON CONFLICT (workspace_id, user_id) DO UPDATE SET "+
			"agent_user_id = excluded.agent_user_id, updated_at = excluded.updated_at",
			workspaceID, actor.UserID, *body.AgentUserID, timestamp.Now()); err != nil {
			return unavailable(err)
		}
	}
	view, err := s.askView(ctx, workspaceID, actor.UserID)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}
