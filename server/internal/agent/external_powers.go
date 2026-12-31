package agent

// The powers of an external agent (agent/external/powers.go): mail, the browser and routines. They act for the
// person who wrote the event the agent works on (its driver), through the same tool routes as our own agents: a
// short agent session of that person for the external agent's bot user, in its thread, makes the call in this
// process (like orbit_api, api_call.go). So the rules stay the same: mail only in a DM of the driver and the agent,
// every question is an approval card for the driver (their Always allow and recipient rules apply), the browser is
// the driver's desktop or cloud browser with its own refusals (never a password or payment field), and each step has
// its audit row. Orbit, not the agent, posts the question card, and the driver's answer reaches the agent as a new
// event; the same call then passes.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
)

// PowerEventMaxAgeMs is how old an event may be for a power call: an hour, as a routine run.
const PowerEventMaxAgeMs = 60 * 60 * 1_000

// powerAnswerMax is the largest answer of a power call (a browser screenshot is an image).
const powerAnswerMax = 8 << 20

// The tools of each power: the same names as our agents' tools. No work_from_mail (a sandbox), and no
// browser_save_oauth_client (an app's secret is an owner's own step).
var (
	powerMailRead = []string{"mail_list", "mail_search", "mail_read"}
	powerMailSend = []string{"mail_draft", "mail_attach", "mail_send"}
	powerRoutines = []string{"schedule_routine", "update_routine", "list_routine_triggers", "create_routine_trigger",
		"update_routine_trigger", "list_routines"}
)

// PowerBrowserTools are the browser tools of the browser power.
func PowerBrowserTools() []string {
	return slices.DeleteFunc(slices.Clone(BrowserTools), func(tool string) bool { return tool == "browser_save_oauth_client" })
}

// ExternalPowerTools are the tools of an external agent's session: those of its card's powers, never more.
func ExternalPowerTools(scopes string) []string {
	tools := []string{}
	for _, scope := range strings.Fields(scopes) {
		switch scope {
		case "mail:read":
			tools = append(tools, powerMailRead...)
		case "mail:send":
			tools = append(tools, powerMailSend...)
		case "browser":
			tools = append(tools, PowerBrowserTools()...)
		case "routines":
			tools = append(tools, powerRoutines...)
		case "code":
			tools = append(tools, CodeTools...)
		}
	}
	return tools
}

// PowerRoute is the tool route of a power's tool ("mail", "browser", "scheduled" or "code"); "" for another tool.
func PowerRoute(tool string) string {
	switch {
	case slices.Contains(powerMailRead, tool) || slices.Contains(powerMailSend, tool):
		return "mail"
	case slices.Contains(PowerBrowserTools(), tool):
		return "browser"
	case slices.Contains(powerRoutines, tool):
		return "scheduled"
	case slices.Contains(CodeTools, tool):
		return "code"
	}
	return ""
}

// powerEvent is the event a power call names.
type powerEvent struct {
	conversationID id.ID
	root           *string
	threadKey      id.ID
	driver         id.ID
	driverName     string
	run            string
}

// loadPowerEvent is the agent's own event, at most an hour old, written by a person who may use the agent now.
func (s *Service) loadPowerEvent(ctx context.Context, call external.PowerRequest) (*powerEvent, error) {
	pool := s.db.Pool()
	var (
		conversation, threadKey, author, name string
		root                                  sql.NullString
		bot                                   int64
	)
	err := pool.QueryRowContext(ctx, "SELECT i.conversation_id, i.root_message_id, i.thread_key, i.author_id, "+
		"u.display_name, (SELECT COUNT(*) FROM agent_profiles p WHERE p.user_id = i.author_id) "+
		"FROM agent_inputs i JOIN users u ON u.id = i.author_id WHERE i.message_id = $1 AND i.agent_user_id = $2 "+
		"AND i.workspace_id = $3 AND i.refused IS NULL AND i.thread_key IS NOT NULL AND i.created_at > $4",
		call.EventID, call.AgentUserID, call.WorkspaceID, int64(timestamp.Now())-PowerEventMaxAgeMs).
		Scan(&conversation, &root, &threadKey, &author, &name, &bot)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, external.ErrPowerEvent
	}
	if err != nil {
		return nil, err
	}
	event := &powerEvent{driverName: name}
	var e1, e2, e3 error
	event.conversationID, e1 = id.Parse(conversation)
	event.threadKey, e2 = id.Parse(threadKey)
	event.driver, e3 = id.Parse(author)
	if e1 != nil || e2 != nil || e3 != nil || bot > 0 || event.driver == call.AgentUserID {
		return nil, external.ErrPowerEvent
	}
	if donna, err := BotUserID(ctx, pool); err != nil {
		return nil, err
	} else if donna != nil && *donna == event.driver {
		return nil, external.ErrPowerEvent
	}
	if root.Valid {
		event.root = &root.String
	}
	// The person must still be allowed to use the agent ("Who can use this agent").
	if may, err := MayUse(ctx, pool, call.AgentUserID, event.driver); err != nil {
		return nil, err
	} else if !may {
		return nil, external.ErrPowerEvent
	}
	run, err := s.powerRun(ctx, call, event)
	if err != nil {
		return nil, err
	}
	event.run = run
	return event, nil
}

