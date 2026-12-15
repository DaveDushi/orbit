package scheduled_test

// Approval modes and "Always allow" (agent/approval_policy.go) through the agent's scheduling tools, on both
// databases: routines and send later are the actions inside Orbit that ask; deleting a routine is a risky one.

import (
	"context"
	"strings"
	"testing"
	"time"

	"net/http/httptest"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/scheduled"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const approvalSecret = "0123456789abcdef0123456789abcdef-test"

type approvalFixture struct {
	t          *testing.T
	database   *db.Database
	server     *httptest.Server
	ws         string
	owner      id.ID
	ownerToken string
	runner     *scheduled.Runner
	// appKey seals the routine triggers' secrets (triggers_test.go).
	appKey [32]byte
	// agentToken is the owner's agent session, driving the run in thread (their DM with the agent, no root).
	agentToken, thread string
}

func newApprovalFixture(t *testing.T, database *db.Database) *approvalFixture {
	ctx := context.Background()
	router := httpx.NewRouter()
	auth := session.NewAuthenticator(database, session.SecureCookies())
	chatStore := chat.NewStore(database)
	chat.Register(router, auth, chatStore, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
	service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1",
		Secret: approvalSecret}, Auth: auth, Chat: chatStore})
	agent.Register(router, service)
	f := &approvalFixture{t: t, database: database}
	f.appKey[0] = 7
	store := scheduled.NewStore(database, chatStore).WithHooks(&f.appKey, "https://hooks.test")
	f.runner = scheduled.NewRunner(store, service)
	scheduled.Register(router, auth, store, f.runner, service)
	server := httptest.NewServer(agent.ScopeLayer(database)(router))
	t.Cleanup(server.Close)
	f.server = server
	f.owner = testdb.User(t, database, "owner@example.com")
	workspace := testdb.Workspace(t, database, f.owner, "Acme")
	f.ws = "/api/v1/workspaces/" + workspace.String()
	f.ownerToken = testdb.Session(t, database, f.owner)
	if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_credentials (user_id, sealed, account_id, "+
		"created_at, updated_at) VALUES ($1, $2, NULL, $3, $3)", f.owner, []byte{1, 2, 3}, timestamp.Now()); err != nil {
		t.Fatal(err)
	}
	status, body := call(t, server, "GET", "/api/internal/agent/inputs?wait=0", approvalSecret, nil)
	if status != 200 {
		t.Fatalf("inputs: %d %v", status, body)
	}
	bot := body["bot_user_id"].(string)
	status, body = call(t, server, "POST", f.ws+"/chat/dms", f.ownerToken, map[string]any{"user_ids": []string{bot}})
	if status != 200 && status != 201 {
		t.Fatalf("dm: %d %v", status, body)
	}
	f.thread = body["result"].(map[string]any)["id"].(string)
	if status, _ := call(t, server, "PUT", "/api/internal/agent/threads/"+f.thread, approvalSecret, map[string]any{
		"workspace_id": workspace, "conversation_id": f.thread, "root_message_id": nil, "status": "running",
		"driver_user_id": f.owner, "waiting_for_user_id": nil}); status != 204 {
		t.Fatalf("thread: %d", status)
	}
	status, body = call(t, server, "POST", "/api/internal/agent/sessions", approvalSecret,
		map[string]any{"user_id": f.owner, "workspace_id": workspace, "thread_key": f.thread})
	if status != 200 {
		t.Fatalf("session: %d %v", status, body)
	}
	f.agentToken = body["token"].(string)
	return f
}

// tool is the agent's call of a scheduling tool in the run's thread.
func (f *approvalFixture) tool(name string, arguments map[string]any) map[string]any {
	f.t.Helper()
	status, body := call(f.t, f.server, "POST", f.ws+"/agent-tools/scheduled", f.agentToken, map[string]any{
		"tool": name, "arguments": arguments, "conversation_id": f.thread, "root_message_id": nil})
	if status != 200 {
		f.t.Fatalf("%s: %d %v", name, status, body)
	}
	return body
}

func (f *approvalFixture) count(query string, args ...any) int64 {
	f.t.Helper()
	var count int64
	if err := f.database.Pool().QueryRowContext(context.Background(), query, args...).Scan(&count); err != nil {
		f.t.Fatal(err)
	}
	return count
}

