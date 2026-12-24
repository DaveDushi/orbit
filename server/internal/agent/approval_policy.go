package agent

// How often the team agent asks its driver for a "yes" before a write (Approve). Each driver picks, per workspace,
// "ask for everything" (ask_all, the default) or "ask only for risky actions" (risky_only), and can "Always allow"
// one action kind from its question (a rule: an integration and its operation, or an Orbit tool). Orbit decides here,
// in the approval itself, so a sidecar cannot skip it, and audits every action it lets through.
//
// A risky action (Policy.Risky, the built-in list Risky) asks in both modes, but its question offers "Always allow"
// too (the apps label it "Always allow (risky)"): the choice is the driver's. "Never ask" (agent_approval_never_ask,
// per driver and agent) lets every action of that agent for that driver run without a question. The sandbox's
// internet access keeps its own cards. Hard blocks are not approvals and no rule or mode lifts them: orbit_api's
// denied operations (APIDenied), the agent's own card, tools and approvals (scope.go), and password and payment
// fields in the browser (the desktop app).
//
// Routes (people only: Allows keeps agent sessions out of /agent):
//   - GET|PUT /api/v1/workspaces/{id}/agent/approvals: the caller's mode and rules, the risky list, and every
//     member's rules for owners and admins.
//   - PUT /api/v1/workspaces/{id}/agent/approvals/never-ask: the caller's "Never ask" for one agent they may use.
//   - POST /api/v1/workspaces/{id}/agent/approvals/rules: "Always allow" from an open question.
//   - DELETE /api/v1/workspaces/{id}/agent/approvals/rules/{rule_id}: by its driver, or an owner or admin.
//   - POST /api/v1/workspaces/{id}/agent/approvals/{approval_id}/answer: a button on a question (approval_answers.go).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

// ApprovalModes are the modes, the default first.
var ApprovalModes = []string{"ask_all", "risky_only"}

// BulkItems: more items than this in one call is a bulk change.
const BulkItems = 20

// The risky reasons, as the apps show them.
const (
	RiskDeletes = "Deleting or moving anything to the trash (tasks, pages, rows, Drive files, routines)"
	RiskSends   = "Sending to people outside Orbit (email, messages, webhooks, posts, public links), and GraphQL that Orbit cannot read as one mutation"
	RiskMoney   = "Money, payments, orders, prices and stock"
	RiskAccess  = "Permissions, roles, members, sharing and credentials"
	RiskBulk    = "Bulk changes: a job, or more than 20 items in one call"
	RiskScript  = "Approving a routine's script, which then writes without asking"
)

// Risky is the built-in list of risky actions: each asks also in risky_only mode, unless the driver always allowed it.
var Risky = []string{RiskDeletes, RiskSends, RiskMoney, RiskAccess, RiskBulk,
	"Internet access from the sandbox to a host nobody allowed yet", RiskScript,
	"Installing skills (only owners and admins do it, in Settings)"}

// riskyWords are words in an integration's operation (an MCP tool name, an API path) that make it risky. Matched as
// parts of the lowercased name, so deleteProduct and /v1/messages match too: a false match only asks.
var riskyWords = []struct {
	reason string
	words  []string
}{
	{RiskDeletes, []string{"delete", "remove", "destroy", "drop", "purge", "trash", "archive", "erase", "wipe", "cancel",
		"revoke", "unpublish"}},
	{RiskSends, []string{"send", "email", "mail", "sms", "message", "post", "publish", "notify", "invite", "webhook",
		"reply", "comment", "tweet", "share"}},
	{RiskMoney, []string{"pay", "charge", "refund", "invoice", "billing", "subscription", "transfer", "price", "order",
		"checkout", "discount", "coupon", "inventory", "stock", "fulfil"}},
	{RiskAccess, []string{"role", "permission", "member", "user", "grant", "access", "collaborator", "owner", "token",
		"secret", "password", "credential"}},
	{RiskBulk, []string{"bulk", "batch", "import"}},
}

