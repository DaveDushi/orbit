package agent_test

// pin_message, unpin_message and list_pins end to end over HTTP: the driver's chat rules (member, not archived), the
// agent's channels, the approval, the pin as the agent (never the driver) and the audit.

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestAgentsPinMessagesAsThemselvesWhereTheDriverMay(t *testing.T) {
	record, mayUse, unusable, viewer := chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer
	chat.RecordAgentInput, hooks.AgentUnusableSQL, hooks.AgentViewer = agent.RecordInput, agent.UnusableAgentSQL, agent.Viewer
	hooks.AgentMayUse = func(ctx context.Context, q db.Querier, agentID, userID id.ID) (bool, error) {
		return agent.MayUse(ctx, q, agentID, userID)
	}
	t.Cleanup(func() {
		chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer = record, mayUse, unusable, viewer
	})
	testdb.EachBackendNamed(t, "go_agent_pin_", func(t *testing.T, database *db.Database) {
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
		newChannel := func(token, name, kind string) string {
			return must(c.call("POST", ws+"/chat/conversations", token, map[string]any{"name": name, "kind": kind}))(200,
				name)["result"].(map[string]any)["id"].(string)
		}
		send := func(token, channel, body string) string {
			return must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", token,
				map[string]any{"body": body, "nonce": id.New().String()}))(200, body)["result"].(map[string]any)["id"].(string)
		}
		ops, news, sales := newChannel(ownerToken, "ops", "public"), newChannel(ownerToken, "news", "public"),
			newChannel(ownerToken, "sales", "public")
		vault, old := newChannel(ownerToken, "vault", "private"), newChannel(ownerToken, "old", "public")
		lobby := newChannel(bobToken, "lobby", "private") // Bob's; David is not in it.

		// Nora works in ops, news, vault, old and lobby; she is in ops, old and lobby, not in news or vault.
		nora := testdb.User(t, database, "nora@agents.example.com")
		exec("UPDATE users SET display_name = 'Nora' WHERE id = $1", nora)
		testdb.Member(t, database, workspace, nora, "member")
		profile := id.New()
		exec("INSERT INTO agent_profiles (id, workspace_id, user_id, created_at, updated_at, kind, tools, all_channels) "+
			"VALUES ($1, $2, $3, $4, $4, 'internal', '[\"pin_message\",\"unpin_message\",\"list_pins\"]', 0)", profile,
			workspace, nora, timestamp.Now())
		for _, channel := range []string{ops, news, vault, old, lobby} {
			exec("INSERT INTO agent_profile_channels (agent_id, conversation_id) VALUES ($1, $2)", profile, channel)
		}
		for _, channel := range []string{ops, old, lobby} {
			exec("INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, read_count, joined_at) "+
				"VALUES ($1, $2, $3, 'mentions', 0, $4)", channel, nora, workspace, timestamp.Now())
		}
		decision, inNews, inSales := send(ownerToken, ops, "We ship on Friday."), send(ownerToken, news, "Launch notes"),
			send(ownerToken, sales, "Q4 numbers")
		inVault, inOld, inLobby := send(ownerToken, vault, "Keys"), send(ownerToken, old, "Old plan"),
			send(bobToken, lobby, "Lobby rules")
		must(c.call("POST", ws+"/chat/conversations/"+old+"/archive", ownerToken, nil))(200, "archive old")

		root := send(ownerToken, ops, "pin the decision")
		key := agent.AgentThreadKey(&nora, id.MustParse(root))
		must(c.call("PUT", "/api/internal/agent/threads/"+key.String(), secret, map[string]any{"workspace_id": workspace,
			"conversation_id": ops, "root_message_id": root, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil, "agent_user_id": nora}))(204, "thread")
		token := must(c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": owner,
			"workspace_id": workspace, "agent_user_id": nora, "thread_key": key}))(200, "session")["token"].(string)
		call := func(tool, message string) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/pin", token, map[string]any{"tool": tool, "message_id": message,
				"call_id": id.New().String(), "conversation_id": ops, "root_message_id": root}))(200, tool+" "+message)
		}
		refused := func(message, why string) {
			t.Helper()
			answer := call("pin_message", message)
			if answer["status"] != "refused" || !strings.Contains(answer["detail"].(string), why) {
				t.Fatalf("pin %s: %v", message, answer)
			}
		}
		pinnedBy := func(message string) string {
			return text("SELECT pinned_by FROM chat_messages WHERE id = $1", message)
		}

		// The driver's rules: not a member (a private channel; it answers as an unknown message), archived, no such
		// message.
		refused(inLobby, "No message")
		refused(inOld, "archived")
		refused(id.New().String(), "No message")
		refused("nope", "message_id")
		// The agent's rules: not her channel; a private channel she is not in.
		refused(inSales, "You do not work in #sales")
		refused(inVault, "You are not in #vault")
		for _, message := range []string{inLobby, inOld, inSales, inVault} {
			if pinnedBy(message) != "" {
				t.Fatalf("a refusal pinned %s", message)
			}
		}
		// Never as David: an agent session cannot use the people's pin route.
		if status, _ := c.call("PUT", ws+"/chat/messages/"+decision+"/pin", token, map[string]any{"pinned": true}); status != 403 {
			t.Fatalf("agent session on the pin route: %d", status)
		}
		// Not an agent session.
		if status, _ := c.call("POST", ws+"/agent-tools/pin", bobToken, map[string]any{"tool": "pin_message",
			"message_id": decision, "conversation_id": ops, "root_message_id": root}); status != 403 {
			t.Fatalf("not an agent session: %d", status)
		}

		// ask_all: the pin needs David's yes and offers its own rule.
		question := call("pin_message", decision)
		if question["status"] != "approval_required" || question["always_allow"] != "Pin and unpin messages for you" ||
			!strings.Contains(question["action"].(string), "pin this message of David in #ops") {
			t.Fatalf("question: %v", question)
		}
		if pinnedBy(decision) != "" {
			t.Fatal("pinned before the yes")
		}
		must(c.call("POST", ws+"/chat/conversations/"+ops+"/messages", ownerToken,
			map[string]any{"body": "yes", "nonce": "yes-1", "thread_root_id": root}))(200, "yes")
		if answer := call("pin_message", decision); answer["status"] != "ok" {
			t.Fatalf("after yes: %v", answer)
		}
		if pinnedBy(decision) != nora.String() {
			t.Fatalf("pinned by %q, not Nora", pinnedBy(decision))
		}
		if author := text("SELECT author_id FROM chat_messages WHERE conversation_id = $1 AND kind = 'pin'", ops); author != nora.String() {
			t.Fatalf("the pin row's author: %q", author)
		}
		if n := text("SELECT CAST(COUNT(*) AS TEXT) FROM audit_events WHERE action = 'agent_pin.pinned' AND actor_id = $1 "+
			"AND resource_id = $2", owner, decision); n != "1" {
			t.Fatalf("audit: %s", n)
		}
		// Pinned already: nothing to ask.
		if answer := call("pin_message", decision); answer["status"] != "ok" || answer["unchanged"] != true {
			t.Fatalf("again: %v", answer)
		}
		// list_pins reads the people's route with the driver's session.
		must(c.call("GET", ws+"/chat/conversations/"+ops+"/pins", token, nil))(200, "list pins")

		// "Always allow": the rule runs an unpin and a pin in a public channel she joins, without a question.
		exec("INSERT INTO agent_approval_rules (id, workspace_id, user_id, rule_key, label, created_at) "+
			"VALUES ($1, $2, $3, 'orbit:pin_message', 'Pin and unpin messages for you', $4)", id.New(), workspace, owner,
			timestamp.Now())
		if answer := call("unpin_message", decision); answer["status"] != "ok" || pinnedBy(decision) != "" {
			t.Fatalf("unpin: %v", answer)
		}
		if answer := call("pin_message", inNews); answer["status"] != "ok" || pinnedBy(inNews) != nora.String() {
			t.Fatalf("pin in news: %v", answer)
		}
		if n := text("SELECT CAST(COUNT(*) AS TEXT) FROM chat_members WHERE conversation_id = $1 AND user_id = $2", news, nora); n != "1" {
			t.Fatal("Nora did not join #news")
		}

		// Without the tools on her card, Orbit refuses the routes.
		exec("UPDATE agent_profiles SET tools = '[\"read_messages\"]' WHERE id = $1", profile)
		if status, body := c.call("POST", ws+"/agent-tools/pin", token, map[string]any{"tool": "pin_message",
			"message_id": decision, "conversation_id": ops, "root_message_id": root}); status == 200 && body["status"] == "ok" {
			t.Fatalf("pinned without the tool: %v", body)
		}
		if status, _ := c.call("GET", ws+"/chat/conversations/"+ops+"/pins", token, nil); status != 403 {
			t.Fatalf("list pins without the tool: %d", status)
		}
	})
}