func (f *approvalFixture) audited(action string) string {
	f.t.Helper()
	var metadata string
	if err := f.database.Pool().QueryRowContext(context.Background(), "SELECT metadata_json FROM audit_events "+
		"WHERE action = $1", action).Scan(&metadata); err != nil {
		f.t.Fatal(err)
	}
	return metadata
}

func later() string { return time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339) }

func TestTheRiskyOnlyModeRunsSafeWritesButNeverRiskyOnes(t *testing.T) {
	testdb.EachBackendNamed(t, "go_approval_mode_", func(t *testing.T, database *db.Database) {
		f := newApprovalFixture(t, database)
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent/approvals", f.ownerToken,
			map[string]any{"mode": "never"}); status != 422 {
			t.Fatalf("there is no never-ask mode: %d", status)
		}
		status, saved := call(t, f.server, "PUT", f.ws+"/agent/approvals", f.ownerToken,
			map[string]any{"mode": "risky_only"})
		if status != 200 || saved["mode"] != "risky_only" {
			t.Fatalf("mode: %d %v", status, saved)
		}
		if n := f.count("SELECT COUNT(*) FROM audit_events WHERE action = 'agent_approval.mode_changed'"); n != 1 {
			t.Fatalf("mode audits: %d", n)
		}

		// A routine inside Orbit is not risky: it is made at once, and audited as allowed by the mode.
		made := f.tool("schedule_routine", map[string]any{"name": "Standup", "prompt": "Summarize the day",
			"schedule": "0 9 * * 1-5", "conversation_id": f.thread})
		if made["status"] != "ok" {
			t.Fatalf("made: %v", made)
		}
		if metadata := f.audited("agent_approval.auto_allowed"); !strings.Contains(metadata, "mode:risky_only") ||
			!strings.Contains(metadata, "schedule_routine") {
			t.Fatalf("audit: %s", metadata)
		}

		// Deleting it is risky: it asks in this mode too, and offers its own (risky) rule.
		routine := made["result"].(map[string]any)["id"].(string)
		asked := f.tool("update_routine", map[string]any{"routine_id": routine, "delete": true})
		if asked["status"] != "approval_required" || asked["always_allow"] != "Delete routines" ||
			!strings.HasPrefix(asked["risky"].(string), "Deleting") {
			t.Fatalf("delete: %v", asked)
		}
		if n := f.count("SELECT COUNT(*) FROM audit_events WHERE action = 'agent_approval.auto_allowed'"); n != 1 {
			t.Fatalf("auto audits: %d", n)
		}
		status, body := call(t, f.server, "POST", f.ws+"/agent/approvals/rules", f.ownerToken,
			map[string]any{"approval_id": asked["approval_id"]})
		if status != 200 || !strings.HasPrefix(body["rules"].([]any)[0].(map[string]any)["risky"].(string), "Deleting") {
			t.Fatalf("Always allow (risky): %d %v", status, body)
		}
		// With that rule the delete runs without a question.
		if deleted := f.tool("update_routine", map[string]any{"routine_id": routine, "delete": true}); deleted["status"] != "ok" {
			t.Fatalf("always allowed delete: %v", deleted)
		}
	})
}