// IntegrationRisk is why an integration's operation is risky, or "". method: the HTTP method of an API call ("" for
// MCP); name: its path, the MCP tool's name, or GraphQL mutation names (never the method: POST is not a post);
// mutation: its body has a GraphQL mutation that MutationFields cannot read; body: what it sends.
func IntegrationRisk(method, name string, mutation bool, body any) string {
	if strings.EqualFold(method, http.MethodDelete) {
		return RiskDeletes
	}
	if mutation {
		return RiskSends
	}
	lower := strings.ToLower(name)
	for _, group := range riskyWords {
		if slices.ContainsFunc(group.words, func(word string) bool { return strings.Contains(lower, word) }) {
			return group.reason
		}
	}
	if body != nil && largestList(body) > BulkItems {
		return RiskBulk
	}
	return ""
}

// largestList is the longest JSON array anywhere in value.
func largestList(value any) int {
	largest := 0
	switch v := value.(type) {
	case []any:
		largest = len(v)
		for _, item := range v {
			largest = max(largest, largestList(item))
		}
	case map[string]any:
		for _, item := range v {
			largest = max(largest, largestList(item))
		}
	}
	return largest
}

// OperationPath is an API path as a rule names it: a segment that looks like an id (a digit and 4+ characters, or
// 25+ characters) is *, so /zones/023e…/purge_cache and the same call on another zone are one operation. The query
// is dropped.
func OperationPath(path string) string {
	if cut := strings.IndexAny(path, "?#"); cut >= 0 {
		path = path[:cut]
	}
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		count := utf8.RuneCountInString(segment)
		if count > 24 || count > 3 && strings.ContainsAny(segment, "0123456789") {
			segments[i] = "*"
		}
	}
	return strings.Join(segments, "/")
}

// Policy is what Orbit knows about one action that may need the driver's yes: its workspace, the rule that would
// allow it, and why it is risky (then no rule or mode allows it).
type Policy struct {
	WorkspaceID id.ID
	RuleKey     string
	RuleLabel   string
	// Risky is why it asks also in risky_only mode; "" when it is not risky. Its rule is marked risky.
	Risky string
	// Recipients is an email's offer (mail_send, risky): "Always allow" for each of these exact addresses.
	Recipients *RecipientOffer
	// NoMode: risky_only does not let it run unasked (the browser's questions, as on the desktop).
	NoMode bool
}

// RecipientOffer is what an email's question offers: a rule per exact recipient address (lower case), for its
// driver and agent. A later email skips its question only when every recipient (To, Cc and Bcc) has one.
type RecipientOffer struct {
	// Agent is the custom agent's id, or "default".
	Agent     string   `json:"agent"`
	Addresses []string `json:"addresses"`
}

// RecipientRuleKey is the rule that lets agent send the driver's email to address without a question.
func RecipientRuleKey(agent, address string) string {
	return "orbit:mail_send:to:" + agent + ":" + address
}

// RecipientRuleLabel is the rule's name in Settings → Agents → Safety.
func RecipientRuleLabel(address string) string { return "Send email to " + address }

// recipientsJSON is the offer as agent_drive_approvals.mail_recipients stores it; nil without one.
func (p *Policy) recipientsJSON() *string {
	if p == nil || p.Recipients == nil {
		return nil
	}
	encoded, _ := json.Marshal(p.Recipients)
	text := string(encoded)
	return &text
}

// OrbitPolicy is an Orbit tool (Drive, Trash, routines, jobs): one rule per tool.
func OrbitPolicy(workspaceID id.ID, tool, label, risky string) *Policy {
	return &Policy{WorkspaceID: workspaceID, RuleKey: "orbit:" + tool, RuleLabel: label, Risky: risky}
}

// IntegrationPolicy is one operation of an integration: an MCP tool, "METHOD /path", or one of Orbit's tools for it.
func IntegrationPolicy(workspaceID id.ID, integration *Integration, operation, risky string) *Policy {
	return &Policy{WorkspaceID: workspaceID, RuleKey: "integration:" + integration.ID + ":" + operation,
		RuleLabel: integration.Name + ": " + operation, Risky: risky}
}

