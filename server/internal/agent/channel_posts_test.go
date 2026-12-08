package agent_test

// post_in_channel end to end over HTTP: which channels an agent may post in for its driver, the approval, the post
// as the agent (never the driver), the join of a public channel, thread replies and the audit.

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

func TestAgentsPostInTheirChannelsAsThemselves(t *testing.T) {
	record, mayUse, unusable, viewer := chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer
	chat.RecordAgentInput, hooks.AgentUnusableSQL, hooks.AgentViewer = agent.RecordInput, agent.UnusableAgentSQL, agent.Viewer
	hooks.AgentMayUse = func(ctx context.Context, q db.Querier, agentID, userID id.ID) (bool, error) {
		return agent.MayUse(ctx, q, agentID, userID)
	}
	t.Cleanup(func() {
		chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer = record, mayUse, unusable, viewer
	})
	testdb.EachBackendNamed(t, "go_agent_post_", func(t *testing.T, database *db.Database) {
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
		count := func(query string, args ...any) int64 {
			t.Helper()
			var n int64
			if err := database.Pool().QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
			return n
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
		ops, news, sales := newChannel(ownerToken, "ops", "public"), newChannel(ownerToken, "news", "public"),
			newChannel(ownerToken, "sales", "public")
		secretRoom, vault := newChannel(ownerToken, "secret", "private"), newChannel(ownerToken, "vault", "private")
		hidden := newChannel(bobToken, "hidden", "private")

		// Nora, a custom agent of ops, news, secret, vault and hidden: in ops, secret and hidden, not yet in news;
		// someone took her out of vault.
		nora := testdb.User(t, database, "nora@agents.example.com")
		exec("UPDATE users SET display_name = 'Nora' WHERE id = $1", nora)
		testdb.Member(t, database, workspace, nora, "member")
		profile := id.New()
		exec("INSERT INTO agent_profiles (id, workspace_id, user_id, created_at, updated_at, kind, tools, all_channels) "+
			"VALUES ($1, $2, $3, $4, $4, 'internal', '[\"post_in_channel\",\"send_direct_message\"]', 0)", profile,
			workspace, nora, timestamp.Now())
		for _, channel := range []string{ops, news, secretRoom, vault, hidden} {
			exec("INSERT INTO agent_profile_channels (agent_id, conversation_id) VALUES ($1, $2)", profile, channel)
		}
		for _, channel := range []string{ops, secretRoom, hidden} {
			exec("INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, read_count, joined_at) "+
				"VALUES ($1, $2, $3, 'mentions', 0, $4)", channel, nora, workspace, timestamp.Now())
		}

		// David's thread with Nora in ops, and one with the default agent.
		thread := func(agentUser *id.ID) (string, string) {
			root := must(c.call("POST", ws+"/chat/conversations/"+ops+"/messages", ownerToken,
				map[string]any{"body": "post something", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
			key := agent.AgentThreadKey(agentUser, id.MustParse(root))
			must(c.call("PUT", "/api/internal/agent/threads/"+key.String(), secret, map[string]any{"workspace_id": workspace,
				"conversation_id": ops, "root_message_id": root, "status": "running", "driver_user_id": owner,
				"waiting_for_user_id": nil, "agent_user_id": agentUser}))(204, "thread")
			token := must(c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": owner,
				"workspace_id": workspace, "agent_user_id": agentUser, "thread_key": key}))(200, "session")["token"].(string)
			return root, token
		}
		root, token := thread(&nora)
		post := func(session, threadRoot, channel, text string, reply *string) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/post", session, map[string]any{"tool": "post_in_channel",
				"channel": channel, "text": text, "thread_root_id": reply, "call_id": id.New().String(),
				"conversation_id": ops, "root_message_id": threadRoot}))(200, "post in "+channel)
		}
		refused := func(channel, text, why string) {
			t.Helper()
			answer := post(token, root, channel, text, nil)
			if answer["status"] != "refused" || !strings.Contains(answer["detail"].(string), why) {
				t.Fatalf("in %s: %v", channel, answer)
			}
		}
		// Not her channel, a private channel David is not in (as an unknown one), a private one she is not in,
		// unknown channels, DMs, and @channel.
		refused("sales", "hi", "You do not work in #sales")
		refused("#hidden", "hi", "No channel")
		refused(hidden, "hi", "No channel")
		refused("vault", "hi", "private and you are not in it")
		refused("nowhere", "hi", "No channel")
		refused("news", "Look <!channel>", "@channel")
		refused("news", "  ", "Give the text")
		if n := count("SELECT COUNT(*) FROM chat_messages WHERE author_id = $1", nora); n != 0 {
			t.Fatalf("a refusal posted %d messages", n)
		}
		// A session cannot post from another driver's thread.
		if status, _ := c.call("POST", ws+"/agent-tools/post", bobToken, map[string]any{"tool": "post_in_channel",
			"channel": "news", "text": "hi", "conversation_id": ops, "root_message_id": root}); status != 403 {
			t.Fatalf("not an agent session: %d", status)
		}

		// ask_all: the post needs David's yes, and offers its own rule; nothing is posted or joined before.
		question := post(token, root, "#News", "Hi all, I am Nora.", nil)
		if question["status"] != "approval_required" || question["always_allow"] != "Post in channels for you" ||
			!strings.Contains(question["action"].(string), "post in #news as Nora") {
			t.Fatalf("question: %v", question)
		}
		if n := count("SELECT COUNT(*) FROM chat_members WHERE conversation_id = $1 AND user_id = $2", news, nora); n != 0 {
			t.Fatal("joined before the yes")
		}
		must(c.call("POST", ws+"/chat/conversations/"+ops+"/messages", ownerToken,
			map[string]any{"body": "yes", "nonce": "yes-1", "thread_root_id": root}))(200, "yes")
		posted := post(token, root, "#News", "Hi all, I am Nora.", nil)
		if posted["status"] != "ok" {
			t.Fatalf("after yes: %v", posted)
		}
		messageID := posted["result"].(map[string]any)["message_id"].(string)
		var author, conversation string
		var threadRoot *string
		if err := database.Pool().QueryRowContext(ctx, "SELECT author_id, conversation_id, thread_root_id FROM chat_messages "+
			"WHERE id = $1", messageID).Scan(&author, &conversation, &threadRoot); err != nil {
			t.Fatal(err)
		}
		if author != nora.String() || conversation != news || threadRoot != nil {
			t.Fatalf("the post: by %s in %s (thread %v)", author, conversation, threadRoot)
		}
		if n := count("SELECT COUNT(*) FROM chat_members WHERE conversation_id = $1 AND user_id = $2", news, nora); n != 1 {
			t.Fatal("Nora did not join #news")
		}
		if n := count("SELECT COUNT(*) FROM audit_events WHERE action = 'agent_post.sent' AND actor_id = $1 "+
			"AND resource_id = $2", owner, news); n != 1 {
			t.Fatalf("audit: %d", n)
		}

		// risky_only: a reply in a thread of the channel runs without a question; a thread of another channel is
		// refused; a private channel of hers that David is in works.
		exec("INSERT INTO agent_approval_modes (workspace_id, user_id, mode, updated_at) VALUES ($1, $2, 'risky_only', $3)",
			workspace, owner, timestamp.Now())
		reply := post(token, root, "news", "And a follow-up.", &messageID)
		if reply["status"] != "ok" || reply["result"].(map[string]any)["thread_root_id"] != messageID {
			t.Fatalf("thread reply: %v", reply)
		}
		if answer := post(token, root, "ops", "Wrong thread.", &messageID); answer["status"] != "refused" ||
			!strings.Contains(answer["detail"].(string), "thread_root_id") {
			t.Fatalf("a thread of another channel: %v", answer)
		}
		if answer := post(token, root, secretRoom, "Private note.", nil); answer["status"] != "ok" {
			t.Fatalf("a private channel of both: %v", answer)
		}

		// The default agent works in every channel David can see: #sales too, joining it.
		defaultRoot, defaultToken := thread(nil)
		answer := post(defaultToken, defaultRoot, "sales", "Weekly numbers are in.", nil)
		if answer["status"] != "ok" {
			t.Fatalf("default agent: %v", answer)
		}
		bot, _ := agent.BotUserID(ctx, database.Pool())
		if n := count("SELECT COUNT(*) FROM chat_messages WHERE conversation_id = $1 AND author_id = $2", sales, bot); n != 1 {
			t.Fatal("the default agent's post")
		}
		if answer := post(defaultToken, defaultRoot, "hidden", "hi", nil); answer["status"] != "refused" {
			t.Fatalf("default agent in a channel David is not in: %v", answer)
		}
		// Never as David.
		if n := count("SELECT COUNT(*) FROM chat_messages WHERE author_id = $1 AND conversation_id IN ($2, $3, $4)",
			owner, news, sales, secretRoom); n != 0 {
			t.Fatalf("%d posts as the driver", n)
		}

		// Without the tool on her card, Orbit refuses the route.
		exec("UPDATE agent_profiles SET tools = '[\"send_direct_message\"]' WHERE id = $1", profile)
		if status, body := c.call("POST", ws+"/agent-tools/post", token, map[string]any{"tool": "post_in_channel",
			"channel": "news", "text": "hi", "conversation_id": ops, "root_message_id": root}); status == 200 &&
			body["status"] == "ok" {
			t.Fatalf("posted without the tool: %v", body)
		}
	})
}
