package agent

// The people's side of the agent sandboxes (Rust agent/sandbox.rs, second half): the answer to an egress card, a
// typed yes, the cards of a conversation, and the agent card's sandbox settings and Internet access page (owners
// and admins).

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"golang.org/x/net/publicsuffix"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const (
	defaultIdleMinutes = 30
	defaultCPUMinutes  = 600
	defaultEgressBytes = 2 * 1024 * 1024 * 1024
	defaultModelTokens = 20_000_000
	maxCPUMinutes      = 100_000
	maxEgressBytes     = 1024 * 1024 * 1024 * 1024
	maxModelTokens     = 10_000_000_000
	egressLogRows      = 100
)

func init() {
	typedAnswer = sandboxTypedAnswer
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("GET /api/v1/workspaces/{workspace_id}/agents/egress-requests", s.conversationRequests)
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agents/egress-requests/{request_id}", s.answerEgress)
		r.HandleUndocumented("GET /api/v1/workspaces/{workspace_id}/agents/{agent_id}/sandbox", s.readSandbox)
		r.HandleUndocumented("PUT /api/v1/workspaces/{workspace_id}/agents/{agent_id}/sandbox", s.saveSandbox)
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agents/{agent_id}/egress-rules", s.addRule)
		r.HandleUndocumented("DELETE /api/v1/workspaces/{workspace_id}/agents/{agent_id}/egress-rules/{rule_id}", s.deleteRule)
	})
}

type egressAnswer int

const (
	answerOnce egressAnswer = iota
	answerAlways
	answerDeny
)

// answerRefusals are the problems of a refused answer.
var answerRefusals = map[string]struct {
	status       int
	code, detail string
}{
	"answered":        {http.StatusConflict, "egress_request_answered", "This request already has an answer."},
	"expired":         {http.StatusGone, "egress_request_expired", "This request waited too long. The agent asks again at its next try."},
	"driver_only":     {http.StatusForbidden, "egress_driver_only", "Only the person the agent works for in this thread can allow once."},
	"admin_only":      {http.StatusForbidden, "egress_admin_only", "Ask an admin: only workspace owners and admins can make a rule."},
	"driver_or_admin": {http.StatusForbidden, "egress_driver_or_admin", "Only the person the agent works for, or an admin, can deny."},
	"risky":           {http.StatusConflict, "egress_risky_host", "This host always asks: it cannot be allowed always."},
	"default_no_rule": {http.StatusConflict, "egress_default_no_rule",
		"The default agent has no internet access rules: allow once or deny in this thread."},
}

// mayAnswer: Allow once only the driver; Allow always and a deny rule only owners and admins, and never for a risky
// host; Deny the driver or an owner/admin. "" when allowed.
func mayAnswer(answer egressAnswer, always, isDriver, isAdmin bool, host string) string {
	switch {
	case answer == answerOnce && !isDriver:
		return "driver_only"
	case answer == answerAlways && !isAdmin:
		return "admin_only"
	case answer == answerAlways && IsRisky(host):
		return "risky"
	case answer == answerDeny && !(isDriver || isAdmin):
		return "driver_or_admin"
	case answer == answerDeny && always && !isAdmin:
		return "admin_only"
	}
	return ""
}

