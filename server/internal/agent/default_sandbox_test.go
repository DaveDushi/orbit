package agent_test

// The default agent's Code sandbox switch: off, Orbit refuses its sandbox calls; on, it issues them as a default agent
// session; switched off, the running calls end and the broker gets a stop. It never makes internet access rules.

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestTheDefaultAgentsCodeSandboxSwitch(t *testing.T) {
	testdb.EachBackendNamed(t, "go_default_sandbox_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		keys, err := agent.NewSandboxKeys([]byte(strings.Repeat("k", 40)))
		if err != nil {
			t.Fatal(err)
		}
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test", SandboxKeys: keys})
		agent.Register(router, service)
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}

		owner := testdb.User(t, database, "owner@example.com")
		member := testdb.User(t, database, "member@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		testdb.Member(t, database, workspace, member, "member")
		ownerToken := testdb.Session(t, database, owner)
		memberToken := testdb.Session(t, database, member)
		ws := "/api/v1/workspaces/" + workspace.String()
		status, body := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		if status != 200 {
			t.Fatalf("inputs: %d %v", status, body)
		}
		bot := id.MustParse(body["bot_user_id"].(string))

		// The owner's DM with the default agent, running now, driven by the owner (no agent user: the default agent).
		status, body = c.call("POST", ws+"/chat/dms", ownerToken, map[string]any{"user_ids": []string{bot.String()}})
		if status != 200 && status != 201 {
			t.Fatalf("dm: %d %v", status, body)
		}
		dm := body["result"].(map[string]any)["id"].(string)
		if status, _ := c.call("PUT", "/api/internal/agent/threads/"+dm, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": dm, "root_message_id": nil, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil}); status != 204 {
			t.Fatalf("thread: %d", status)
		}
		issue := func() (int, map[string]any) {
			return c.call("POST", "/api/internal/agent/sandbox/calls", secret, map[string]any{"workspace_id": workspace,
				"user_id": owner, "agent_user_id": bot, "thread_key": dm, "timeout_seconds": 30})
		}

		// Off by default: refused, nothing issued.
		if status, body := c.call("GET", ws+"/agents", ownerToken, nil); status != 200 ||
			body["default_agent"].(map[string]any)["sandbox"] != false {
			t.Fatalf("list: %d %v", status, body)
		}
		if status, body := issue(); status != 403 || body["code"] != "sandbox_off" {
			t.Fatalf("off: %d %v", status, body)
		}
		// Only owners and admins switch it.
		if status, body := c.call("PATCH", ws+"/agents/default", memberToken, map[string]any{"sandbox": true}); status != 403 {
			t.Fatalf("member: %d %v", status, body)
		}

		// On: a ticket, with a default agent session as the call token.
		if status, body := c.call("PATCH", ws+"/agents/default", ownerToken, map[string]any{"sandbox": true}); status != 200 ||
			body["sandbox"] != true {
			t.Fatalf("on: %d %v", status, body)
		}
		status, body = issue()
		if status != 200 || body["call_id"] == nil || body["ticket"] == nil {
			t.Fatalf("issue: %d %v", status, body)
		}
		callID := body["call_id"].(string)
		var callAgent string
		var sessionAgent sql.NullString
		if err := database.Pool().QueryRowContext(ctx, "SELECT c.agent_user_id, s.agent_user_id FROM agent_sandbox_calls c "+
			"JOIN agent_sessions s ON s.sandbox_call_id = c.id WHERE c.id = $1", callID).Scan(&callAgent,
			&sessionAgent); err != nil {
			t.Fatal(err)
		}
		if callAgent != bot.String() || sessionAgent.Valid {
			t.Fatalf("call agent %s, session agent %v", callAgent, sessionAgent)
		}
		// Another person is not this thread's driver.
		if status, body := c.call("POST", "/api/internal/agent/sandbox/calls", secret, map[string]any{
			"workspace_id": workspace, "user_id": member, "agent_user_id": bot, "thread_key": dm}); status != 403 ||
			body["code"] != "sandbox_refused" {
			t.Fatalf("not the driver: %d %v", status, body)
		}

		// The default agent's pending input says that its sandbox is on.
		status, body = c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
			map[string]any{"body": "Run ls", "nonce": "n1"})
		if status != 200 && status != 201 {
			t.Fatalf("send: %d %v", status, body)
		}
		messageID := id.MustParse(body["result"].(map[string]any)["id"].(string))
		dmID := id.MustParse(dm)
		tx, err := database.ImmediateTransaction(ctx)
		if err != nil {
			t.Fatal(err)
		}
		record := chat.MessageRecord{ID: messageID, ConversationID: dmID, AuthorID: owner, Body: "Run ls",
			CreatedAt: timestamp.Now()}
		if err := agent.RecordInput(ctx, tx, chat.AgentInput{WorkspaceID: workspace, ConversationID: dmID, IsDm: true,
			Message: &record, TypedByPerson: true}); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		_, body = c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		inputs := body["inputs"].([]any)
		if len(inputs) != 1 || inputs[0].(map[string]any)["default_agent"].(map[string]any)["sandbox"] != true {
			t.Fatalf("input: %v", inputs)
		}

		// A host card of the default agent: allow once only, no rule (the bot serves every workspace).
		requestID := id.New()
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_egress_requests (id, workspace_id, agent_user_id, "+
			"driver_user_id, thread_key, call_id, host, port, status, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6, "+
			"'api.example.org', 443, 'pending', $7, $8)", requestID, workspace, bot, owner, dm, callID, timestamp.Now(),
			timestamp.Now()+600_000); err != nil {
			t.Fatal(err)
		}
		answer := ws + "/agents/egress-requests/" + requestID.String()
		if status, body := c.call("POST", answer, ownerToken, map[string]any{"answer": "allow_always"}); status != 409 ||
			body["code"] != "egress_default_no_rule" {
			t.Fatalf("always: %d %v", status, body)
		}
		if status, body := c.call("POST", answer, ownerToken, map[string]any{"answer": "allow_once"}); status != 200 {
			t.Fatalf("once: %d %v", status, body)
		}

		// Off again: the running call ends now, the broker gets a stop, new calls are refused; the audit has both.
		if status, body := c.call("PATCH", ws+"/agents/default", ownerToken, map[string]any{"sandbox": false}); status != 200 ||
			body["sandbox"] != false {
			t.Fatalf("off: %d %v", status, body)
		}
		var callStatus string
		var interrupted sql.NullString
		if err := database.Pool().QueryRowContext(ctx, "SELECT status, interrupted FROM agent_sandbox_calls WHERE id = $1",
			callID).Scan(&callStatus, &interrupted); err != nil {
			t.Fatal(err)
		}
		if callStatus != "done" || !strings.Contains(interrupted.String, "turned off") {
			t.Fatalf("call: %s %v", callStatus, interrupted)
		}
		var stops int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_sandbox_stops WHERE agent_user_id = $1",
			bot).Scan(&stops); err != nil || stops != 1 {
			t.Fatalf("stops: %d %v", stops, err)
		}
		if status, body := issue(); status != 403 || body["code"] != "sandbox_off" {
			t.Fatalf("off again: %d %v", status, body)
		}
		var audits int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_events WHERE action = "+
			"'agent_default.update' AND workspace_id = $1 AND metadata_json LIKE '%\"sandbox\":%'", workspace).Scan(&audits); err != nil ||
			audits != 2 {
			t.Fatalf("audits: %d %v", audits, err)
		}
	})
}