// powerRun is the run an event belongs to, for the browser's consent per run (browser.go): the event itself, or,
// when it answers one of the agent's questions (one came between the input before it and it, at most 30 minutes
// before it), the run of the input before that question. A chain of questions (a site, then an upload) keeps one run.
func (s *Service) powerRun(ctx context.Context, call external.PowerRequest, event *powerEvent) (string, error) {
	pool := s.db.Pool()
	rows, err := pool.QueryContext(ctx, "SELECT message_id, created_at FROM agent_inputs WHERE thread_key = $1 "+
		"AND agent_user_id = $2 AND message_id <= $3 ORDER BY message_id DESC LIMIT 20", event.threadKey,
		call.AgentUserID, call.EventID)
	if err != nil {
		return "", err
	}
	type input struct {
		id      string
		created int64
	}
	var inputs []input
	for rows.Next() {
		var in input
		if err := rows.Scan(&in.id, &in.created); err != nil {
			rows.Close()
			return "", err
		}
		inputs = append(inputs, in)
	}
	if err := rows.Close(); err != nil {
		return "", err
	}
	if len(inputs) == 0 {
		return call.EventID.String(), nil
	}
	for i, in := range inputs {
		after := in.created - ApprovalLifetimeMs
		if i+1 < len(inputs) && inputs[i+1].created > after {
			after = inputs[i+1].created
		}
		var asked db.Flag
		if err := pool.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM chat_messages WHERE conversation_id = $1 "+
			"AND thread_root_id IS NOT DISTINCT FROM $2 AND author_id = $3 AND nonce LIKE 'approve:%' "+
			"AND created_at > $4 AND created_at <= $5)", event.conversationID, event.root, call.AgentUserID, after,
			in.created).Scan(&asked); err != nil {
			return "", err
		}
		if !asked {
			return in.id, nil
		}
	}
	return inputs[len(inputs)-1].id, nil
}