func (s *Service) answerEgress(c *httpx.Ctx) error {
	var body struct {
		Answer string `json:"answer"`
		Always bool   `json:"always" default:""`
		All    bool   `json:"all" default:""`
	}
	if !axumJSONLoose(c, &body) {
		return nil
	}
	if _, err := s.sandboxKeys(); err != nil {
		return err
	}
	current, err := s.auth.Require(c)
	if err != nil {
		return err
	}
	workspaceID, errW := id.Parse(c.Path("workspace_id"))
	requestID, errR := id.Parse(c.Path("request_id"))
	if errW != nil || errR != nil {
		return notFound()
	}
	var answer egressAnswer
	switch body.Answer {
	case "allow_once":
		answer = answerOnce
	case "allow_always":
		answer = answerAlways
	case "deny":
		answer = answerDeny
	default:
		return apiError(http.StatusUnprocessableEntity, "invalid_answer", "The answer is allow_once, allow_always or deny.")
	}
	always := body.Always && answer == answerDeny
	ctx := c.Context()
	var view map[string]any
	refused := ""
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Guests and people outside the workspace see nothing here.
		actor, err := access.Actor(ctx, tx, workspaceID, current.User.ID)
		if err != nil {
			return err
		}
		if actor == nil {
			refused = "not_found"
			return nil
		}
		if view, refused, err = answerIn(ctx, tx, workspaceID, current.User.ID, actor.Can(policy.AgentsManage), requestID,
			answer, always, body.All, c.RequestID()); err != nil || refused != "" {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	if refused == "not_found" {
		return notFound()
	}
	if problem, ok := answerRefusals[refused]; ok {
		return apiError(problem.status, problem.code, problem.detail)
	}
	return c.OK(view)
}

type cardRequest struct {
	id, host  string
	port      int64
	status    string
	expiresAt *int64
}

func shownStatus(status string, expiresAt *int64, now int64) string {
	if status == "pending" && expiresAt != nil && *expiresAt <= now {
		return "expired"
	}
	return status
}

const siblingsSQL = "SELECT DISTINCT r.id, r.host, r.port, r.status, r.expires_at, r.created_at " +
	"FROM agent_egress_request_calls a JOIN agent_egress_request_calls b ON b.call_id = a.call_id " +
	"JOIN agent_egress_requests r ON r.id = b.request_id WHERE a.request_id = $1 ORDER BY r.created_at, r.id"

func cardRequests(ctx context.Context, q db.Querier, requestID string) ([]cardRequest, error) {
	rows, err := q.QueryContext(ctx, siblingsSQL, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []cardRequest
	for rows.Next() {
		var r cardRequest
		var expires sql.NullInt64
		var created int64
		if err := rows.Scan(&r.id, &r.host, &r.port, &r.status, &expires, &created); err != nil {
			return nil, err
		}
		r.expiresAt = nullInt(expires)
		list = append(list, r)
	}
	return list, rows.Err()
}

// answerIn records the answer (with all: the same answer to every other waiting request on the same cards that user
// may give), a rule when it makes one, an audit row each, and, once nothing on those cards waits any more, the
// continuation for the original driver.
func answerIn(ctx context.Context, tx *sql.Tx, workspaceID, user id.ID, isAdmin bool, requestID id.ID, answer egressAnswer,
	always, all bool, auditRequest string) (map[string]any, string, error) {
	now := int64(timestamp.Now())
	var (
		agent, driver, threadKey, host, status string
		port                                   int64
		expires                                sql.NullInt64
	)
	err := tx.QueryRowContext(ctx, "SELECT agent_user_id, driver_user_id, thread_key, host, port, status, expires_at "+
		"FROM agent_egress_requests WHERE id = $1 AND workspace_id = $2", requestID, workspaceID).Scan(&agent, &driver,
		&threadKey, &host, &port, &status, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "not_found", nil
	}
	if err != nil {
		return nil, "", err
	}
	if status != "pending" {
		return nil, "answered", nil
	}
	if expires.Valid && expires.Int64 <= now {
		return nil, "expired", nil
	}
	isDriver := driver == user.String()
	if refused := mayAnswer(answer, always, isDriver, isAdmin, host); refused != "" {
		return nil, refused, nil
	}
	// The default agent serves every workspace and has no rules page: it gets no rules (a rule is per agent).
	if answer == answerAlways || (answer == answerDeny && always) {
		bot, err := BotUserID(ctx, tx)
		if err != nil {
			return nil, "", err
		}
		if bot != nil && agent == bot.String() {
			return nil, "default_no_rule", nil
		}
	}
	waiting := func(r cardRequest) bool {
		return r.status == "pending" && !(r.expiresAt != nil && *r.expiresAt <= now)
	}
	targets := []cardRequest{{id: requestID.String(), host: host, port: port}}
	if all {
		siblings, err := cardRequests(ctx, tx, requestID.String())
		if err != nil {
			return nil, "", err
		}
		for _, sibling := range siblings {
			if sibling.id != targets[0].id && waiting(sibling) && mayAnswer(answer, always, isDriver, isAdmin, sibling.host) == "" {
				targets = append(targets, sibling)
			}
		}
	}
	// Allowed (once, or with the new rule) for this thread and driver for AllowOnceMs; denied here for good.
	newStatus, expiresAt := "denied", (*int64)(nil)
	if answer != answerDeny {
		at := now + AllowOnceMs
		newStatus, expiresAt = "allowed", &at
	}
	var rule *string
	switch {
	case answer == answerAlways:
		allow := "allow"
		rule = &allow
	case answer == answerDeny && always:
		deny := "deny"
		rule = &deny
	}
	event := "agent_egress.deny"
	switch {
	case rule != nil:
		event = "agent_egress.rule_create"
	case answer == answerOnce:
		event = "agent_egress.allow_once"
	}
	for _, target := range targets {
		if _, err := tx.ExecContext(ctx, "UPDATE agent_egress_requests SET status = $2, decided_by = $3, decided_at = $4, "+
			"expires_at = $5 WHERE id = $1", target.id, newStatus, user, now, expiresAt); err != nil {
			return nil, "", err
		}
		if rule != nil {
			if _, err := tx.ExecContext(ctx, "INSERT INTO agent_egress_rules (id, workspace_id, agent_user_id, host, port, "+
				"action, created_by, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (agent_user_id, host, port) "+
				"DO UPDATE SET action = excluded.action, created_by = excluded.created_by, created_at = excluded.created_at",
				id.New(), workspaceID, agent, target.host, target.port, *rule, user, now); err != nil {
				return nil, "", err
			}
		}
		var resource *id.ID
		if parsed, err := id.Parse(target.id); err == nil {
			resource = &parsed
		}
		actor := user
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actor, Action: event, Outcome: audit.Success,
			ResourceType: "agent_egress_request", ResourceID: resource, RequestID: auditRequest,
			Metadata: map[string]any{"agent_user_id": agent, "host": target.host, "port": target.port, "rule": rule},
			Now:      timestamp.Millis(now)}); err != nil {
			return nil, "", err
		}
	}
	// The run goes on once nothing on its cards waits, as the original driver's, whoever clicked.
	siblings, err := cardRequests(ctx, tx, requestID.String())
	if err != nil {
		return nil, "", err
	}
	stillWaiting := false
	for _, sibling := range siblings {
		stillWaiting = stillWaiting || waiting(sibling)
	}
	var conversationID string
	var root sql.NullString
	err = tx.QueryRowContext(ctx, "SELECT conversation_id, root_message_id FROM agent_threads WHERE thread_key = $1 "+
		"AND workspace_id = $2", threadKey, workspaceID).Scan(&conversationID, &root)
	thread := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", err
	}
	if thread && !stillWaiting {
		var by string
		if err := tx.QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", user).Scan(&by); err != nil {
			return nil, "", err
		}
		answerName := "deny"
		switch {
		case answer == answerOnce:
			answerName = "allow_once"
		case answer == answerAlways:
			answerName = "allow_always"
		case rule != nil:
			answerName = "deny_always"
		}
		action := map[string]any{"type": "egress", "answer": answerName, "host": host, "port": port, "by": by,
			"by_driver": isDriver, "request_id": requestID.String()}
		if len(siblings) > 1 {
			hosts := []any{}
			for _, sibling := range siblings {
				hosts = append(hosts, map[string]any{"host": sibling.host, "port": sibling.port,
					"status": shownStatus(sibling.status, sibling.expiresAt, now)})
			}
			action["hosts"] = hosts
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, "+
			"root_message_id, author_id, kind, created_at, action, agent_user_id) VALUES ($1, $2, $3, $4, $5, $6, 'action', "+
			"$7, $8, $9)", id.New(), workspaceID, conversationID, threadKey, nullString(root), driver, now, Canonical(action),
			agent); err != nil {
			return nil, "", err
		}
	}
	answered := make([]string, 0, len(targets))
	for _, target := range targets {
		answered = append(answered, target.id)
	}
	return map[string]any{"status": newStatus, "host": host, "port": port, "expires_at": expiresAt, "rule": rule,
		"answered": answered, "continued": !stillWaiting}, "", nil
}

