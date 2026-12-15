package agent_test

// Threads that agents follow (thread_follows.go): a mention or an agent's reply starts following; a person's reply
// without a mention then wakes the agent that was active there last, marked for its check; agent messages, replies
// that name someone else, stopped and idle follows, and the hourly cap wake nobody.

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

func TestIsStopFollowing(t *testing.T) {
	for _, yes := range []string{"<@0199c3a0-0000-7000-8000-000000000001> stop following", "Stop following this thread.",
		"<@x> please stop replying here", "unfollow", "stop answering in this thread, please!"} {
		if !agent.IsStopFollowing(yes) {
			t.Errorf("%q is a stop", yes)
		}
	}
	for _, no := range []string{"stop following up with Acme", "<@x> stop replying to customers with templates", "",
		"don't stop following", "please summarize and stop following"} {
		if agent.IsStopFollowing(no) {
			t.Errorf("%q is not a stop", no)
		}
	}
}

func TestAgentsFollowThreadsTheyWereMentionedOrRepliedIn(t *testing.T) {
	record, mayUse, unusable, viewer := chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer
	chat.RecordAgentInput, hooks.AgentUnusableSQL, hooks.AgentViewer = agent.RecordInput, agent.UnusableAgentSQL, agent.Viewer
	hooks.AgentMayUse = func(ctx context.Context, q db.Querier, agentID, userID id.ID) (bool, error) {
		return agent.MayUse(ctx, q, agentID, userID)
	}
	t.Cleanup(func() {
		chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer = record, mayUse, unusable, viewer
	})
	testdb.EachBackendNamed(t, "go_agent_follow_", func(t *testing.T, database *db.Database) {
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
		workspace := testdb.Workspace(t, database, owner, "Acme")
		bob := testdb.User(t, database, "bob@example.com")
		testdb.Member(t, database, workspace, bob, "member")
		ivy := testdb.User(t, database, "ivy@agents.orbit.invalid")
		testdb.Member(t, database, workspace, ivy, "member")
		exec("UPDATE users SET display_name = 'Ivy' WHERE id = $1", ivy)
		exec("INSERT INTO agent_profiles (id, workspace_id, user_id, created_at, updated_at, kind, scopes, allow_dms, "+
			"all_channels) VALUES ($1, $2, $3, $4, $4, 'internal', 'chat:read chat:write', 1, 1)", id.New(), workspace,
			ivy, timestamp.Now())
		ownerToken, bobToken := testdb.Session(t, database, owner), testdb.Session(t, database, bob)
		ws := "/api/v1/workspaces/" + workspace.String()
		bot := id.MustParse(must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")["bot_user_id"].(string))

		channel := must(c.call("POST", ws+"/chat/conversations", ownerToken,
			map[string]any{"name": "Ops", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		must(c.call("POST", ws+"/chat/conversations/"+channel+"/join", bobToken, nil))(200, "bob joins")
		post := func(token string, root *string, body string) string {
			t.Helper()
			payload := map[string]any{"body": body, "nonce": id.New().String()}
			if root != nil {
				payload["thread_root_id"] = *root
			}
			return must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", token, payload))(200,
				"send "+body)["result"].(map[string]any)["id"].(string)
		}
		agentPost := func(agentUser *id.ID, root string, body string) {
			t.Helper()
			payload := map[string]any{"workspace_id": workspace, "conversation_id": channel, "root_message_id": root,
				"body": body, "nonce": id.New().String()}
			if agentUser != nil {
				payload["agent_user_id"] = *agentUser
			}
			must(c.call("POST", "/api/internal/agent/messages", secret, payload))(200, "agent posts "+body)
		}
		// pending is the queued inputs, acknowledged as read.
		pending := func() []map[string]any {
			t.Helper()
			list := must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "pending")["inputs"].([]any)
			out := []map[string]any{}
			for _, item := range list {
				input := item.(map[string]any)
				must(c.call("POST", "/api/internal/agent/inputs/"+input["message_id"].(string)+"/ack", secret, nil))(204, "ack")
				out = append(out, input)
			}
			return out
		}
		agentOf := func(input map[string]any) string {
			if a, ok := input["agent"].(map[string]any); ok {
				return a["user_id"].(string)
			}
			return bot.String()
		}
		mention := func(user id.ID) string { return "<@" + user.String() + "> " }

		// A mention in a root starts the thread and following; it always runs (no check).
		root := post(ownerToken, nil, mention(bot)+"plan the launch")
		if inputs := pending(); len(inputs) != 1 || inputs[0]["followed_thread"] != false || inputs[0]["kind"] != "instruction" {
			t.Fatalf("mention: %v", inputs)
		}
		agentPost(nil, root, "Here is a plan.")
		if inputs := pending(); len(inputs) != 0 {
			t.Fatalf("an agent's message woke an agent: %v", inputs)
		}

		// Bob's reply without a mention: an input for the agent, marked for its check, driven by Bob, with the thread.
		reply := post(bobToken, &root, "What about Friday?")
		inputs := pending()
		if len(inputs) != 1 || inputs[0]["followed_thread"] != true || inputs[0]["author_id"] != bob.String() ||
			inputs[0]["kind"] != "instruction" || inputs[0]["message_id"] != reply || agentOf(inputs[0]) != bot.String() {
			t.Fatalf("followed reply: %v", inputs)
		}
		lines := inputs[0]["thread_context"].([]any)
		if len(lines) != 3 || !strings.Contains(lines[0].(map[string]any)["body"].(string), "plan the launch") ||
			lines[1].(map[string]any)["agent"] != true || lines[2].(map[string]any)["body"] != "What about Friday?" {
			t.Fatalf("thread context: %v", lines)
		}
		// The sidecar logs the check (no content).
		must(c.call("PUT", "/api/internal/agent/inputs/"+reply+"/reply-check", secret,
			map[string]any{"model": "claude-haiku-5-5", "respond": false, "tokens": 120, "invalid": false}))(204, "check")
		var respond, tokens int64
		var checkAgent string
		if err := database.Pool().QueryRowContext(ctx, "SELECT respond, tokens, agent_user_id FROM agent_reply_checks "+
			"WHERE message_id = $1", reply).Scan(&respond, &tokens, &checkAgent); err != nil || respond != 0 ||
			tokens != 120 || checkAgent != bot.String() {
			t.Fatalf("check log: %d %d %s %v", respond, tokens, checkAgent, err)
		}

		// A reply that names someone else is for them.
		post(ownerToken, &root, mention(bob)+"can you check the venue?")
		if inputs := pending(); len(inputs) != 0 {
			t.Fatalf("a reply to Bob woke the agent: %v", inputs)
		}

		// Ivy is mentioned in the thread: she follows too, and as the one active last she gets the next reply.
		post(bobToken, &root, mention(ivy)+"book the room")
		if inputs := pending(); len(inputs) != 1 || agentOf(inputs[0]) != ivy.String() || inputs[0]["followed_thread"] != false {
			t.Fatalf("Ivy's mention: %v", inputs)
		}
		post(bobToken, &root, "and order coffee")
		if inputs := pending(); len(inputs) != 1 || agentOf(inputs[0]) != ivy.String() || inputs[0]["followed_thread"] != true {
			t.Fatalf("after Ivy: %v", inputs)
		}
		var followers []any
		followers = must(c.call("GET", ws+"/agent-thread-follows/"+root, bobToken, nil))(200, "followers")["agent_user_ids"].([]any)
		if len(followers) != 2 || followers[0] != ivy.String() {
			t.Fatalf("followers: %v", followers)
		}

		// "@Ivy stop following": the agent still answers it, then the reply goes to the default agent.
		post(ownerToken, &root, mention(ivy)+"stop following")
		if inputs := pending(); len(inputs) != 1 || agentOf(inputs[0]) != ivy.String() {
			t.Fatalf("stop: %v", inputs)
		}
		agentPost(&ivy, root, "OK, I stopped following this thread.")
		post(bobToken, &root, "thanks")
		if inputs := pending(); len(inputs) != 1 || agentOf(inputs[0]) != bot.String() || inputs[0]["followed_thread"] != true {
			t.Fatalf("after the stop: %v", inputs)
		}

		// The thread menu stops every agent; a stranger cannot read the thread.
		stranger := testdb.User(t, database, "stranger@example.com")
		must(c.call("DELETE", ws+"/agent-thread-follows/"+root, testdb.Session(t, database, stranger), nil))(404, "stranger")
		if stopped := must(c.call("DELETE", ws+"/agent-thread-follows/"+root, bobToken, nil))(200, "stop all")["stopped"]; stopped != float64(1) {
			t.Fatalf("stopped: %v", stopped)
		}
		post(bobToken, &root, "anyone?")
		if inputs := pending(); len(inputs) != 0 {
			t.Fatalf("a stopped thread woke an agent: %v", inputs)
		}
		// A new mention follows again.
		post(bobToken, &root, mention(bot)+"one more thing")
		pending()
		post(bobToken, &root, "the budget is 2k")
		if inputs := pending(); len(inputs) != 1 || inputs[0]["followed_thread"] != true {
			t.Fatalf("after a new mention: %v", inputs)
		}

		// Seven days without the agent's activity end following.
		exec("UPDATE agent_thread_follows SET active_at = $1 WHERE root_message_id = $2",
			int64(timestamp.Now())-8*24*60*60*1000, root)
		post(bobToken, &root, "still there?")
		if inputs := pending(); len(inputs) != 0 {
			t.Fatalf("an idle follow woke the agent: %v", inputs)
		}

		// An agent's own thread: following starts with its reply; the hourly cap ends un-mentioned wakes.
		other := post(ownerToken, nil, "Standup notes")
		agentPost(nil, other, "Summary: all good.")
		for i := 0; i < 20; i++ {
			exec("INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, root_message_id, "+
				"author_id, kind, created_at, acked_at, followed) VALUES ($1, $2, $3, $4, $4, $5, 'instruction', $6, $6, 1)",
				id.New(), workspace, channel, other, bob, timestamp.Now())
		}
		post(bobToken, &other, "ok")
		if inputs := pending(); len(inputs) != 0 {
			t.Fatalf("the cap: %v", inputs)
		}
		exec("UPDATE agent_inputs SET created_at = $1 WHERE root_message_id = $2 AND acked_at = created_at",
			int64(timestamp.Now())-2*60*60*1000, other)
		post(bobToken, &other, "what was decided?")
		if inputs := pending(); len(inputs) != 1 || inputs[0]["followed_thread"] != true {
			t.Fatalf("after the cap's hour: %v", inputs)
		}
	})
}