// ExternalPower runs one power call for the driver of its event (external.Hooks.Power); external.ErrPowerEvent
// when the event is not one the agent may act on.
func (s *Service) ExternalPower(ctx context.Context, call external.PowerRequest) (*external.PowerAnswer, error) {
	route := PowerRoute(call.Tool)
	if route == "" {
		return &external.PowerAnswer{Answer: map[string]any{"status": "refused",
			"detail": "This is not a tool of the agent's powers."}}, nil
	}
	if s.api == nil || s.api() == nil {
		return &external.PowerAnswer{Answer: map[string]any{"status": "refused",
			"detail": "This server does not run the agent tools."}}, nil
	}
	event, err := s.loadPowerEvent(ctx, call)
	if err != nil {
		return nil, err
	}
	result := &external.PowerAnswer{DriverID: event.driver, DriverName: event.driverName}
	if call.Tool == "list_routines" {
		result.Answer, err = s.listPowerRoutines(ctx, call, event)
		return result, err
	}
	pool := s.db.Pool()
	now := int64(timestamp.Now())
	// The thread runs for the driver during this call only (the routes check it, RequireRunning).
	if _, err := pool.ExecContext(ctx, "INSERT INTO agent_threads (thread_key, workspace_id, conversation_id, "+
		"root_message_id, status, driver_user_id, waiting_for_user_id, updated_at, agent_user_id) "+
		"VALUES ($1, $2, $3, $4, 'running', $5, NULL, $6, $7) ON CONFLICT (thread_key) DO UPDATE SET status = 'running', "+
		"driver_user_id = excluded.driver_user_id, waiting_for_user_id = NULL, updated_at = excluded.updated_at",
		event.threadKey, call.WorkspaceID, event.conversationID, event.root, event.driver, now, call.AgentUserID); err != nil {
		return nil, err
	}
	after := "idle"
	defer func() {
		var waiting *id.ID
		if after == "waiting" {
			waiting = &event.driver
		}
		if _, err := pool.ExecContext(context.WithoutCancel(ctx), "UPDATE agent_threads SET status = $1, "+
			"waiting_for_user_id = $2, updated_at = $3 WHERE thread_key = $4 AND status = 'running'", after, waiting,
			int64(timestamp.Now()), event.threadKey); err != nil {
			slog.Warn("external power thread", "error", err.Error())
		}
	}()
	issued, err := issueSession(ctx, s.db, event.driver, call.WorkspaceID, &call.AgentUserID, &event.threadKey)
	if errors.Is(err, errNotMember) || errors.Is(err, errNoRun) {
		return nil, external.ErrPowerEvent
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		if _, err := pool.ExecContext(context.WithoutCancel(ctx), "DELETE FROM sessions WHERE token_hash = $1",
			session.TokenHash(issued.Token)); err != nil {
			slog.Warn("external power session", "error", err.Error())
		}
	}()
	arguments := call.Arguments
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	body := map[string]any{"tool": call.Tool, "arguments": arguments, "conversation_id": event.conversationID.String(),
		"root_message_id": event.root}
	if route == "browser" {
		body["run_id"] = event.run
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	inner, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"/api/v1/workspaces/"+call.WorkspaceID.String()+"/agent-tools/"+route, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	inner.RemoteAddr = "127.0.0.1:0"
	inner.Header.Set("Authorization", "Bearer "+issued.Token)
	inner.Header.Set("Content-Type", "application/json")
	inner.Header.Set("Accept", "application/json")
	recorder := &cappedRecorder{header: http.Header{}, max: powerAnswerMax}
	s.api().ServeHTTP(recorder, inner)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	answer := map[string]any{}
	if recorder.over || json.Unmarshal(recorder.body.Bytes(), &answer) != nil {
		answer = map[string]any{"status": "failed", "detail": "The answer was too large or could not be read."}
	}
	if recorder.status >= 400 {
		detail, _ := answer["detail"].(string)
		answer = map[string]any{"status": "refused", "detail": nonEmpty(detail, "Orbit refused this call.")}
	}
	result.Answer = answer
	if answer["status"] == "approval_required" {
		asked, err := s.askDriver(ctx, call, event, answer)
		if err != nil {
			return nil, err
		}
		result.Asked = asked
		after = "waiting"
	}
	return result, nil
}

// powerPurpose is what the question asks for (the sidecar's words for the same tools).
func powerPurpose(tool string) string {
	switch {
	case tool == "mail_send":
		return "to send this email"
	case tool == "mail_attach":
		return "to change the files of this draft in Mail"
	case tool == "mail_draft":
		return "to save this draft in Mail"
	case strings.HasPrefix(tool, "browser_"):
		return "to use your Orbit browser"
	case tool == "create_routine_trigger":
		return "to make this routine's event trigger"
	case tool == "update_routine_trigger":
		return "to change this routine trigger"
	case tool == "update_routine":
		return "to change this routine"
	}
	return "to schedule this"
}

// ApprovalQuestion is the sidecar's approvalQuestion (apps/agent/src/integrations.ts): the driver's mention, the
// action in a code block (cut at limit characters; an email is never cut, limit 0), the reply instructions that an
// answer replaces (answeredBody), and what Always allow offers.
func ApprovalQuestion(driverID, action, what string, alwaysAllow, risky string, limit int) string {
	shown := action
	if limit > 0 && len([]rune(action)) > limit {
		shown = string([]rune(action)[:limit]) + "…"
	}
	body := "<@" + driverID + "> I need your approval " + what + ":\n```\n" + strings.ReplaceAll(shown, "```", "'''") +
		"\n```\nReply **yes** in this thread within 30 minutes to allow it once. Any other answer does not allow it."
	if risky != "" {
		body += "\nThis is a risky action (" + strings.ToLower(risky[:1]) + risky[1:] + ")."
	}
	if alwaysAllow != "" {
		label := "**Always allow**"
		if risky != "" {
			label = "**Always allow (risky)**"
		}
		body += "\nTo stop asking for “" + alwaysAllow + "”, use " + label +
			" on this question (you can remove it in Settings → Agents → Safety)."
	}
	return body
}

// ApprovalNonce is the question's nonce: the apps show Allow · Always allow · Deny by it.
func ApprovalNonce(approvalID string, alwaysAllow bool) string {
	nonce := "approve:" + approvalID
	if alwaysAllow {
		nonce += ":always"
	}
	if len(nonce) > 64 {
		nonce = nonce[:64]
	}
	return nonce
}

// askDriver posts the question for the approval as the agent in the event's thread, once per approval. false: it
// was posted already (the same call again before the answer).
func (s *Service) askDriver(ctx context.Context, call external.PowerRequest, event *powerEvent, answer map[string]any) (bool, error) {
	approvalID, _ := answer["approval_id"].(string)
	action, _ := answer["action"].(string)
	alwaysAllow, _ := answer["always_allow"].(string)
	risky, _ := answer["risky"].(string)
	if approvalID == "" {
		return false, errors.New("approval without an id")
	}
	nonce := ApprovalNonce(approvalID, alwaysAllow != "")
	var posted int64
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM chat_messages WHERE conversation_id = $1 "+
		"AND nonce = $2 AND author_id = $3", event.conversationID, nonce, call.AgentUserID).Scan(&posted); err != nil {
		return false, err
	}
	if posted > 0 {
		return false, nil
	}
	limit := 3_000
	if call.Tool == "mail_send" {
		limit = 0
	}
	body := ApprovalQuestion(event.driver.String(), action, powerPurpose(call.Tool), alwaysAllow, risky, limit)
	var root *id.ID
	if event.root != nil {
		parsed, err := id.Parse(*event.root)
		if err != nil {
			return false, err
		}
		root = &parsed
	}
	if s.chat == nil {
		return false, errors.New("no chat store")
	}
	_, err := s.chat.Store().SendAsAgent(context.WithoutCancel(ctx), call.WorkspaceID, call.AgentUserID,
		chat.SendInput{ConversationID: event.conversationID, ThreadRootID: root, Body: body, Nonce: nonce}, nil)
	return err == nil, err
}