// sandboxTypedAnswer is a typed yes of author in the agent's thread: with exactly one request of the thread's latest
// run waiting for author as the driver, an Allow once by them; with several, their host:port.
func sandboxTypedAnswer(ctx context.Context, tx *sql.Tx, workspaceID, threadKey, author, messageID id.ID) (bool, []string, error) {
	now := int64(timestamp.Now())
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT r.id, r.host, r.port FROM agent_egress_requests r "+
		"JOIN agent_egress_request_calls l ON l.request_id = r.id JOIN agent_sandbox_calls c ON c.id = l.call_id "+
		"WHERE r.workspace_id = $1 AND r.thread_key = $2 AND r.driver_user_id = $3 AND r.status = 'pending' "+
		"AND (r.expires_at IS NULL OR r.expires_at > $4) "+
		"AND c.started_at >= COALESCE((SELECT MAX(i.created_at) FROM agent_inputs i WHERE i.thread_key = $2), 0) "+
		"ORDER BY r.id", workspaceID, threadKey, author, now)
	if err != nil {
		return false, nil, err
	}
	type waiting struct {
		id, host string
		port     int64
	}
	var list []waiting
	for rows.Next() {
		var w waiting
		if err := rows.Scan(&w.id, &w.host, &w.port); err != nil {
			rows.Close()
			return false, nil, err
		}
		list = append(list, w)
	}
	rows.Close()
	switch len(list) {
	case 0:
		return false, nil, nil
	case 1:
		request, err := id.Parse(list[0].id)
		if err != nil {
			return false, nil, nil
		}
		_, refused, err := answerIn(ctx, tx, workspaceID, author, false, request, answerOnce, false, false,
			"chat-message:"+messageID.String())
		return err == nil && refused == "", nil, err
	}
	several := make([]string, 0, len(list))
	for _, w := range list {
		several = append(several, w.host+":"+itoa(int(w.port)))
	}
	return false, several, nil
}