func TestAlwaysAllowMakesARuleForItsDriverOnly(t *testing.T) {
	testdb.EachBackendNamed(t, "go_approval_rule_", func(t *testing.T, database *db.Database) {
		f := newApprovalFixture(t, database)
		workspace := id.MustParse(strings.TrimPrefix(f.ws, "/api/v1/workspaces/"))
		bea := testdb.User(t, database, "bea@example.com")
		testdb.Member(t, database, workspace, bea, "member")
		beaToken := testdb.Session(t, database, bea)
		send := func(body string) map[string]any {
			return map[string]any{"conversation_id": f.thread, "body": body, "send_at": later()}
		}

		asked := f.tool("send_later", send("Standup moved to 10"))
		if asked["status"] != "approval_required" || asked["always_allow"] != "Send messages later" {
			t.Fatalf("asked: %v", asked)
		}
		approval := map[string]any{"approval_id": asked["approval_id"]}
		// Only the driver of the question makes its rule.
		if status, _ := call(t, f.server, "POST", f.ws+"/agent/approvals/rules", beaToken, approval); status != 404 {
			t.Fatalf("someone else's rule: %d", status)
		}
		status, made := call(t, f.server, "POST", f.ws+"/agent/approvals/rules", f.ownerToken, approval)
		if status != 200 || len(made["rules"].([]any)) != 1 {
			t.Fatalf("rule: %d %v", status, made)
		}
		rule := made["rules"].([]any)[0].(map[string]any)["id"].(string)
		// Twice is still one rule.
		call(t, f.server, "POST", f.ws+"/agent/approvals/rules", f.ownerToken, approval)
		if n := f.count("SELECT COUNT(*) FROM audit_events WHERE action = 'agent_approval.rule_created'"); n != 1 {
			t.Fatalf("rule audits: %d", n)
		}

		// Another message later runs without a question, and is audited with the rule.
		if sent := f.tool("send_later", send("Standup is cancelled")); sent["status"] != "ok" {
			t.Fatalf("sent: %v", sent)
		}
		if metadata := f.audited("agent_approval.auto_allowed"); !strings.Contains(metadata, "rule:"+rule) {
			t.Fatalf("audit: %s", metadata)
		}

		// Members see only their own rules; owners and admins see everyone's and may remove them.
		status, seen := call(t, f.server, "GET", f.ws+"/agent/approvals", beaToken, nil)
		if status != 200 || len(seen["rules"].([]any)) != 0 || seen["others"] != nil || seen["mode"] != "ask_all" {
			t.Fatalf("bea's view: %d %v", status, seen)
		}
		if status, _ := call(t, f.server, "DELETE", f.ws+"/agent/approvals/rules/"+rule, beaToken, nil); status != 404 {
			t.Fatalf("bea removes the owner's rule: %d", status)
		}
		status, removed := call(t, f.server, "DELETE", f.ws+"/agent/approvals/rules/"+rule, f.ownerToken, nil)
		if status != 200 || len(removed["rules"].([]any)) != 0 {
			t.Fatalf("remove: %d %v", status, removed)
		}
		if n := f.count("SELECT COUNT(*) FROM audit_events WHERE action = 'agent_approval.rule_removed'"); n != 1 {
			t.Fatalf("remove audits: %d", n)
		}
		if again := f.tool("send_later", send("Standup at 11")); again["status"] != "approval_required" {
			t.Fatalf("again: %v", again)
		}
	})
}

func TestAnAgentSessionCannotApproveItsOwnWrites(t *testing.T) {
	testdb.EachBackendNamed(t, "go_approval_self_", func(t *testing.T, database *db.Database) {
		f := newApprovalFixture(t, database)
		// It cannot change how often it is asked.
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"GET", f.ws + "/agent/approvals", nil},
			{"PUT", f.ws + "/agent/approvals", map[string]any{"mode": "risky_only"}},
			{"POST", f.ws + "/agent/approvals/rules", map[string]any{"approval_id": "x"}},
		} {
			if status, body := call(t, f.server, c.method, c.path, f.agentToken, c.body); status != 403 {
				t.Fatalf("%s %s: %d %v", c.method, c.path, status, body)
			}
		}
		if n := f.count("SELECT COUNT(*) FROM agent_approval_modes"); n != 0 {
			t.Fatalf("modes: %d", n)
		}
		// Nor write a "yes" as its driver.
		arguments := map[string]any{"conversation_id": f.thread, "body": "Hi all", "send_at": later()}
		if asked := f.tool("send_later", arguments); asked["status"] != "approval_required" {
			t.Fatalf("asked: %v", asked)
		}
		status, body := call(t, f.server, "POST", f.ws+"/chat/conversations/"+f.thread+"/messages", f.agentToken,
			map[string]any{"body": "yes", "nonce": "forged-yes"})
		if status != 403 {
			t.Fatalf("an agent session posts yes: %d %v", status, body)
		}
		if after := f.tool("send_later", arguments); after["status"] != "approval_required" {
			t.Fatalf("after: %v", after)
		}
	})
}
