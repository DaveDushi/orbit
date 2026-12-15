package agent_test

// orbit_api end to end over HTTP: reads as the driver, writes after the driver's yes (and "Always allow"), risky
// calls that ask every time, denied and unknown operations, the driver's role, the private areas and the agent's tools.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
	"github.com/coollabsio/orbit/server/internal/workspaces"
)

func TestOrbitAPICallsOperationsAsTheDriver(t *testing.T) {
	record, mayUse, unusable, viewer := chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer
	chat.RecordAgentInput, hooks.AgentUnusableSQL, hooks.AgentViewer = agent.RecordInput, agent.UnusableAgentSQL, agent.Viewer
	hooks.AgentMayUse = func(ctx context.Context, q db.Querier, agentID, userID id.ID) (bool, error) {
		return agent.MayUse(ctx, q, agentID, userID)
	}
	t.Cleanup(func() {
		chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer = record, mayUse, unusable, viewer
	})
	testdb.EachBackendNamed(t, "go_agent_api_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		workspaces.Register(router, &workspaces.Routes{Auth: auth, Store: workspaces.NewStore(database, false),
			PublicOrigin: "https://orbit.test", Identity: identity.NewStore(database), Uploads: uploads})
		var inner http.Handler
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test",
			API: func() http.Handler { return inner }})
		agent.Register(router, service)
		inner = agent.ScopeLayer(database)(router)
		server := httptest.NewServer(inner)
		t.Cleanup(server.Close)
		c := client{t, server}
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		text := func(query string, args ...any) string {
			t.Helper()
			var value *string
			if err := database.Pool().QueryRowContext(ctx, query, args...).Scan(&value); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
			if value == nil {
				return ""
			}
			return *value
		}
		must := func(status int, body map[string]any) func(int, string) map[string]any {
			return func(want int, what string) map[string]any {
				t.Helper()
				if status != want {
					t.Fatalf("%s: %d %v", what, status, body)
				}
				return body
			}
		}

		owner := testdb.User(t, database, "david@example.com")
		exec("UPDATE users SET display_name = 'David' WHERE id = $1", owner)
		workspace := testdb.Workspace(t, database, owner, "Acme")
		bob := testdb.User(t, database, "bob@example.com")
		testdb.Member(t, database, workspace, bob, "member")
		ownerToken, bobToken := testdb.Session(t, database, owner), testdb.Session(t, database, bob)
		ws := "/api/v1/workspaces/" + workspace.String()
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		ops := must(c.call("POST", ws+"/chat/conversations", ownerToken, map[string]any{"name": "ops", "kind": "public"}))(
			200, "ops")["result"].(map[string]any)["id"].(string)
		exec("INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, read_count, joined_at) "+
			"VALUES ($1, $2, $3, 'mentions', 0, $4) ON CONFLICT DO NOTHING", ops, bob, workspace, timestamp.Now())
		send := func(token, body string, root *string) string {
			message := map[string]any{"body": body, "nonce": id.New().String()}
			if root != nil {
				message["thread_root_id"] = *root
			}
			return must(c.call("POST", ws+"/chat/conversations/"+ops+"/messages", token, message))(200,
				body)["result"].(map[string]any)["id"].(string)
		}

		// Nora has full app access; Kim does not.
		newAgent := func(name, tools string) id.ID {
			user := testdb.User(t, database, strings.ToLower(name)+"@agents.example.com")
			exec("UPDATE users SET display_name = $1 WHERE id = $2", name, user)
			testdb.Member(t, database, workspace, user, "member")
			exec("INSERT INTO agent_profiles (id, workspace_id, user_id, created_at, updated_at, kind, tools, all_channels) "+
				"VALUES ($1, $2, $3, $4, $4, 'internal', $5, 1)", id.New(), workspace, user, timestamp.Now(), tools)
			return user
		}
		nora := newAgent("Nora", `["orbit_api_search","orbit_api"]`)
		kim := newAgent("Kim", `["list_members"]`)
		sessionOf := func(driver, agentUser id.ID, root string) string {
			key := agent.AgentThreadKey(&agentUser, id.MustParse(root))
			must(c.call("PUT", "/api/internal/agent/threads/"+key.String(), secret, map[string]any{"workspace_id": workspace,
				"conversation_id": ops, "root_message_id": root, "status": "running", "driver_user_id": driver,
				"waiting_for_user_id": nil, "agent_user_id": agentUser}))(204, "thread")
			return must(c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": driver,
				"workspace_id": workspace, "agent_user_id": agentUser, "thread_key": key}))(200, "session")["token"].(string)
		}
		root := send(ownerToken, "set the topic", nil)
		token := sessionOf(owner, nora, root)
		call := func(token, root, operation string, params, body map[string]any) map[string]any {
			t.Helper()
			request := map[string]any{"operation_id": operation, "call_id": id.New().String(),
				"conversation_id": ops, "root_message_id": root}
			if params != nil {
				request["path_params"] = params
			}
			if body != nil {
				request["body"] = body
			}
			return must(c.call("POST", ws+"/agent-tools/api", token, request))(200, operation)
		}
		refused := func(answer map[string]any, why string) {
			t.Helper()
			if answer["status"] != "refused" || !strings.Contains(answer["detail"].(string), why) {
				t.Fatalf("want a refusal with %q: %v", why, answer)
			}
		}
		topic := func() string { return text("SELECT topic FROM chat_conversations WHERE id = $1", ops) }

		// Search: the operation with its schema.
		found := must(c.call("GET", ws+"/agent-tools/api?q=update_chat_channel", token, nil))(200, "search")
		if ops := found["operations"].([]any); len(ops) != 1 || ops[0].(map[string]any)["kind"] != "write" {
			t.Fatalf("search: %v", found)
		}

		// A read runs at once, as David.
		members := call(token, root, "list_members", nil, nil)
		if members["status"] != "ok" || !strings.Contains(agent.Canonical(members["result"]), "bob@example.com") {
			t.Fatalf("list_members: %v", members)
		}

		// A write asks first, with the operation's own "Always allow".
		params := map[string]any{"conversation_id": ops}
		question := call(token, root, "update_chat_channel", params, map[string]any{"topic": "Ship on Friday"})
		if question["status"] != "approval_required" || question["risky"] != nil ||
			question["always_allow"] != "Orbit: Update chat channel (update_chat_channel)" ||
			!strings.HasPrefix(question["action"].(string), "Orbit: Update chat channel (update_chat_channel) in #ops, on your behalf\n") ||
			!strings.Contains(question["action"].(string), "\ntopic: Ship on Friday") {
			t.Fatalf("question: %v", question)
		}
		if topic() != "" {
			t.Fatal("the topic changed before the yes")
		}
		send(ownerToken, "yes", &root)
		if answer := call(token, root, "update_chat_channel", params, map[string]any{"topic": "Ship on Friday"}); answer["status"] != "ok" {
			t.Fatalf("after yes: %v", answer)
		}
		if topic() != "Ship on Friday" {
			t.Fatalf("topic: %q", topic())
		}
		if n := text("SELECT CAST(COUNT(*) AS TEXT) FROM audit_events WHERE action = 'agent_api.called' AND actor_id = $1",
			owner); n != "1" {
			t.Fatalf("audit rows: %s", n)
		}
		if metadata := text("SELECT metadata_json FROM audit_events WHERE action = 'agent_api.called'"); strings.Contains(metadata, "Ship on Friday") ||
			!strings.Contains(metadata, "update_chat_channel") || !strings.Contains(metadata, nora.String()) {
			t.Fatalf("audit metadata: %s", metadata)
		}
		// "Always allow" for that operation: the next change runs without a question.
		exec("INSERT INTO agent_approval_rules (id, workspace_id, user_id, rule_key, label, created_at) "+
			"VALUES ($1, $2, $3, 'orbit:api:update_chat_channel', 'Orbit: Update chat channel', $4)", id.New(), workspace,
			owner, timestamp.Now())
		if answer := call(token, root, "update_chat_channel", params, map[string]any{"topic": "Ship on Monday"}); answer["status"] != "ok" ||
			topic() != "Ship on Monday" {
			t.Fatalf("always allowed: %v", answer)
		}
		// The same operation that makes the channel private is an access change: the harmless call's rule does not
		// allow it, but its question offers its own (risky) rule.
		if answer := call(token, root, "update_chat_channel", params, map[string]any{"kind": "private"}); answer["status"] != "approval_required" ||
			answer["always_allow"] != "Orbit: Update chat channel (update_chat_channel)" || answer["risky"] != agent.RiskAccess {
			t.Fatalf("kind change: %v", answer)
		}

		// A delete is risky: a rule of the harmless kind does not allow it; Always allow (risky) on its question does.
		category := must(c.call("POST", ws+"/chat/categories", ownerToken, map[string]any{"name": "Old"}))(200,
			"category")
		categoryID := category["id"]
		if categoryID == nil {
			categoryID = category["result"].(map[string]any)["id"]
		}
		exec("INSERT INTO agent_approval_rules (id, workspace_id, user_id, rule_key, label, created_at) "+
			"VALUES ($1, $2, $3, 'orbit:api:delete_chat_category', 'x', $4)", id.New(), workspace, owner, timestamp.Now())
		risky := call(token, root, "delete_chat_category", map[string]any{"category_id": categoryID}, nil)
		if risky["status"] != "approval_required" || risky["always_allow"] == nil || risky["risky"] != agent.RiskDeletes {
			t.Fatalf("delete: %v", risky)
		}
		if status, body := c.call("POST", ws+"/agent/approvals/rules", ownerToken,
			map[string]any{"approval_id": risky["approval_id"]}); status != http.StatusOK {
			t.Fatalf("always allow on a risky question: %d %v", status, body)
		} else if rules := body["rules"].([]any); rules[0].(map[string]any)["risky"] != agent.RiskDeletes {
			t.Fatalf("the risky rule is not marked: %v", rules)
		}
		if answer := call(token, root, "delete_chat_category", map[string]any{"category_id": categoryID}, nil); answer["status"] != "ok" {
			t.Fatalf("always allowed delete: %v", answer)
		}
		if n := text("SELECT CAST(COUNT(*) AS TEXT) FROM audit_events WHERE action = 'agent_approval.auto_allowed' " +
			"AND metadata_json LIKE '%delete_chat_category:risky%'"); n != "1" {
			t.Fatalf("auto-allowed audit rows: %s", n)
		}
		// "Never ask" for Nora: every action of Nora for David runs unasked, risky ones too; for Kim it still asks.
		if status, body := c.call("PUT", ws+"/agent/approvals/never-ask", ownerToken, map[string]any{"agent": nora.String(),
			"on": true}); status != http.StatusOK {
			t.Fatalf("never ask: %d %v", status, body)
		}
		other := must(c.call("POST", ws+"/chat/categories", ownerToken, map[string]any{"name": "Older"}))(200, "category")
		otherID := other["id"]
		if otherID == nil {
			otherID = other["result"].(map[string]any)["id"]
		}
		exec("DELETE FROM agent_approval_rules WHERE rule_key LIKE 'orbit:api:delete_chat_category%'")
		if answer := call(token, root, "delete_chat_category", map[string]any{"category_id": otherID}, nil); answer["status"] != "ok" {
			t.Fatalf("never ask: %v", answer)
		}
		// Hard blocks stay: a denied operation, and the agent's own approvals (the scope layer keeps agents out).
		refused(call(token, root, "create_api_token", nil, map[string]any{"name": "x"}), "not for agents")
		if status, _ := c.call("PUT", ws+"/agent/approvals/never-ask", token, map[string]any{"agent": nora.String(),
			"on": true}); status != http.StatusForbidden {
			t.Fatalf("an agent changed Never ask: %d", status)
		}
		if status, _ := c.call("PUT", ws+"/agent/approvals/never-ask", ownerToken, map[string]any{"agent": id.New().String(),
			"on": true}); status != http.StatusNotFound {
			t.Fatalf("never ask for an unknown agent: %d", status)
		}
		if n := text("SELECT CAST(COUNT(*) AS TEXT) FROM audit_events WHERE action = 'agent_approval.never_ask_changed'"); n != "1" {
			t.Fatalf("never ask audit rows: %s", n)
		}
		must(c.call("PUT", ws+"/agent/approvals/never-ask", ownerToken, map[string]any{"agent": nora.String(), "on": false}))(200, "never ask off")

		// Denied operations, unknown ones, and the agent's own card.
		refused(call(token, root, "send_chat_message", params, map[string]any{"body": "yes"}), "not for agents")
		refused(call(token, root, "create_api_token", nil, map[string]any{"name": "x"}), "not for agents")
		refused(call(token, root, "change_password", nil, map[string]any{}), "not for agents")
		refused(call(token, root, "update_agent", map[string]any{"agent_id": nora.String()},
			map[string]any{"tools": []string{"sandbox_shell"}}), "No documented Orbit operation")
		refused(call(token, root, "update_chat_channel", map[string]any{"conversation_id": "../../agents/" + nora.String()},
			map[string]any{"topic": "x"}), "not a valid path segment")
		refused(call(token, root, "update_chat_channel", map[string]any{"conversation_id": ops,
			"workspace_id": id.New().String()}, map[string]any{"topic": "x"}), "only in this workspace")
		// The driver's private areas run only in a DM of the driver and the agent alone.
		refused(call(token, root, "list_notifications", nil, nil), "direct message")
		refused(call(token, root, "me", nil, nil), "direct message")

		// An agent without the tool: the scope layer refuses the route.
		kimRoot := send(ownerToken, "Kim, set the topic", nil)
		kimToken := sessionOf(owner, kim, kimRoot)
		if status, body := c.call("POST", ws+"/agent-tools/api", kimToken, map[string]any{"operation_id": "list_members",
			"conversation_id": ops, "root_message_id": kimRoot}); status != http.StatusForbidden || body["code"] != "agent_scope" {
			t.Fatalf("no orbit_api tool: %d %v", status, body)
		}

		// A member's agent cannot do what the member cannot: Bob's role decides, also after his yes.
		bobRoot := send(bobToken, "make me an admin", nil)
		bobAgent := sessionOf(bob, nora, bobRoot)
		var membership, version string
		if err := database.Pool().QueryRowContext(ctx, "SELECT id, CAST(version AS TEXT) FROM memberships "+
			"WHERE workspace_id = $1 AND user_id = $2", workspace, bob).Scan(&membership, &version); err != nil {
			t.Fatal(err)
		}
		promote := map[string]any{"role": "admin", "expected_version": 0}
		if answer := call(bobAgent, bobRoot, "change_member_role", map[string]any{"membership_id": membership}, promote); answer["status"] != "approval_required" ||
			answer["risky"] != agent.RiskAccess {
			t.Fatalf("role change question: %v", answer)
		}
		send(bobToken, "yes", &bobRoot)
		denied := call(bobAgent, bobRoot, "change_member_role", map[string]any{"membership_id": membership}, promote)
		if denied["status"] != "failed" || denied["http_status"] != float64(http.StatusForbidden) {
			t.Fatalf("member's role change: %v", denied)
		}
		if role := text("SELECT role FROM memberships WHERE id = $1", membership); role != "member" {
			t.Fatalf("Bob's role: %s", role)
		}
		if invitations := call(bobAgent, bobRoot, "list_invitations", nil, nil); invitations["status"] != "failed" {
			t.Fatalf("member reads invitations: %v", invitations)
		}
	})
}