// viewerMay is what the viewer may answer on a pending card: Allow once, Allow always, Deny.
func viewerMay(isDriver, isAdmin bool, host string) (bool, bool, bool) {
	may := func(answer egressAnswer) bool { return mayAnswer(answer, false, isDriver, isAdmin, host) == "" }
	return may(answerOnce), may(answerAlways), may(answerDeny)
}

func (s *Service) conversationRequests(c *httpx.Ctx) error {
	if _, err := s.sandboxKeys(); err != nil {
		return err
	}
	query := httpx.ParseQuery(c.R.URL.RawQuery)
	values, ok := query["conversation_id"]
	if !ok || len(values) != 1 {
		return httpx.NewError(http.StatusBadRequest, "invalid_query", "Invalid query", "The query is not valid.")
	}
	current, err := s.auth.Require(c)
	if err != nil {
		return err
	}
	workspaceID, errW := id.Parse(c.Path("workspace_id"))
	conversationID, errC := id.Parse(values[0])
	if errW != nil || errC != nil {
		return notFound()
	}
	ctx := c.Context()
	user := current.User.ID
	actor, err := access.Actor(ctx, s.db.Pool(), workspaceID, user)
	if err != nil {
		return unavailable(err)
	}
	if actor == nil {
		return notFound()
	}
	isAdmin := actor.Can(policy.AgentsManage)
	var readable db.Flag
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM chat_conversations c WHERE c.id = $1 "+
		"AND c.workspace_id = $2 AND (c.kind = 'public' OR EXISTS (SELECT 1 FROM chat_members cm WHERE cm.conversation_id = c.id "+
		"AND cm.user_id = $3)) AND "+chat.ReachableDm()+")", conversationID, workspaceID, user).Scan(&readable); err != nil {
		return unavailable(err)
	}
	if !readable {
		return notFound()
	}
	now := int64(timestamp.Now())
	bot, err := BotUserID(ctx, s.db.Pool())
	if err != nil {
		return unavailable(err)
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT r.id, r.agent_user_id, r.host, r.port, r.status, r.driver_user_id, r.expires_at, "+
		"r.decided_at, m.id AS message_id, driver.display_name AS driver_name, decider.display_name AS decided_by_name, "+
		"(SELECT ru.action FROM agent_egress_rules ru WHERE ru.agent_user_id = r.agent_user_id AND ru.host = r.host "+
		"AND ru.port = r.port) AS rule FROM agent_egress_requests r JOIN agent_egress_request_calls l ON l.request_id = r.id "+
		"JOIN agent_threads t ON t.thread_key = r.thread_key JOIN chat_messages m ON m.conversation_id = t.conversation_id "+
		"AND m.author_id = r.agent_user_id AND m.nonce IS NOT NULL AND m.nonce = 'egress:' || l.call_id "+
		"JOIN users driver ON driver.id = r.driver_user_id LEFT JOIN users decider ON decider.id = r.decided_by "+
		"WHERE r.workspace_id = $1 AND t.conversation_id = $2 ORDER BY r.created_at DESC, r.id LIMIT 200",
		workspaceID, conversationID)
	if err != nil {
		return unavailable(err)
	}
	defer rows.Close()
	requests := []any{}
	for rows.Next() {
		var (
			requestID, agent, host, status, driverID, messageID, driverName string
			port                                                            int64
			expires, decided                                                sql.NullInt64
			decidedBy, rule                                                 sql.NullString
		)
		if err := rows.Scan(&requestID, &agent, &host, &port, &status, &driverID, &expires, &decided, &messageID, &driverName,
			&decidedBy, &rule); err != nil {
			return unavailable(err)
		}
		shown := shownStatus(status, nullInt(expires), now)
		once, always, deny := false, false, false
		// The default agent serves every workspace, so it keeps no rules: each host is allowed once.
		defaultAgent := bot != nil && agent == bot.String()
		if shown == "pending" {
			once, always, deny = viewerMay(driverID == user.String(), isAdmin, host)
			always = always && !defaultAgent
		}
		requests = append(requests, map[string]any{"id": requestID, "message_id": messageID, "risky": IsRisky(host),
			"default_agent": defaultAgent, "host": host, "port": port, "status": shown, "expires_at": nullInt(expires),
			"driver_id": driverID, "driver_name": driverName, "decided_by_name": nullString(decidedBy), "decided_at": nullInt(decided),
			"rule": nullString(rule), "can_allow_once": once, "can_allow_always": always, "can_deny": deny})
	}
	if err := rows.Err(); err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"requests": requests})
}

