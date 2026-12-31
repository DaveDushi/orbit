package agent

// Fork: workspace agents. An agent card is paid by the person who asks ("personal": each person's ChatGPT sign-in,
// credentials.go) or by the workspace ("workspace"): an owner or admin sets a model key in Settings → Agents → Models &
// billing. Only Anthropic now; agent_model_keys has a provider column for more.
//
// The key never leaves this server. The sidecar sends a workspace agent's model calls to Orbit's proxy
// (POST /api/internal/agent/anthropic/v1/messages) with its shared secret and, as `x-api-key`, the agent session of
// the run's driver (sessions.go: an active member, not a guest, who drives a running thread of that agent). The
// proxy checks the card and the monthly budget, adds the key, streams Anthropic's answer back and counts each
// call's tokens and cost per person and agent. Permissions and approvals stay the driver's, as for personal agents.

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
)

// Who pays for an agent's model calls.
const (
	BillingPersonal  = "personal"
	BillingWorkspace = "workspace"
)

// Billings are the values of a card's billing.
var Billings = []string{BillingPersonal, BillingWorkspace}

// ProviderAnthropic is the only model provider of workspace keys now.
const ProviderAnthropic = "anthropic"

// AnthropicProxyPath is the sidecar's Anthropic Messages endpoint (base URL + /v1/messages).
const AnthropicProxyPath = "/api/internal/agent/anthropic/v1/messages"

// MaxProxyBodyBytes is Anthropic's request size limit for the Messages API (32 MB).
const MaxProxyBodyBytes = 32 << 20

// WorkspaceModel is a workspace's model key, as a run needs it (never the key itself).
type WorkspaceModel struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// BudgetSpent: the monthly budget is used up; new runs do not start.
	BudgetSpent bool `json:"budget_spent"`
}

// ModelPrice is one model a workspace key may use, with Anthropic's list prices in US dollars per million tokens
// (https://platform.claude.com/docs/en/about-claude/pricing, read 2026-12-24; the same as pi-ai 1.11.0's catalog).
// CacheWrite is the 5-minute cache write. Above TierAbove prompt tokens (0: no tier) a call costs the Tier prices.
// Recommended marks the model the picker suggests (the default of a new key).
type ModelPrice struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Input       float64     `json:"input_usd_per_mtok"`
	Output      float64     `json:"output_usd_per_mtok"`
	CacheRead   float64     `json:"cache_read_usd_per_mtok"`
	CacheWrite  float64     `json:"cache_write_usd_per_mtok"`
	Recommended bool        `json:"recommended,omitempty"`
	TierAbove   int64       `json:"-"`
	Tier        *[4]float64 `json:"-"`
}

// AnthropicModels are the models an owner or admin can choose; the first is the default.
// A saved key keeps its model when a newer one comes first.
var AnthropicModels = []ModelPrice{
	{ID: "claude-opus-5-6", Name: "Claude Opus 5.6", Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5,
		Recommended: true},
	{ID: "claude-sonnet-5-6", Name: "Claude Sonnet 5.6", Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	{ID: "claude-haiku-5-5", Name: "Claude Haiku 5.5", Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheWrite: 0.125,
		TierAbove: 100_000, Tier: &[4]float64{0.50, 2.50, 0.05, 0.625}},
	{ID: "claude-fable-5-2", Name: "Claude Fable 5.2", Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10},
	// Legacy since Opus/Sonnet 5.6 and Fable 5.2; kept for keys that chose them.
	{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	{ID: "claude-fable-5-1", Name: "Claude Fable 5.1", Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5},
}

func modelPrice(modelID string) *ModelPrice {
	for index := range AnthropicModels {
		if AnthropicModels[index].ID == modelID {
			return &AnthropicModels[index]
		}
	}
	return nil
}

// ModelUsage is the tokens of one model call, as Anthropic reports them.
type ModelUsage struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
}

// CostMicros is what a call costs in millionths of a US dollar (a price per million tokens is micro-dollars per
// token).
func (p *ModelPrice) CostMicros(usage ModelUsage) int64 {
	input, output, read, write := p.Input, p.Output, p.CacheRead, p.CacheWrite
	if p.Tier != nil && usage.Input+usage.CacheRead+usage.CacheWrite > p.TierAbove {
		input, output, read, write = p.Tier[0], p.Tier[1], p.Tier[2], p.Tier[3]
	}
	return int64(math.Round(float64(usage.Input)*input + float64(usage.Output)*output +
		float64(usage.CacheRead)*read + float64(usage.CacheWrite)*write))
}

// anthropicURL is Anthropic's API; ORBIT_AGENT_ANTHROPIC_URL points tests at a stand-in.
func anthropicURL() string {
	if value := strings.TrimRight(strings.TrimSpace(os.Getenv("ORBIT_AGENT_ANTHROPIC_URL")), "/"); value != "" {
		return value
	}
	return "https://api.anthropic.com"
}

// proxyClient streams model answers: no total timeout (a run's answer can take minutes), but the headers must come.
var proxyClient = &http.Client{Transport: &http.Transport{
	Proxy:                 nil,
	DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
	TLSHandshakeTimeout:   10 * time.Second,
	ResponseHeaderTimeout: 5 * time.Minute,
	MaxIdleConnsPerHost:   8,
	IdleConnTimeout:       90 * time.Second,
}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		// Under /agent: agent sessions never reach it (scope.go `denied`).
		base := "/api/v1/workspaces/{workspace_id}/agent/model-access"
		r.HandleUndocumented("GET "+base, s.readModelAccess)
		r.HandleUndocumented("PUT "+base, s.saveModelAccess)
		r.HandleUndocumented("DELETE "+base, s.deleteModelAccess)
		r.HandleUndocumented("POST "+base+"/test", s.testModelAccess)
		r.HandleUndocumented("POST "+AnthropicProxyPath, s.anthropicProxy)
	})
}