// ruleKey is the rule that allows this action. A risky call has its own (RuleKey + ":risky"), so "Always allow" on a
// harmless call of an operation (a channel's topic) never allows its risky calls (making the channel private).
func (p *Policy) ruleKey() string {
	if p.Risky != "" {
		return p.RuleKey + ":risky"
	}
	return p.RuleKey
}

// offered is the rule a question offers (a risky action's too), and why it is risky (nil when it is not). An email
// offers no general rule: its Always allow is per recipient (Recipients).
func (p *Policy) offered() (key, label, risky *string) {
	if p.Recipients != nil {
		return nil, nil, nil
	}
	ruleKey := p.ruleKey()
	if p.Risky != "" {
		risky = &p.Risky
	}
	return &ruleKey, &p.RuleLabel, risky
}

// Question is an approval_required answer with what the question offers: always_allow (the rule's label) and risky
// (why the action is risky, or null).
func (p *Policy) Question(answer map[string]any) map[string]any {
	if p.Recipients != nil {
		// An email: Always allow for its recipients only (always_recipients); no general rule.
		answer["always_allow"] = RecipientRuleLabel(strings.Join(p.Recipients.Addresses, ", "))
		answer["always_recipients"] = p.Recipients.Addresses
		answer["risky"] = nil
		return answer
	}
	_, label, risky := p.offered()
	answer["always_allow"] = label
	answer["risky"] = risky
	return answer
}

// approvalMode is the driver's mode in a workspace (ask_all when unset).
func approvalMode(ctx context.Context, q db.Querier, workspaceID, user id.ID) (string, error) {
	var mode string
	err := q.QueryRowContext(ctx, "SELECT mode FROM agent_approval_modes WHERE workspace_id = $1 AND user_id = $2",
		workspaceID, user).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return ApprovalModes[0], nil
	}
	return mode, err
}

// DefaultAgentKey names the default agent in agent_approval_never_ask (and in an email's recipient rules).
const DefaultAgentKey = "default"

// sessionAgent is the agent of the request's agent session: DefaultAgentKey or the custom agent's bot user id; ""
// for a request without one (then "Never ask" never applies).
func sessionAgent(ctx context.Context) string {
	scope := agentctx.Of(ctx)
	switch {
	case scope == nil:
		return ""
	case scope.AgentUserID == "":
		return DefaultAgentKey
	}
	return scope.AgentUserID
}

// NeverAsks: user picked "Never ask" for agent (DefaultAgentKey or a bot user id) in the workspace.
func NeverAsks(ctx context.Context, q db.Querier, workspaceID, user id.ID, agent string) (bool, error) {
	if agent == "" {
		return false, nil
	}
	var found db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_approval_never_ask WHERE workspace_id = $1 "+
		"AND user_id = $2 AND agent = $3)", workspaceID, user, agent).Scan(&found)
	return bool(found), err
}

// autoAllow: the action runs without a question when the driver picked "Never ask" for the session's agent, has the
// action's rule (a risky action's too), or picked risky_only and the action is not risky. Each such action is
// audited (agent_approval.auto_allowed). The approval's id for the caller: mode:never_ask, rule:<id> or
// mode:risky_only; "" to ask.
func autoAllow(ctx context.Context, database *db.Database, p *Policy, user id.ID, tool string) (string, error) {
	if p == nil {
		return "", nil
	}
	var by string
	var resource *id.ID
	never, err := NeverAsks(ctx, database.Pool(), p.WorkspaceID, user, sessionAgent(ctx))
	if err != nil {
		return "", err
	}
	if never {
		by = "mode:never_ask"
	} else {
		var ruleID string
		err := database.Pool().QueryRowContext(ctx, "SELECT id FROM agent_approval_rules WHERE workspace_id = $1 "+
			"AND user_id = $2 AND rule_key = $3", p.WorkspaceID, user, p.ruleKey()).Scan(&ruleID)
		switch {
		case err == nil:
			by = "rule:" + ruleID
			if parsed, err := id.Parse(ruleID); err == nil {
				resource = &parsed
			}
		case errors.Is(err, sql.ErrNoRows):
			if p.Risky != "" || p.NoMode {
				return "", nil
			}
			mode, err := approvalMode(ctx, database.Pool(), p.WorkspaceID, user)
			if err != nil {
				return "", err
			}
			if mode != "risky_only" {
				return "", nil
			}
			by = "mode:risky_only"
		default:
			return "", err
		}
	}
	tx, err := database.WorkspaceTransaction(ctx, p.WorkspaceID.String())
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	actor := user
	if err := audit.Record(ctx, tx, p.WorkspaceID, audit.Entry{ActorID: &actor, Action: "agent_approval.auto_allowed",
		Outcome: audit.Success, ResourceType: "agent_approval", ResourceID: resource, Now: timestamp.Now(),
		Metadata: map[string]any{"tool": tool, "rule_key": p.ruleKey(), "label": p.RuleLabel, "by": by,
			"risky": p.Risky != ""}}); err != nil {
		return "", err
	}
	return by, tx.Commit()
}