// managedAgent is the agent's user id when the caller is an owner or admin of the workspace and agent is one of its
// live custom agents (by profile id). Guests and outsiders: not found; members: forbidden.
func managedAgent(ctx context.Context, q db.Querier, workspaceID, user id.ID, agent string) (string, error) {
	actor, err := access.Actor(ctx, q, workspaceID, user)
	if err != nil {
		return "", unavailable(err)
	}
	if actor == nil {
		return "", notFound()
	}
	var agentUser string
	err = q.QueryRowContext(ctx, "SELECT user_id FROM agent_profiles WHERE id = $1 AND workspace_id = $2 AND deleted_at IS NULL",
		agent, workspaceID).Scan(&agentUser)
	if errors.Is(err, sql.ErrNoRows) {
		return "", notFound()
	}
	if err != nil {
		return "", unavailable(err)
	}
	if !actor.Can(policy.AgentsManage) {
		return "", apiError(http.StatusForbidden, "forbidden", "Only owners and admins can manage an agent's sandbox.")
	}
	return agentUser, nil
}

// sandboxView is the settings, this month's use, the rules, the pending requests and the latest connections.
func sandboxView(ctx context.Context, q db.Querier, agentUser string, viewer id.ID) (map[string]any, error) {
	now := int64(timestamp.Now())
	var enabled, idle, cpu, egress, tokens, updated int64
	err := q.QueryRowContext(ctx, "SELECT enabled, idle_minutes, cpu_minutes_month, egress_bytes_month, model_tokens_month, "+
		"updated_at FROM agent_sandbox_settings WHERE agent_user_id = $1", agentUser).Scan(&enabled, &idle, &cpu, &egress,
		&tokens, &updated)
	var settings map[string]any
	switch {
	case errors.Is(err, sql.ErrNoRows):
		settings = map[string]any{"enabled": false, "idle_minutes": defaultIdleMinutes, "cpu_minutes_month": defaultCPUMinutes,
			"egress_bytes_month": defaultEgressBytes, "model_tokens_month": defaultModelTokens, "updated_at": nil}
	case err != nil:
		return nil, err
	default:
		settings = map[string]any{"enabled": enabled == 1, "idle_minutes": idle, "cpu_minutes_month": cpu,
			"egress_bytes_month": egress, "model_tokens_month": tokens, "updated_at": updated}
	}
	monthKey := month(now)
	var usedCPU, usedEgress, usedTokens int64
	err = q.QueryRowContext(ctx, "SELECT cpu_ms, egress_bytes, model_tokens FROM agent_sandbox_usage WHERE agent_user_id = $1 "+
		"AND month = $2", agentUser, monthKey).Scan(&usedCPU, &usedEgress, &usedTokens)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	rules := []any{}
	ruleRows, err := q.QueryContext(ctx, "SELECT r.id, r.host, r.port, r.action, r.created_at, r.last_used_at, "+
		"u.display_name AS created_by_name FROM agent_egress_rules r LEFT JOIN users u ON u.id = r.created_by "+
		"WHERE r.agent_user_id = $1 ORDER BY r.host, r.port", agentUser)
	if err != nil {
		return nil, err
	}
	for ruleRows.Next() {
		var ruleID, host, action string
		var port, created int64
		var lastUsed sql.NullInt64
		var by sql.NullString
		if err := ruleRows.Scan(&ruleID, &host, &port, &action, &created, &lastUsed, &by); err != nil {
			ruleRows.Close()
			return nil, err
		}
		rules = append(rules, map[string]any{"id": ruleID, "host": host, "port": port, "action": action,
			"created_by_name": nullString(by), "created_at": created, "last_used_at": nullInt(lastUsed)})
	}
	ruleRows.Close()
	pending := []any{}
	pendingRows, err := q.QueryContext(ctx, "SELECT r.id, r.host, r.port, r.driver_user_id, r.created_at, r.expires_at, "+
		"u.display_name AS driver_name FROM agent_egress_requests r JOIN users u ON u.id = r.driver_user_id "+
		"WHERE r.agent_user_id = $1 AND r.status = 'pending' AND (r.expires_at IS NULL OR r.expires_at > $2) "+
		"ORDER BY r.created_at DESC, r.id", agentUser, now)
	if err != nil {
		return nil, err
	}
	for pendingRows.Next() {
		var requestID, host, driver, driverName string
		var port, created int64
		var expires sql.NullInt64
		if err := pendingRows.Scan(&requestID, &host, &port, &driver, &created, &expires, &driverName); err != nil {
			pendingRows.Close()
			return nil, err
		}
		once, always, deny := viewerMay(driver == viewer.String(), true, host)
		pending = append(pending, map[string]any{"id": requestID, "risky": IsRisky(host), "host": host, "port": port,
			"driver_name": driverName, "created_at": created, "expires_at": nullInt(expires), "can_allow_once": once,
			"can_allow_always": always, "can_deny": deny})
	}
	pendingRows.Close()
	log := []any{}
	logRows, err := q.QueryContext(ctx, "SELECT l.id, l.host, l.port, l.decision, l.reason, l.bytes_up, l.bytes_down, "+
		"l.created_at, u.display_name AS driver_name FROM agent_egress_log l LEFT JOIN users u ON u.id = l.driver_user_id "+
		"WHERE l.agent_user_id = $1 ORDER BY l.created_at DESC, l.id DESC LIMIT $2", agentUser, egressLogRows)
	if err != nil {
		return nil, err
	}
	for logRows.Next() {
		var logID, host, decision, reason string
		var port, up, down, created int64
		var driverName sql.NullString
		if err := logRows.Scan(&logID, &host, &port, &decision, &reason, &up, &down, &created, &driverName); err != nil {
			logRows.Close()
			return nil, err
		}
		log = append(log, map[string]any{"id": logID, "host": host, "port": port, "decision": decision, "reason": reason,
			"bytes_up": up, "bytes_down": down, "driver_name": nullString(driverName), "created_at": created})
	}
	logRows.Close()
	return map[string]any{"settings": settings, "usage": map[string]any{"month": monthKey, "cpu_ms": usedCPU,
		"egress_bytes": usedEgress, "model_tokens": usedTokens}, "rules": rules, "pending": pending, "log": log}, nil
}