// ---------------------------------------------------------------------------------------------
// Settings → Agents → Models: the key, the model, the budget and the month's use (owners and admins).

type modelAccessView struct {
	Provider      string       `json:"provider"`
	Configured    bool         `json:"configured"`
	KeyLast4      *string      `json:"key_last4"`
	Model         string       `json:"model"`
	BudgetUSD     *float64     `json:"budget_usd"`
	Month         string       `json:"month"`
	SpentUSD      float64      `json:"spent_usd"`
	UpdatedAt     *int64       `json:"updated_at"`
	UpdatedByName *string      `json:"updated_by_name"`
	Models        []ModelPrice `json:"models"`
	Usage         []usageRow   `json:"usage"`
	// Agents are the workspace's agents that the workspace pays for.
	Agents []string `json:"agents"`
}

type usageRow struct {
	UserID       string  `json:"user_id"`
	UserName     string  `json:"user_name"`
	AgentUserID  string  `json:"agent_user_id"`
	AgentName    string  `json:"agent_name"`
	Model        string  `json:"model"`
	Requests     int64   `json:"requests"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CacheRead    int64   `json:"cache_read_tokens"`
	CacheWrite   int64   `json:"cache_write_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

func usd(micros int64) float64 { return math.Round(float64(micros)/1e4) / 100 }

func (s *Service) modelAccessView(ctx context.Context, workspaceID id.ID) (*modelAccessView, error) {
	pool := s.db.Pool()
	now := int64(timestamp.Now())
	view := &modelAccessView{Provider: ProviderAnthropic, Model: AnthropicModels[0].ID, Month: month(now),
		Models: AnthropicModels, Usage: []usageRow{}, Agents: []string{}}
	var (
		last4, name     sql.NullString
		budget, updated sql.NullInt64
		model           string
	)
	err := pool.QueryRowContext(ctx, "SELECT k.last4, k.model, k.budget_micros, k.updated_at, u.display_name "+
		"FROM agent_model_keys k LEFT JOIN users u ON u.id = k.updated_by WHERE k.workspace_id = $1 AND k.provider = $2",
		workspaceID, ProviderAnthropic).Scan(&last4, &model, &budget, &updated, &name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		view.Configured, view.KeyLast4, view.Model = true, &last4.String, model
		view.UpdatedAt, view.UpdatedByName = nullInt(updated), nullString(name)
		if budget.Valid {
			value := usd(budget.Int64)
			view.BudgetUSD = &value
		}
	}
	rows, err := pool.QueryContext(ctx, "SELECT mu.user_id, pu.display_name, mu.agent_user_id, au.display_name, "+
		"mu.model, mu.requests, mu.input_tokens, mu.output_tokens, mu.cache_read_tokens, mu.cache_write_tokens, "+
		"mu.cost_micros FROM agent_model_usage mu JOIN users pu ON pu.id = mu.user_id "+
		"JOIN users au ON au.id = mu.agent_user_id WHERE mu.workspace_id = $1 AND mu.month = $2 "+
		"ORDER BY mu.cost_micros DESC, lower(pu.display_name), mu.agent_user_id, mu.model", workspaceID, view.Month)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var spent int64
	for rows.Next() {
		var (
			row  usageRow
			cost int64
		)
		if err := rows.Scan(&row.UserID, &row.UserName, &row.AgentUserID, &row.AgentName, &row.Model, &row.Requests,
			&row.InputTokens, &row.OutputTokens, &row.CacheRead, &row.CacheWrite, &cost); err != nil {
			return nil, err
		}
		spent += cost
		row.CostUSD = usd(cost)
		view.Usage = append(view.Usage, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	view.SpentUSD = usd(spent)
	if view.Agents, err = scanStrings(ctx, pool, "SELECT u.display_name FROM agent_profiles p JOIN users u ON u.id = p.user_id "+
		"WHERE p.workspace_id = $1 AND p.deleted_at IS NULL AND p.kind <> 'external' AND p.billing = 'workspace' "+
		"UNION ALL SELECT u.display_name FROM agent_default_profiles d JOIN agent_bot b ON 1 = 1 "+
		"JOIN users u ON u.id = b.user_id WHERE d.workspace_id = $1 AND d.billing = 'workspace' ORDER BY 1",
		workspaceID); err != nil {
		return nil, err
	}
	return view, nil
}

func (s *Service) readModelAccess(c *httpx.Ctx) error {
	workspaceID, _, err := s.manager(c)
	if err != nil {
		return err
	}
	view, err := s.modelAccessView(c.Context(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}

type modelAccessBody struct {
	// APIKey replaces the stored key; absent keeps it.
	APIKey *string `json:"api_key"`
	Model  *string `json:"model"`
	// BudgetUSD is the monthly limit; null removes it, absent keeps it.
	BudgetUSD httpx.Patch[float64] `json:"budget_usd"`
}

// MaxBudgetUSD is the highest monthly budget.
const MaxBudgetUSD = 1_000_000

// checkedAnthropicKey is a pasted key, trimmed; it must look like an Anthropic API key.
func checkedAnthropicKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if !strings.HasPrefix(key, "sk-ant-") || len(key) < 20 || len(key) > 300 {
		return "", errInvalid("Paste an Anthropic API key: it starts with sk-ant-.")
	}
	for _, r := range key {
		if r <= ' ' || r > '~' {
			return "", errInvalid("Paste an Anthropic API key: it starts with sk-ant-.")
		}
	}
	return key, nil
}

func (s *Service) saveModelAccess(c *httpx.Ctx) error {
	var body modelAccessBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	if s.appKey == nil {
		return apiError(http.StatusServiceUnavailable, "unavailable", "Orbit has no app key, so it cannot store a model key.")
	}
	var sealed []byte
	var last4 string
	if body.APIKey != nil {
		key, err := checkedAnthropicKey(*body.APIKey)
		if err != nil {
			return invalid(err.Error())
		}
		if sealed, err = secretbox.EncryptSecret(s.appKey, key); err != nil {
			return unavailable(err)
		}
		last4 = key[len(key)-4:]
	}
	if body.Model != nil && modelPrice(*body.Model) == nil {
		return invalid("Choose one of the listed models.")
	}
	var budget *int64
	if body.BudgetUSD.Set && body.BudgetUSD.Value != nil {
		value := *body.BudgetUSD.Value
		if math.IsNaN(value) || value < 0 || value > MaxBudgetUSD {
			return invalid("The budget must be between 0 and 1,000,000 US dollars.")
		}
		micros := int64(math.Round(value*100)) * 10_000
		budget = &micros
	}
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return err
		}
		var exists db.Flag
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_model_keys WHERE workspace_id = $1 "+
			"AND provider = $2)", workspaceID, ProviderAnthropic).Scan(&exists); err != nil {
			return err
		}
		now := timestamp.Now()
		if !exists {
			if sealed == nil {
				return errInvalid("Paste the Anthropic API key first.")
			}
			model := AnthropicModels[0].ID
			if body.Model != nil {
				model = *body.Model
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO agent_model_keys (workspace_id, provider, sealed, last4, model, "+
				"budget_micros, updated_by, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)", workspaceID,
				ProviderAnthropic, sealed, last4, model, budget, actor.UserID, now); err != nil {
				return err
			}
		} else {
			update := db.NewSqlBuilder("UPDATE agent_model_keys SET updated_at = ").PushBind(now).
				Push(", updated_by = ").PushBind(actor.UserID)
			if sealed != nil {
				update.Push(", sealed = ").PushBind(sealed).Push(", last4 = ").PushBind(last4)
			}
			if body.Model != nil {
				update.Push(", model = ").PushBind(*body.Model)
			}
			if body.BudgetUSD.Set {
				update.Push(", budget_micros = ").PushBind(budget)
			}
			update.Push(" WHERE workspace_id = ").PushBind(workspaceID).Push(" AND provider = ").PushBind(ProviderAnthropic)
			if _, err := tx.ExecContext(ctx, update.SQL(), update.Args()...); err != nil {
				return err
			}
		}
		// A new budget starts its notices again.
		if body.BudgetUSD.Set {
			if _, err := tx.ExecContext(ctx, "DELETE FROM agent_model_budget_notices WHERE workspace_id = $1 AND month = $2",
				workspaceID, month(int64(now))); err != nil {
				return err
			}
		}
		actorID := actor.UserID
		var budgetUSD any
		if budget != nil {
			budgetUSD = usd(*budget)
		}
		// Never the key, nor a part of it.
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent.model_access_updated",
			Outcome: audit.Success, ResourceType: "workspace", ResourceID: &workspaceID, RequestID: c.RequestID(),
			Metadata: map[string]any{"provider": ProviderAnthropic, "key_changed": sealed != nil, "model": body.Model,
				"budget_changed": body.BudgetUSD.Set, "budget_usd": budgetUSD}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return SaveFailure(err)
	}
	return s.readModelAccess(c)
}

func (s *Service) deleteModelAccess(c *httpx.Ctx) error {
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM agent_model_keys WHERE workspace_id = $1 AND provider = $2",
			workspaceID, ProviderAnthropic)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return nil
		}
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent.model_access_removed",
			Outcome: audit.Success, ResourceType: "workspace", ResourceID: &workspaceID, RequestID: c.RequestID(),
			Metadata: map[string]any{"provider": ProviderAnthropic}, Now: timestamp.Now()}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return SaveFailure(err)
	}
	return s.readModelAccess(c)
}