// listPowerRoutines is list_routines: the agent's routines that the driver made (they run as the driver).
func (s *Service) listPowerRoutines(ctx context.Context, call external.PowerRequest, event *powerEvent) (map[string]any, error) {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT r.id, r.name, r.prompt, r.schedule, r.time_zone, r.status, "+
		"r.conversation_id, r.next_run_at, r.last_run_at, r.last_run_status, (SELECT COUNT(*) FROM agent_routine_triggers t "+
		"WHERE t.routine_id = r.id) FROM agent_routines r WHERE r.workspace_id = $1 AND r.agent_user_id = $2 "+
		"AND r.creator_id = $3 ORDER BY r.created_at, r.id LIMIT 100", call.WorkspaceID, call.AgentUserID, event.driver)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		var (
			routineID, name, prompt, schedule, zone, status string
			conversation, lastStatus                        sql.NullString
			next, last                                      sql.NullInt64
			triggers                                        int64
		)
		if err := rows.Scan(&routineID, &name, &prompt, &schedule, &zone, &status, &conversation, &next, &last,
			&lastStatus, &triggers); err != nil {
			return nil, err
		}
		list = append(list, map[string]any{"routine_id": routineID, "name": name, "prompt": prompt,
			"schedule": schedule, "time_zone": zone, "status": status, "conversation_id": nullString(conversation),
			"next_run_at": nullInt(next), "last_run_at": nullInt(last), "last_run_status": nullString(lastStatus),
			"triggers": triggers})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{"status": "ok", "label": "routines:list", "result": map[string]any{"routines": list}}, nil
}

// HasScope: the card's scopes (space separated) have scope.
func HasScope(scopes, scope string) bool { return slices.Contains(strings.Fields(scopes), scope) }

// EditAgentMessage edits an agent's own message (a routine run's header), without a notification.
func (s *Service) EditAgentMessage(ctx context.Context, workspaceID, agentID, messageID id.ID, body string) error {
	if s.chat == nil {
		return errors.New("no chat store")
	}
	return s.chat.EditAgentMessage(ctx, workspaceID, agentID, messageID, body, nil, false)
}