// sandboxPage checks the keys and the session and parses the workspace id of the sandbox pages.
func (s *Service) sandboxPage(c *httpx.Ctx) (id.ID, id.ID, error) {
	if _, err := s.sandboxKeys(); err != nil {
		return id.ID{}, id.ID{}, err
	}
	current, err := s.auth.Require(c)
	if err != nil {
		return id.ID{}, id.ID{}, err
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return id.ID{}, id.ID{}, err
	}
	return workspaceID, current.User.ID, nil
}

func (s *Service) readSandbox(c *httpx.Ctx) error {
	workspaceID, user, err := s.sandboxPage(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	agentUser, err := managedAgent(ctx, s.db.Pool(), workspaceID, user, c.Path("agent_id"))
	if err != nil {
		return err
	}
	view, err := sandboxView(ctx, s.db.Pool(), agentUser, user)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}

type sandboxSettings struct {
	Enabled          bool  `json:"enabled"`
	IdleMinutes      int64 `json:"idle_minutes"`
	CPUMinutesMonth  int64 `json:"cpu_minutes_month"`
	EgressBytesMonth int64 `json:"egress_bytes_month"`
	ModelTokensMonth int64 `json:"model_tokens_month"`
}

func checkSandboxSettings(body *sandboxSettings) string {
	switch {
	case body.IdleMinutes < 5 || body.IdleMinutes > 120:
		return "The idle time must be 5 to 120 minutes."
	case body.CPUMinutesMonth < 0 || body.CPUMinutesMonth > maxCPUMinutes:
		return "The CPU minutes per month must be 0 to 100,000."
	case body.EgressBytesMonth < 0 || body.EgressBytesMonth > maxEgressBytes:
		return "The internet traffic per month must be 0 to 1 TiB."
	case body.ModelTokensMonth < 0 || body.ModelTokensMonth > maxModelTokens:
		return "The model tokens per month must be 0 to 10 billion."
	}
	return ""
}

// managedWrite runs write in a transaction for the managed agent and answers the page.
func (s *Service) managedWrite(c *httpx.Ctx, workspaceID, user id.ID, status int,
	write func(ctx context.Context, tx *sql.Tx, agentUser string, now timestamp.Millis) error) error {
	ctx := c.Context()
	var view map[string]any
	var problem error
	err := func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		agentUser, err := managedAgent(ctx, tx, workspaceID, user, c.Path("agent_id"))
		if err != nil {
			problem = err
			return nil
		}
		if err := write(ctx, tx, agentUser, timestamp.Now()); err != nil {
			var httpErr *httpx.Error
			if errors.As(err, &httpErr) {
				problem = err
				return nil
			}
			return err
		}
		if view, err = sandboxView(ctx, tx, agentUser, user); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	if problem != nil {
		return problem
	}
	return c.JSON(status, view)
}

func (s *Service) saveSandbox(c *httpx.Ctx) error {
	var body sandboxSettings
	if !axumJSON(c, &body) {
		return nil
	}
	workspaceID, user, err := s.sandboxPage(c)
	if err != nil {
		return err
	}
	if detail := checkSandboxSettings(&body); detail != "" {
		return invalid(detail)
	}
	return s.managedWrite(c, workspaceID, user, http.StatusOK, func(ctx context.Context, tx *sql.Tx, agentUser string,
		now timestamp.Millis) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_sandbox_settings (agent_user_id, workspace_id, enabled, idle_minutes, "+
			"cpu_minutes_month, egress_bytes_month, model_tokens_month, updated_by, updated_at) VALUES ($1, $2, $3, $4, $5, $6, "+
			"$7, $8, $9) ON CONFLICT (agent_user_id) DO UPDATE SET enabled = excluded.enabled, idle_minutes = excluded.idle_minutes, "+
			"cpu_minutes_month = excluded.cpu_minutes_month, egress_bytes_month = excluded.egress_bytes_month, "+
			"model_tokens_month = excluded.model_tokens_month, updated_by = excluded.updated_by, updated_at = excluded.updated_at",
			agentUser, workspaceID, boolFlag(body.Enabled), body.IdleMinutes, body.CPUMinutesMonth, body.EgressBytesMonth,
			body.ModelTokensMonth, user, now); err != nil {
			return err
		}
		if !body.Enabled {
			if agentID, err := id.Parse(agentUser); err == nil {
				if err := SwitchOffSandbox(ctx, tx, agentID, "the sandbox was switched off", int64(now)); err != nil {
					return err
				}
			}
		}
		return s.recordAgentAudit(ctx, tx, workspaceID, user, "agent_sandbox.settings_update", agentUser, c.RequestID(),
			map[string]any{"enabled": body.Enabled, "idle_minutes": body.IdleMinutes, "cpu_minutes_month": body.CPUMinutesMonth,
				"egress_bytes_month": body.EgressBytesMonth, "model_tokens_month": body.ModelTokensMonth}, now)
	})
}