type modelTestBody struct {
	// APIKey tests a pasted key before it is saved; absent tests the stored key.
	APIKey *string `json:"api_key"`
}

// testModelAccess lists Anthropic's models with the key: it proves the key works and costs nothing.
func (s *Service) testModelAccess(c *httpx.Ctx) error {
	var body modelTestBody
	if c.R.ContentLength != 0 {
		if err := c.DecodeJSON(&body); err != nil {
			return err
		}
	}
	workspaceID, _, err := s.manager(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	var key string
	if body.APIKey != nil {
		if key, err = checkedAnthropicKey(*body.APIKey); err != nil {
			return invalid(err.Error())
		}
	} else {
		stored, err := s.workspaceKey(ctx, s.db.Pool(), workspaceID)
		if err != nil {
			return unavailable(err)
		}
		if stored == nil {
			return invalid("Paste the Anthropic API key first.")
		}
		key = stored.key
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, anthropicURL()+"/v1/models?limit=1", nil)
	if err != nil {
		return unavailable(err)
	}
	request.Header.Set("x-api-key", key)
	request.Header.Set("anthropic-version", "2023-06-01")
	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	response, err := s.http.Do(request.WithContext(testCtx))
	if err != nil {
		return c.OK(map[string]any{"ok": false, "detail": "Anthropic could not be reached. Try again in a moment."})
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		return c.OK(map[string]any{"ok": true, "detail": "The key works."})
	case response.StatusCode == http.StatusUnauthorized:
		return c.OK(map[string]any{"ok": false, "detail": "Anthropic refused the key. Check that it is active."})
	case response.StatusCode == http.StatusForbidden:
		return c.OK(map[string]any{"ok": false, "detail": "The key may not use the API. Check its permissions."})
	}
	return c.OK(map[string]any{"ok": false, "detail": fmt.Sprintf("Anthropic answered %d. Try again later.",
		response.StatusCode)})
}

// ---------------------------------------------------------------------------------------------
// The key, the card's billing and the budget, as the proxy needs them.

type workspaceKey struct {
	key    string
	model  string
	budget *int64
}

func (s *Service) workspaceKey(ctx context.Context, q db.Querier, workspaceID id.ID) (*workspaceKey, error) {
	var (
		sealed []byte
		model  string
		budget sql.NullInt64
	)
	err := q.QueryRowContext(ctx, "SELECT sealed, model, budget_micros FROM agent_model_keys WHERE workspace_id = $1 "+
		"AND provider = $2", workspaceID, ProviderAnthropic).Scan(&sealed, &model, &budget)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if s.appKey == nil {
		return nil, errUnreadable
	}
	key, err := secretbox.DecryptSecret(s.appKey, sealed)
	if err != nil {
		return nil, errUnreadable
	}
	return &workspaceKey{key: key, model: model, budget: nullInt(budget)}, nil
}

// workspaceModelSummary is the workspace key's model for the agent cards; nil when no key is set.
func workspaceModelSummary(ctx context.Context, q db.Querier, workspaceID id.ID) (*ModelPrice, error) {
	var model string
	err := q.QueryRowContext(ctx, "SELECT model FROM agent_model_keys WHERE workspace_id = $1 AND provider = $2",
		workspaceID, ProviderAnthropic).Scan(&model)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if price := modelPrice(model); price != nil {
		return price, nil
	}
	return &ModelPrice{ID: model, Name: model}, nil
}

// AgentBilling is who pays for an agent in a workspace: agent nil is the default agent. A deleted or unknown agent
// is personal.
func AgentBilling(ctx context.Context, q db.Querier, workspaceID id.ID, agent *id.ID) (string, error) {
	var billing string
	var err error
	if agent == nil {
		err = q.QueryRowContext(ctx, "SELECT billing FROM agent_default_profiles WHERE workspace_id = $1", workspaceID).
			Scan(&billing)
	} else {
		err = q.QueryRowContext(ctx, "SELECT billing FROM agent_profiles WHERE user_id = $1 AND workspace_id = $2 "+
			"AND deleted_at IS NULL AND kind <> 'external'", *agent, workspaceID).Scan(&billing)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return BillingPersonal, nil
	}
	return billing, err
}

// monthSpent is the workspace's model cost this month, in micro-dollars.
func monthSpent(ctx context.Context, q db.Querier, workspaceID id.ID, monthKey string) (int64, error) {
	var spent int64
	err := q.QueryRowContext(ctx, "SELECT CAST(COALESCE(SUM(cost_micros), 0) AS BIGINT) FROM agent_model_usage "+
		"WHERE workspace_id = $1 AND month = $2", workspaceID, monthKey).Scan(&spent)
	return spent, err
}

// modelRun is the run behind a proxied call: the driver, the workspace and the agent (the bot for the default one).
type modelRun struct {
	userID, workspaceID id.ID
	agent               *id.ID
}

// runOf checks the agent session of a model call: not expired, not a sandbox call's token, of an active member who
// is not a guest. nil when it does not pass.
func runOf(ctx context.Context, q db.Querier, token string, now int64) (*modelRun, error) {
	if !strings.HasPrefix(token, "orbit-agent.") {
		return nil, nil
	}
	var user, workspace string
	var agent sql.NullString
	err := q.QueryRowContext(ctx, "SELECT a.user_id, a.workspace_id, a.agent_user_id FROM sessions s "+
		"JOIN agent_sessions a ON a.session_id = s.id JOIN users u ON u.id = a.user_id AND u.suspended_at IS NULL "+
		"JOIN memberships m ON m.user_id = a.user_id AND m.workspace_id = a.workspace_id AND m.role <> 'guest' "+
		"WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND a.expires_at > $2 AND a.sandbox_call_id IS NULL",
		session.TokenHash(token), now).Scan(&user, &workspace, &agent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	run := &modelRun{}
	if run.userID, err = id.Parse(user); err != nil {
		return nil, nil
	}
	if run.workspaceID, err = id.Parse(workspace); err != nil {
		return nil, nil
	}
	if agent.Valid {
		parsed, err := id.Parse(agent.String)
		if err != nil {
			return nil, nil
		}
		run.agent = &parsed
	}
	return run, nil
}

// ---------------------------------------------------------------------------------------------
// The proxy.

// anthropicError answers in Anthropic's error shape, so the sidecar's SDK shows the message.
func anthropicError(c *httpx.Ctx, status int, kind, message string) error {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.WriteHeader(status)
	data, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": message}})
	_, _ = c.W.Write(data)
	return nil
}

// forwardedHeaders are the request headers Anthropic gets from the sidecar's call; auth is Orbit's.
var forwardedHeaders = []string{"Content-Type", "Accept", "Anthropic-Version", "Anthropic-Beta", "User-Agent"}

func (s *Service) anthropicProxy(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	ctx := c.Context()
	now := int64(timestamp.Now())
	pool := s.db.Pool()
	run, err := runOf(ctx, pool, c.R.Header.Get("X-Api-Key"), now)
	if err != nil {
		return anthropicError(c, http.StatusServiceUnavailable, "api_error", "Orbit is busy. Try again in a moment.")
	}
	if run == nil {
		return anthropicError(c, http.StatusUnauthorized, "authentication_error",
			"The agent session of this run is not valid.")
	}
	billing, err := AgentBilling(ctx, pool, run.workspaceID, run.agent)
	if err != nil {
		return anthropicError(c, http.StatusServiceUnavailable, "api_error", "Orbit is busy. Try again in a moment.")
	}
	if billing != BillingWorkspace {
		return anthropicError(c, http.StatusForbidden, "permission_error",
			"This agent is not paid by the workspace, so it cannot use the workspace's model key.")
	}
	return s.proxyWorkspace(c, run, nil)
}

// ProxyWorkspaceAnthropic forwards one Messages call (c) with the workspace's Anthropic key, checks the model list
// and the monthly budget, and counts the call for user and agent (nil: the default agent's bot) as the sidecar's
// calls are. onCost, when set, gets the call's cost in micro-dollars. The caller checked who may use the key (a
// project VM's task token, package codevm).
func (s *Service) ProxyWorkspaceAnthropic(c *httpx.Ctx, workspaceID, user id.ID, agent *id.ID, onCost func(int64)) error {
	return s.proxyWorkspace(c, &modelRun{userID: user, workspaceID: workspaceID, agent: agent}, onCost)
}

// WorkspaceKeyModel is the model of the workspace's Anthropic key; "" when the workspace has no key.
func WorkspaceKeyModel(ctx context.Context, q db.Querier, workspaceID id.ID) (string, error) {
	price, err := workspaceModelSummary(ctx, q, workspaceID)
	if err != nil || price == nil {
		return "", err
	}
	return price.ID, nil
}

func (s *Service) proxyWorkspace(c *httpx.Ctx, run *modelRun, onCost func(int64)) error {
	ctx := c.Context()
	now := int64(timestamp.Now())
	pool := s.db.Pool()
	key, err := s.workspaceKey(ctx, pool, run.workspaceID)
	if err != nil {
		slog.Warn("agent model proxy key", "error", err.Error())
		return anthropicError(c, http.StatusServiceUnavailable, "api_error", "The workspace's model key cannot be read.")
	}
	if key == nil {
		return anthropicError(c, http.StatusForbidden, "permission_error",
			"The workspace has no Anthropic API key. Owners and admins set it in Settings → Agents → Models.")
	}
	monthKey := month(now)
	if key.budget != nil {
		spent, err := monthSpent(ctx, pool, run.workspaceID, monthKey)
		if err != nil {
			return anthropicError(c, http.StatusServiceUnavailable, "api_error", "Orbit is busy. Try again in a moment.")
		}
		if spent >= *key.budget {
			return anthropicError(c, http.StatusPaymentRequired, "billing_error", budgetSpentText(*key.budget))
		}
	}
	body, err := io.ReadAll(io.LimitReader(c.R.Body, MaxProxyBodyBytes+1))
	if err != nil || len(body) > MaxProxyBodyBytes {
		return anthropicError(c, http.StatusRequestEntityTooLarge, "request_too_large", "The request is too large.")
	}
	var head struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(body, &head) != nil {
		return anthropicError(c, http.StatusBadRequest, "invalid_request_error", "The request is not JSON.")
	}
	price := modelPrice(head.Model)
	if price == nil {
		return anthropicError(c, http.StatusBadRequest, "invalid_request_error",
			"The workspace key may use only the models listed in Settings → Agents → Models.")
	}
	// The SDK's beta calls add ?beta=true; the host and path stay Anthropic's.
	target := anthropicURL() + "/v1/messages"
	if c.R.URL.RawQuery != "" {
		target += "?" + c.R.URL.RawQuery
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return anthropicError(c, http.StatusServiceUnavailable, "api_error", "Orbit is busy. Try again in a moment.")
	}
	for _, name := range forwardedHeaders {
		if value := c.R.Header.Get(name); value != "" {
			request.Header.Set(name, value)
		}
	}
	request.Header.Set("X-Api-Key", key.key)
	response, err := proxyClient.Do(request)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("agent model proxy", "error", "Anthropic could not be reached")
		}
		return anthropicError(c, http.StatusBadGateway, "api_error", "Anthropic could not be reached.")
	}
	defer response.Body.Close()
	for name, values := range response.Header {
		lower := strings.ToLower(name)
		if lower == "content-type" || lower == "request-id" || lower == "retry-after" || lower == "x-should-retry" ||
			strings.HasPrefix(lower, "anthropic-") {
			for _, value := range values {
				c.W.Header().Add(name, value)
			}
		}
	}
	// Anthropic's errors are JSON; another body (a gateway's HTML page) becomes one, so chat shows no raw page.
	if response.StatusCode != http.StatusOK &&
		!strings.HasPrefix(response.Header.Get("Content-Type"), "application/json") {
		c.W.Header().Del("Content-Type")
		return anthropicError(c, response.StatusCode, "api_error",
			fmt.Sprintf("Anthropic answered %d without an error message. Try again in a moment.", response.StatusCode))
	}
	c.W.WriteHeader(response.StatusCode)
	counter := &usageCounter{}
	streaming := strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream")
	flusher, _ := c.W.(http.Flusher)
	buffer := make([]byte, 32*1024)
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			if response.StatusCode == http.StatusOK {
				counter.Write(buffer[:n], streaming)
			}
			if _, err := c.W.Write(buffer[:n]); err != nil {
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			break
		}
	}
	if response.StatusCode == http.StatusOK {
		usage := counter.Usage(streaming)
		if usage != (ModelUsage{}) {
			// The tokens are billed whether or not the sidecar read the whole answer.
			go s.recordModelUsage(context.WithoutCancel(ctx), run, price, usage, key.budget, monthKey)
			if onCost != nil {
				onCost(price.CostMicros(usage))
			}
		}
	}
	return nil
}