// ---------------------------------------------------------------------------------------------
// Routes.

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		base := "/api/v1/workspaces/{workspace_id}/agent/approvals"
		r.HandleUndocumented("GET "+base, s.readApprovals)
		r.HandleUndocumented("PUT "+base, s.saveApprovalMode)
		r.HandleUndocumented("PUT "+base+"/never-ask", s.saveNeverAsk)
		r.HandleUndocumented("POST "+base+"/rules", s.createApprovalRule)
		r.HandleUndocumented("DELETE "+base+"/rules/{rule_id}", s.removeApprovalRule)
		r.HandleUndocumented("POST "+base+"/{approval_id}/answer", s.answerApproval)
	})
}

type approvalRuleView struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Risky is why its action is risky (Settings marks the rule); null when it is not.
	Risky     *string `json:"risky"`
	UserID    string  `json:"user_id"`
	UserName  *string `json:"user_name"`
	CreatedAt int64   `json:"created_at"`
}

// approvalsMember is the signed-in member (never a guest) and whether they may see and remove every rule.
func (s *Service) approvalsMember(c *httpx.Ctx) (id.ID, *policy.Actor, bool, error) {
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return id.ID{}, nil, false, err
	}
	return workspaceID, actor, actor.Can(policy.AgentsManage), nil
}