func (s *Service) recordAgentAudit(ctx context.Context, tx *sql.Tx, workspaceID, user id.ID, action, agentUser,
	request string, metadata map[string]any, now timestamp.Millis) error {
	var resource *id.ID
	if parsed, err := id.Parse(agentUser); err == nil {
		resource = &parsed
	}
	return audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &user, Action: action, Outcome: audit.Success,
		ResourceType: "agent", ResourceID: resource, RequestID: request, Metadata: metadata, Now: now})
}

// CheckRuleHost is a rule's host as stored (api.example.com or *.example.com), or why it is refused: *, IP literals,
// orbit.internal, Orbit's own host, a public suffix or a wildcard on one, and allow rules for risky hosts.
func CheckRuleHost(raw string, allow bool, ownHost string) (string, string) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	base, wildcard := strings.CutPrefix(raw, "*.")
	if strings.Contains(base, "*") || raw == "*" {
		return "", "A wildcard is only allowed as `*.` at the start, for example *.example.com."
	}
	host, ok := NormalizeHost(base)
	if !ok {
		return "", "Not a host name. IP addresses are never allowed."
	}
	rule := host
	if wildcard {
		rule = "*." + host
	}
	orbit := func(name string) bool { return name == host || RuleMatches(rule, name) }
	if orbit("orbit.internal") || (ownHost != "" && orbit(ownHost)) {
		return "", "Orbit is reached through orbit.internal only: no rule can name it."
	}
	if suffix, _ := publicsuffix.PublicSuffix(host); suffix == "" || suffix == host {
		return "", "This is a public suffix (like com, co.uk or github.io): name a host or domain under it."
	}
	if allow && (IsRisky(host) || (wildcard && IsRisky("x."+host))) {
		return "", "This host always asks: it cannot be allowed always."
	}
	return rule, ""
}