// usageCounter reads the usage out of an answer as it passes: the events message_start and message_delta of a
// stream (the delta's counts are totals so far), or the "usage" of a JSON answer.
type usageCounter struct {
	line  []byte
	whole bytes.Buffer
	usage ModelUsage
}

const maxCountedJSON = 8 << 20

func (u *usageCounter) Write(chunk []byte, streaming bool) {
	if !streaming {
		if u.whole.Len()+len(chunk) <= maxCountedJSON {
			u.whole.Write(chunk)
		}
		return
	}
	for len(chunk) > 0 {
		end := bytes.IndexByte(chunk, '\n')
		if end < 0 {
			if len(u.line)+len(chunk) <= maxCountedJSON {
				u.line = append(u.line, chunk...)
			}
			return
		}
		u.line = append(u.line, chunk[:end]...)
		u.event(u.line)
		u.line = u.line[:0]
		chunk = chunk[end+1:]
	}
}

func (u *usageCounter) event(line []byte) {
	data, ok := bytes.CutPrefix(bytes.TrimRight(line, "\r"), []byte("data:"))
	if !ok {
		return
	}
	var event struct {
		Type    string `json:"type"`
		Message *struct {
			Usage *ModelUsage `json:"usage"`
		} `json:"message"`
		Usage *ModelUsage `json:"usage"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &event) != nil {
		return
	}
	switch {
	case event.Type == "message_start" && event.Message != nil && event.Message.Usage != nil:
		u.usage = *event.Message.Usage
	case event.Type == "message_delta" && event.Usage != nil:
		// Totals so far; a field the delta leaves out keeps its count.
		u.usage.Output = max(u.usage.Output, event.Usage.Output)
		u.usage.Input = max(u.usage.Input, event.Usage.Input)
		u.usage.CacheRead = max(u.usage.CacheRead, event.Usage.CacheRead)
		u.usage.CacheWrite = max(u.usage.CacheWrite, event.Usage.CacheWrite)
	}
}

func (u *usageCounter) Usage(streaming bool) ModelUsage {
	if streaming {
		if len(u.line) > 0 {
			u.event(u.line)
			u.line = u.line[:0]
		}
		return u.usage
	}
	var answer struct {
		Usage ModelUsage `json:"usage"`
	}
	if json.NewDecoder(bufio.NewReader(&u.whole)).Decode(&answer) != nil {
		return ModelUsage{}
	}
	return answer.Usage
}

// recordModelUsage adds one call to the month's use (one statement: its row is the workspace's own) and sends the
// budget notices it reaches.
func (s *Service) recordModelUsage(ctx context.Context, run *modelRun, price *ModelPrice, usage ModelUsage,
	budget *int64, monthKey string) {
	agent := run.agent
	if agent == nil {
		bot, err := BotUserID(ctx, s.db.Pool())
		if err != nil || bot == nil {
			slog.Warn("agent model usage", "error", "the default agent has no bot user")
			return
		}
		agent = bot
	}
	if err := RecordModelUsage(ctx, s.db.Pool(), run.workspaceID, *agent, run.userID, monthKey, price, usage); err != nil {
		slog.Warn("agent model usage", "error", err.Error())
		return
	}
	if budget != nil {
		if err := s.modelBudgetNotices(ctx, run.workspaceID, *budget, monthKey); err != nil {
			slog.Warn("agent model budget notice", "error", err.Error())
		}
	}
}

// RecordModelUsage adds one call's tokens and cost to the month's row of the person and agent.
func RecordModelUsage(ctx context.Context, q db.Querier, workspaceID, agent, user id.ID, monthKey string,
	price *ModelPrice, usage ModelUsage) error {
	_, err := q.ExecContext(ctx, "INSERT INTO agent_model_usage (workspace_id, month, agent_user_id, user_id, provider, "+
		"model, requests, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_micros) "+
		"VALUES ($1, $2, $3, $4, $5, $6, 1, $7, $8, $9, $10, $11) "+
		"ON CONFLICT (workspace_id, month, agent_user_id, user_id, provider, model) DO UPDATE SET "+
		"requests = agent_model_usage.requests + 1, "+
		"input_tokens = agent_model_usage.input_tokens + excluded.input_tokens, "+
		"output_tokens = agent_model_usage.output_tokens + excluded.output_tokens, "+
		"cache_read_tokens = agent_model_usage.cache_read_tokens + excluded.cache_read_tokens, "+
		"cache_write_tokens = agent_model_usage.cache_write_tokens + excluded.cache_write_tokens, "+
		"cost_micros = agent_model_usage.cost_micros + excluded.cost_micros",
		workspaceID, monthKey, agent, user, ProviderAnthropic, price.ID, usage.Input, usage.Output, usage.CacheRead,
		usage.CacheWrite, price.CostMicros(usage))
	return err
}

func budgetSpentText(budget int64) string {
	return fmt.Sprintf("The workspace's monthly model budget of $%.2f is used. Workspace agents start again on the "+
		"1st of next month (UTC), or when an owner or admin raises the budget in Settings → Agents → Models.",
		usd(budget))
}

// budgetNoticeText is the owners' and admins' notice at level percent of the budget, with a link to raise it.
func budgetNoticeText(level, spent, budget int64, monthKey, origin string) string {
	name, next := monthKey, ""
	if t, err := time.Parse("2006-01", monthKey); err == nil {
		name, next = t.Format("January"), t.AddDate(0, 1, 0).Format("Jan 2")
	}
	link := "[Settings → Agents → Models](" + origin + "/settings/agentic/models)"
	text := fmt.Sprintf("Workspace agents used %d%% of %s's model budget: $%.2f of $%.2f.", level, name, usd(spent),
		usd(budget))
	if level >= 100 {
		return text + fmt.Sprintf(" Workspace agents are paused until %s (UTC): scheduled runs (routines, heartbeats, "+
			"triggers) are skipped quietly, and people who ask an agent get one short note. Raise the budget in %s and "+
			"they start again at once.", next, link)
	}
	return text + " At 100% they pause until the 1st of next month (UTC). Change the budget in " + link + "."
}

// EnsureBudgetNotice sends the 100 % notice of a workspace whose budget is used, if this month has none yet (a
// scheduled run skipped for the budget calls it: the budget may have been lowered below what is spent).
func (s *Service) EnsureBudgetNotice(ctx context.Context, workspaceID id.ID) {
	var budget sql.NullInt64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT budget_micros FROM agent_model_keys WHERE workspace_id = $1 "+
		"AND provider = $2", workspaceID, ProviderAnthropic).Scan(&budget)
	if err == nil && budget.Valid {
		err = s.modelBudgetNotices(ctx, workspaceID, budget.Int64, month(timestamp.Now().Int64()))
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.Warn("agent model budget notice", "error", err.Error())
	}
}

// modelBudgetNotices tells the owners and admins once per month when the use reaches 80 % and 100 % of the budget.
func (s *Service) modelBudgetNotices(ctx context.Context, workspaceID id.ID, budget int64, monthKey string) error {
	spent, err := monthSpent(ctx, s.db.Pool(), workspaceID, monthKey)
	if err != nil {
		return err
	}
	level, ok := NoticeLevel(spent, budget)
	if !ok {
		return nil
	}
	now := int64(timestamp.Now())
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	highestNew := false
	for _, notice := range noticeLevels {
		if notice > level {
			continue
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO agent_model_budget_notices (workspace_id, month, level, sent_at) "+
			"VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING", workspaceID, monthKey, notice, now)
		if err != nil {
			return err
		}
		written, _ := result.RowsAffected()
		highestNew = written == 1 && notice == level
	}
	admins, err := scanStrings(ctx, tx, "SELECT m.user_id FROM memberships m JOIN users u ON u.id = m.user_id "+
		"WHERE m.workspace_id = $1 AND m.role IN ('owner', 'admin') AND u.suspended_at IS NULL ORDER BY m.user_id",
		workspaceID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil || !highestNew {
		return err
	}
	bot, err := BotUserID(ctx, s.db.Pool())
	if err != nil || bot == nil {
		return err
	}
	body := budgetNoticeText(level, spent, budget, monthKey, s.publicOrigin)
	for _, admin := range admins {
		adminID, err := id.Parse(admin)
		if err != nil {
			continue
		}
		dm, err := s.chat.OpenDm(ctx, workspaceID, *bot, []id.ID{adminID})
		if err != nil {
			slog.Warn("agent model budget notice DM", "error", err.Error())
			continue
		}
		if _, err := s.chat.Send(ctx, workspaceID, *bot, chat.SendInput{ConversationID: dm, Body: body,
			Nonce: fmt.Sprintf("model-budget:%s:%s:%d", workspaceID, monthKey, level)}, true); err != nil {
			slog.Warn("agent model budget notice", "error", err.Error())
		}
	}
	return nil
}

// WorkspacePays: the workspace pays for agent's model calls there (agent is a custom agent or the default agent's
// bot user).
func WorkspacePays(ctx context.Context, q db.Querier, workspaceID, agent id.ID) (bool, error) {
	bot, err := BotUserID(ctx, q)
	if err != nil {
		return false, err
	}
	target := &agent
	if bot != nil && *bot == agent {
		target = nil
	}
	billing, err := AgentBilling(ctx, q, workspaceID, target)
	return billing == BillingWorkspace, err
}