func (s *Service) approvalsView(ctx context.Context, workspaceID, user id.ID, admin bool) (map[string]any, error) {
	adminFlag := int64(0)
	if admin {
		adminFlag = 1
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT r.id, r.label, r.risky, r.user_id, r.created_at, u.display_name "+
		"FROM agent_approval_rules r LEFT JOIN users u ON u.id = r.user_id WHERE r.workspace_id = $1 "+
		"AND ($2 = 1 OR r.user_id = $3) ORDER BY r.created_at DESC, r.id LIMIT 500", workspaceID, adminFlag, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	mine, others := []approvalRuleView{}, []approvalRuleView{}
	for rows.Next() {
		var (
			view        approvalRuleView
			name, risky sql.NullString
		)
		if err := rows.Scan(&view.ID, &view.Label, &risky, &view.UserID, &view.CreatedAt, &name); err != nil {
			return nil, err
		}
		view.Risky = nullString(risky)
		if name.Valid {
			view.UserName = &name.String
		}
		if view.UserID == user.String() {
			mine = append(mine, view)
		} else {
			others = append(others, view)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	mode, err := approvalMode(ctx, s.db.Pool(), workspaceID, user)
	if err != nil {
		return nil, err
	}
	agents, err := s.neverAskAgents(ctx, workspaceID, user)
	if err != nil {
		return nil, err
	}
	view := map[string]any{"mode": mode, "modes": ApprovalModes, "risky": Risky, "rules": mine, "others": nil,
		"agents": agents}
	// Owners and admins: every other member's rules; null for others.
	if admin {
		view["others"] = others
	}
	return view, nil
}

func (s *Service) approvalsAnswer(c *httpx.Ctx, workspaceID, user id.ID, admin bool) error {
	view, err := s.approvalsView(c.Context(), workspaceID, user, admin)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}

func (s *Service) readApprovals(c *httpx.Ctx) error {
	workspaceID, actor, admin, err := s.approvalsMember(c)
	if err != nil {
		return err
	}
	return s.approvalsAnswer(c, workspaceID, actor.UserID, admin)
}

func (s *Service) saveApprovalMode(c *httpx.Ctx) error {
	var body struct {
		Mode string `json:"mode"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, admin, err := s.approvalsMember(c)
	if err != nil {
		return err
	}
	if !slices.Contains(ApprovalModes, body.Mode) {
		return invalid("The mode is ask_all or risky_only.")
	}
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		now := timestamp.Now()
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_approval_modes (workspace_id, user_id, mode, updated_at) "+
			"VALUES ($1, $2, $3, $4) ON CONFLICT (workspace_id, user_id) DO UPDATE SET mode = excluded.mode, "+
			"updated_at = excluded.updated_at", workspaceID, actor.UserID, body.Mode, now); err != nil {
			return err
		}
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID,
			Action: "agent_approval.mode_changed", Outcome: audit.Success, ResourceType: "agent_approval",
			RequestID: c.RequestID(), Metadata: map[string]any{"mode": body.Mode}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	return s.approvalsAnswer(c, workspaceID, actor.UserID, admin)
}

// neverAskAgent is an agent the caller may use, and whether they picked "Never ask" for it.
type neverAskAgent struct {
	// ID is DefaultAgentKey or the custom agent's bot user id.
	ID       string `json:"id"`
	Name     string `json:"name"`
	NeverAsk bool   `json:"never_ask"`
}

// neverAskAgents is the default agent and the live custom agents that user may use, with their "Never ask".
func (s *Service) neverAskAgents(ctx context.Context, workspaceID, user id.ID) ([]neverAskAgent, error) {
	chosen, err := scanStrings(ctx, s.db.Pool(), "SELECT agent FROM agent_approval_never_ask WHERE workspace_id = $1 "+
		"AND user_id = $2", workspaceID, user)
	if err != nil {
		return nil, err
	}
	name, err := botName(ctx, s.db.Pool())
	if err != nil || strings.TrimSpace(name) == "" {
		name = BotName
	}
	list := []neverAskAgent{{ID: DefaultAgentKey, Name: name, NeverAsk: slices.Contains(chosen, DefaultAgentKey)}}
	usable, err := usableAgents(ctx, s.db.Pool(), workspaceID, user)
	if err != nil {
		return nil, err
	}
	for _, agent := range usable {
		var display sql.NullString
		if err := s.db.Pool().QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", agent).
			Scan(&display); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		list = append(list, neverAskAgent{ID: agent.String(), Name: display.String,
			NeverAsk: slices.Contains(chosen, agent.String())})
	}
	return list, nil
}

// saveNeverAsk turns "Never ask" on or off for one agent the caller may use (people only: Allows keeps agent
// sessions out of /agent, so an agent cannot turn it on for itself). Audited.
func (s *Service) saveNeverAsk(c *httpx.Ctx) error {
	var body struct {
		Agent string `json:"agent"`
		On    bool   `json:"on"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, admin, err := s.approvalsMember(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	agents, err := s.neverAskAgents(ctx, workspaceID, actor.UserID)
	if err != nil {
		return unavailable(err)
	}
	if !slices.ContainsFunc(agents, func(agent neverAskAgent) bool { return agent.ID == body.Agent }) {
		return notFound()
	}
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		now := timestamp.Now()
		if body.On {
			_, err = tx.ExecContext(ctx, "INSERT INTO agent_approval_never_ask (workspace_id, user_id, agent, created_at) "+
				"VALUES ($1, $2, $3, $4) ON CONFLICT (workspace_id, user_id, agent) DO NOTHING", workspaceID,
				actor.UserID, body.Agent, now)
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM agent_approval_never_ask WHERE workspace_id = $1 AND user_id = $2 "+
				"AND agent = $3", workspaceID, actor.UserID, body.Agent)
		}
		if err != nil {
			return err
		}
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID,
			Action: "agent_approval.never_ask_changed", Outcome: audit.Success, ResourceType: "agent_approval",
			RequestID: c.RequestID(), Metadata: map[string]any{"agent": body.Agent, "never_ask": body.On},
			Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	return s.approvalsAnswer(c, workspaceID, actor.UserID, admin)
}

// createApprovalRule is "Always allow": the rule that the caller's own question offered (a risky action's too). Only
// its driver may make it. A question asked before risky actions offered rules has none.
func (s *Service) createApprovalRule(c *httpx.Ctx) error {
	var body struct {
		ApprovalID string `json:"approval_id"`
		// Recipients: of an email's question, the addresses to always allow (all it offers when absent).
		Recipients *[]string `json:"recipients"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, admin, err := s.approvalsMember(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	var key, label, risky, integrationID, recipients sql.NullString
	// Both question tables; an integration's question belongs to the workspace of its integration.
	err = s.db.Pool().QueryRowContext(ctx, "SELECT q.rule_key, q.rule_label, q.rule_risky, q.integration_id, "+
		"CAST(NULL AS TEXT) FROM agent_integration_approvals q JOIN agent_integrations i ON i.id = q.integration_id "+
		"WHERE q.id = $1 AND i.workspace_id = $2 AND q.user_id = $3 "+
		"UNION ALL SELECT d.rule_key, d.rule_label, d.rule_risky, CAST(NULL AS TEXT), d.mail_recipients "+
		"FROM agent_drive_approvals d WHERE d.id = $1 AND d.workspace_id = $2 AND d.user_id = $3", body.ApprovalID,
		workspaceID, actor.UserID).Scan(&key, &label, &risky, &integrationID, &recipients)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return unavailable(err)
	}
	if (!key.Valid || !label.Valid) && !recipients.Valid {
		return noRuleOffered()
	}
	row := &approvalRow{id: body.ApprovalID, ruleKey: key, ruleLabel: label, ruleRisky: risky,
		integration: integrationID, recipients: recipients}
	var chosen []string
	if body.Recipients != nil {
		chosen = *body.Recipients
	}
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := saveApprovalRule(ctx, tx, workspaceID, actor.UserID, row, chosen, c.RequestID(),
			timestamp.Now()); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if errors.Is(err, errRecipientNotOffered) {
		return invalid("Choose recipients of this email.")
	}
	if err != nil {
		return unavailable(err)
	}
	return s.approvalsAnswer(c, workspaceID, actor.UserID, admin)
}

func (s *Service) removeApprovalRule(c *httpx.Ctx) error {
	workspaceID, actor, admin, err := s.approvalsMember(c)
	if err != nil {
		return err
	}
	ruleID := c.Path("rule_id")
	ctx := c.Context()
	adminFlag := int64(0)
	if admin {
		adminFlag = 1
	}
	removed, err := func() (bool, error) {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return false, err
		}
		defer tx.Rollback()
		var driver, key, label string
		err = tx.QueryRowContext(ctx, "DELETE FROM agent_approval_rules WHERE id = $1 AND workspace_id = $2 "+
			"AND ($3 = 1 OR user_id = $4) RETURNING user_id, rule_key, label", ruleID, workspaceID, adminFlag,
			actor.UserID).Scan(&driver, &key, &label)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		actorID := actor.UserID
		var resource *id.ID
		if parsed, err := id.Parse(ruleID); err == nil {
			resource = &parsed
		}
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID,
			Action: "agent_approval.rule_removed", Outcome: audit.Success, ResourceType: "agent_approval",
			ResourceID: resource, RequestID: c.RequestID(), Now: timestamp.Now(), Metadata: map[string]any{
				"rule_key": key, "label": label, "driver_id": driver}}); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	if !removed {
		return notFound()
	}
	return s.approvalsAnswer(c, workspaceID, actor.UserID, admin)
}