func (s *Service) addRule(c *httpx.Ctx) error {
	var body struct {
		Host   string `json:"host"`
		Port   *int64 `json:"port"`
		Action string `json:"action"`
	}
	if !axumJSON(c, &body) {
		return nil
	}
	workspaceID, user, err := s.sandboxPage(c)
	if err != nil {
		return err
	}
	port := int64(443)
	if body.Port != nil {
		port = *body.Port
	}
	if body.Action != "allow" && body.Action != "deny" {
		return invalid("The action is allow or deny.")
	}
	if port < 1 || port > 65_535 {
		return invalid("The port must be 1 to 65535.")
	}
	// Check the rule only for people who may make one: a member learns nothing from the answer.
	host, refusal := CheckRuleHost(body.Host, body.Action == "allow", s.ownHost())
	return s.managedWrite(c, workspaceID, user, http.StatusCreated, func(ctx context.Context, tx *sql.Tx, agentUser string,
		now timestamp.Millis) error {
		if refusal != "" {
			return invalid(refusal)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_egress_rules (id, workspace_id, agent_user_id, host, port, action, "+
			"created_by, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (agent_user_id, host, port) "+
			"DO UPDATE SET action = excluded.action, created_by = excluded.created_by, created_at = excluded.created_at",
			id.New(), workspaceID, agentUser, host, port, body.Action, user, now); err != nil {
			return err
		}
		return s.recordAgentAudit(ctx, tx, workspaceID, user, "agent_egress.rule_create", agentUser, c.RequestID(),
			map[string]any{"agent_user_id": agentUser, "host": host, "port": port, "rule": body.Action}, now)
	})
}

func (s *Service) deleteRule(c *httpx.Ctx) error {
	workspaceID, user, err := s.sandboxPage(c)
	if err != nil {
		return err
	}
	return s.managedWrite(c, workspaceID, user, http.StatusOK, func(ctx context.Context, tx *sql.Tx, agentUser string,
		now timestamp.Millis) error {
		var host, action string
		var port int64
		err := tx.QueryRowContext(ctx, "DELETE FROM agent_egress_rules WHERE id = $1 AND agent_user_id = $2 "+
			"RETURNING host, port, action", c.Path("rule_id"), agentUser).Scan(&host, &port, &action)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound()
		}
		if err != nil {
			return err
		}
		return s.recordAgentAudit(ctx, tx, workspaceID, user, "agent_egress.rule_delete", agentUser, c.RequestID(),
			map[string]any{"agent_user_id": agentUser, "host": host, "port": port, "rule": action}, now)
	})
}
