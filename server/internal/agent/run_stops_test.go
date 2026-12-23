package agent_test

// Stop of an agent run: who may stop it (the driver, owners and admins; never another member, another workspace or
// an agent session), what Orbit does at once (thread idle, approvals expired, sessions ended), the stop the sidecar
// reads until it confirms it (also after a restart of the sidecar), a typed "stop", and the admins' stop of all runs.

import (
	"context"
	"net/http/httptest"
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

func TestIsStopRun(t *testing.T) {
	for body, want := range map[string]bool{
		"stop": true, "Stop": true, " STOP. ": true, "stop!": true, "<@0199c3a0-0000-7000-8000-0000000000b0> stop": true,
		"stop following": false, "please stop": false, "stopped": false, "": false, "<@x": false, "cancel": false,
	} {
		if got := agent.IsStopRun(body); got != want {
			t.Errorf("IsStopRun(%q) = %v", body, got)
		}
	}
}

func TestStopAgentRun(t *testing.T) {
	testdb.EachBackendNamed(t, "go_run_stops_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test"})
		agent.Register(router, service)
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}

		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		ann := testdb.User(t, database, "ann@example.com")
		bob := testdb.User(t, database, "bob@example.com")
		testdb.Member(t, database, workspace, ann, "member")
		testdb.Member(t, database, workspace, bob, "member")
		eve := testdb.User(t, database, "eve@example.com")
		other := testdb.Workspace(t, database, eve, "Other")
		ownerToken, annToken := testdb.Session(t, database, owner), testdb.Session(t, database, ann)
		bobToken, eveToken := testdb.Session(t, database, bob), testdb.Session(t, database, eve)
		ws := "/api/v1/workspaces/" + workspace.String()
		stop := ws + "/agent/runs/stop"

		status, body := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		if status != 200 || len(body["run_stops"].([]any)) != 0 {
			t.Fatalf("first poll: %d %v", status, body)
		}
		bot := id.MustParse(body["bot_user_id"].(string))

		// Ann's DM with the agent, and a message in it: a run Ann drives, with its "Working" message.
		status, body = c.call("POST", ws+"/chat/dms", annToken, map[string]any{"user_ids": []string{bot.String()}})
		if status != 200 && status != 201 {
			t.Fatalf("dm: %d %v", status, body)
		}
		dm := body["result"].(map[string]any)["id"].(string)
		dmID := id.MustParse(dm)
		record := func(author id.ID, text string) id.ID {
			t.Helper()
			status, body := c.call("POST", ws+"/chat/conversations/"+dm+"/messages", annToken,
				map[string]any{"body": text, "nonce": id.New().String()})
			if status != 200 && status != 201 {
				t.Fatalf("send: %d %v", status, body)
			}
			messageID := id.MustParse(body["result"].(map[string]any)["id"].(string))
			tx, err := database.ImmediateTransaction(ctx)
			if err != nil {
				t.Fatal(err)
			}
			message := chat.MessageRecord{ID: messageID, ConversationID: dmID, AuthorID: author, Body: text,
				CreatedAt: timestamp.Now()}
			if err := agent.RecordInput(ctx, tx, chat.AgentInput{WorkspaceID: workspace, ConversationID: dmID,
				IsDm: true, Message: &message, TypedByPerson: true}); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			return messageID
		}
		running := func() {
			t.Helper()
			if status, _ := c.call("PUT", "/api/internal/agent/threads/"+dm, secret, map[string]any{
				"workspace_id": workspace, "conversation_id": dm, "root_message_id": nil, "status": "running",
				"driver_user_id": ann, "waiting_for_user_id": nil}); status != 204 {
				t.Fatalf("thread: %d", status)
			}
		}
		threadStatus := func() string {
			t.Helper()
			var status string
			if err := database.Pool().QueryRowContext(ctx, "SELECT status FROM agent_threads WHERE thread_key = $1",
				dm).Scan(&status); err != nil {
				t.Fatal(err)
			}
			return status
		}
		input := record(ann, "Write a long report")
		running()
		status, body = c.call("POST", "/api/internal/agent/messages", secret, map[string]any{"workspace_id": workspace,
			"conversation_id": dm, "root_message_id": nil, "body": "⏳ Working on it…", "nonce": "agent:" + input.String(),
			"silent": true})
		if status != 200 {
			t.Fatalf("working message: %d %v", status, body)
		}
		working := body["id"].(string)
		status, body = c.call("POST", "/api/internal/agent/sessions", secret,
			map[string]any{"user_id": ann, "workspace_id": workspace, "thread_key": dm})
		if status != 200 {
			t.Fatalf("session: %d %v", status, body)
		}
		agentToken := body["token"].(string)
		approval := id.New()
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_drive_approvals (id, workspace_id, user_id, "+
			"conversation_id, root_message_id, tool, arguments_hash, created_at, expires_at) VALUES ($1, $2, $3, $4, "+
			"NULL, 'drive_trash', 'h', $5, $6)", approval, workspace, ann, dm, timestamp.Now(),
			int64(timestamp.Now())+agent.ApprovalLifetimeMs); err != nil {
			t.Fatal(err)
		}

		// Nobody else may stop it: another member (403), an outsider (404), another workspace's owner through their
		// own workspace (nothing is found there), an agent session (scope), a body that names nothing or two things.
		if status, body = c.call("POST", stop, bobToken, map[string]any{"message_id": working}); status != 403 ||
			body["code"] != "agent_stop_forbidden" {
			t.Fatalf("another member: %d %v", status, body)
		}
		if status, body = c.call("POST", stop, eveToken, map[string]any{"message_id": working}); status != 404 {
			t.Fatalf("an outsider: %d %v", status, body)
		}
		if status, body = c.call("POST", "/api/v1/workspaces/"+other.String()+"/agent/runs/stop", eveToken,
			map[string]any{"message_id": working}); status != 200 || body["stopped"] != float64(0) {
			t.Fatalf("another workspace: %d %v", status, body)
		}
		if status, body = c.call("POST", stop, agentToken, map[string]any{"message_id": working}); status != 403 ||
			body["code"] != "agent_scope" {
			t.Fatalf("an agent session: %d %v", status, body)
		}
		for _, bad := range []map[string]any{{}, {"message_id": working, "conversation_id": dm},
			{"root_message_id": working}} {
			if status, body = c.call("POST", stop, annToken, bad); status != 422 && status != 400 {
				t.Fatalf("bad body %v: %d %v", bad, status, body)
			}
		}
		// Bob's Esc in the conversation skips the run he may not stop.
		if status, body = c.call("POST", stop, bobToken, map[string]any{"conversation_id": dm}); status != 200 ||
			body["stopped"] != float64(0) {
			t.Fatalf("Bob's Esc: %d %v", status, body)
		}
		if threadStatus() != "running" {
			t.Fatal("the run stopped without its driver")
		}

		// Ann stops it: the thread is idle at once, her open approval expired, her agent session ended.
		if status, body = c.call("POST", stop, annToken, map[string]any{"message_id": working}); status != 200 ||
			body["stopped"] != float64(1) {
			t.Fatalf("Ann's stop: %d %v", status, body)
		}
		if threadStatus() != "idle" {
			t.Fatal("the thread still runs")
		}
		var expires int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT expires_at FROM agent_drive_approvals WHERE id = $1",
			approval).Scan(&expires); err != nil || expires > int64(timestamp.Now()) {
			t.Fatalf("the approval is still open: %d %v", expires, err)
		}
		if status, _ = c.call("GET", ws+"/chat/conversations", agentToken, nil); status != 401 {
			t.Fatalf("the stopped run's session still works: %d", status)
		}
		if status, body = c.call("POST", "/api/internal/agent/sessions", secret,
			map[string]any{"user_id": ann, "workspace_id": workspace, "thread_key": dm}); status != 403 {
			t.Fatalf("a new session for the stopped thread: %d %v", status, body)
		}
		// Stopping again finds nothing to stop.
		if status, body = c.call("POST", stop, annToken, map[string]any{"message_id": working}); status != 200 ||
			body["stopped"] != float64(0) {
			t.Fatalf("a second stop: %d %v", status, body)
		}

		// The sidecar reads the stop in every poll (also after its restart) until it confirms it.
		poll := func() []any {
			t.Helper()
			status, body := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
			if status != 200 {
				t.Fatalf("poll: %d %v", status, body)
			}
			return body["run_stops"].([]any)
		}
		for range 2 {
			stops := poll()
			if len(stops) != 1 {
				t.Fatalf("stops: %v", stops)
			}
			got := stops[0].(map[string]any)
			if got["thread_key"] != dm || got["input_id"] != input.String() || got["by_name"] == "" {
				t.Fatalf("stop: %v", got)
			}
		}
		stopID := poll()[0].(map[string]any)["id"].(string)
		if status, _ = c.call("POST", "/api/internal/agent/run-stops/"+stopID+"/done", "wrong", nil); status != 401 {
			t.Fatalf("done without the secret: %d", status)
		}
		if status, _ = c.call("POST", "/api/internal/agent/run-stops/"+stopID+"/done", secret, nil); status != 204 {
			t.Fatalf("done: %d", status)
		}
		if stops := poll(); len(stops) != 0 {
			t.Fatalf("a done stop is sent again: %v", stops)
		}

		// An owner may stop Ann's run (Esc in the conversation); a waiting run stops too.
		running()
		if _, err := database.Pool().ExecContext(ctx, "UPDATE agent_threads SET status = 'waiting', "+
			"waiting_for_user_id = $1 WHERE thread_key = $2", ann, dm); err != nil {
			t.Fatal(err)
		}
		if status, body = c.call("POST", stop, ownerToken, map[string]any{"conversation_id": dm}); status != 200 ||
			body["stopped"] != float64(1) {
			t.Fatalf("the owner's Esc: %d %v", status, body)
		}
		if threadStatus() != "idle" {
			t.Fatal("the waiting thread still waits")
		}
		if stops := poll(); len(stops) != 1 || stops[0].(map[string]any)["input_id"] != nil {
			t.Fatalf("Esc's stop: %v", stops)
		}

		// Typed "stop" from the driver stops the run and is no input; other words are.
		running()
		inputs := func() int {
			t.Helper()
			var count int
			if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_inputs WHERE thread_key = $1",
				dm).Scan(&count); err != nil {
				t.Fatal(err)
			}
			return count
		}
		before := inputs()
		record(ann, "Stop.")
		if threadStatus() != "idle" || inputs() != before || len(poll()) != 2 {
			t.Fatalf("typed stop: %s, %d inputs, %v", threadStatus(), inputs(), poll())
		}
		record(ann, "stop the report at page two")
		if inputs() != before+1 {
			t.Fatal("a message that only starts with stop was not queued")
		}
		// "stop" in an idle thread is an ordinary message.
		record(ann, "stop")
		if inputs() != before+2 {
			t.Fatal("stop without a run was not queued")
		}

		// The emergency stop: owners and admins only; every run of the agent here stops, queued messages are
		// dropped, and the audit log has it.
		running()
		if status, body = c.call("POST", ws+"/agents/default/stop-runs", annToken, nil); status != 403 {
			t.Fatalf("a member's stop of all runs: %d %v", status, body)
		}
		if status, body = c.call("POST", ws+"/agents/"+id.New().String()+"/stop-runs", ownerToken, nil); status != 404 {
			t.Fatalf("an unknown agent: %d %v", status, body)
		}
		if status, body = c.call("POST", ws+"/agents/default/stop-runs", ownerToken, nil); status != 200 ||
			body["stopped"] != float64(1) {
			t.Fatalf("stop all runs: %d %v", status, body)
		}
		var unacked, audited int
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_inputs WHERE workspace_id = $1 "+
			"AND acked_at IS NULL", workspace).Scan(&unacked); err != nil || unacked != 0 {
			t.Fatalf("queued inputs left: %d %v", unacked, err)
		}
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_events WHERE workspace_id = $1 "+
			"AND action = 'agent_profile.stop_runs' AND actor_id = $2", workspace, owner).Scan(&audited); err != nil ||
			audited != 1 {
			t.Fatalf("audit: %d %v", audited, err)
		}
		if threadStatus() != "idle" {
			t.Fatal("stop all runs left the run")
		}
	})
}
