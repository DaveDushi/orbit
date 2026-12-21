package agent_test

// What a reply answers reaches the agent: a quote reply (chat's Reply) carries the quoted message, and a reply in the
// thread of a message the agent sent for someone else (agent_relays) that mentions the agent is the replier's own
// instruction, not an answer relayed to the requester.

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

func TestRepliesCarryWhatTheyAnswerAndAMentionInARelayThreadIsForTheAgent(t *testing.T) {
	record, mayUse, unusable, viewer := chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer
	chat.RecordAgentInput, hooks.AgentUnusableSQL, hooks.AgentViewer = agent.RecordInput, agent.UnusableAgentSQL, agent.Viewer
	hooks.AgentMayUse = func(ctx context.Context, q db.Querier, agentID, userID id.ID) (bool, error) {
		return agent.MayUse(ctx, q, agentID, userID)
	}
	t.Cleanup(func() {
		chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer = record, mayUse, unusable, viewer
	})
	testdb.EachBackendNamed(t, "go_agent_reply_", func(t *testing.T, database *db.Database) {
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
		rachel := testdb.User(t, database, "rachel@example.com")
		exec("UPDATE users SET display_name = 'Rachel' WHERE id = $1", rachel)
		workspace := testdb.Workspace(t, database, rachel, "Acme")
		david := testdb.User(t, database, "david@example.com")
		exec("UPDATE users SET display_name = 'David' WHERE id = $1", david)
		testdb.Member(t, database, workspace, david, "member")
		rachelToken, davidToken := testdb.Session(t, database, rachel), testdb.Session(t, database, david)
		ws := "/api/v1/workspaces/" + workspace.String()
		inputs := func() []map[string]any {
			t.Helper()
			var out []map[string]any
			for range 3 {
				for _, in := range must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200,
					"inputs")["inputs"].([]any) {
					out = append(out, in.(map[string]any))
				}
			}
			exec("UPDATE agent_inputs SET acked_at = $1 WHERE acked_at IS NULL", timestamp.Now())
			return out
		}
		inputOf := func(all []map[string]any, message string) map[string]any {
			t.Helper()
			for _, in := range all {
				if in["message_id"] == message {
					return in
				}
			}
			t.Fatalf("no input for %s in %v", message, all)
			return nil
		}
		post := func(token, conversation, body string, extra map[string]any) string {
			t.Helper()
			payload := map[string]any{"body": body, "nonce": id.New().String()}
			for k, v := range extra {
				payload[k] = v
			}
			return must(c.call("POST", ws+"/chat/conversations/"+conversation+"/messages", token,
				payload))(200, body)["result"].(map[string]any)["id"].(string)
		}

		// Rachel's run in a channel thread has the agent message David (risky_only: no question).
		inputs()
		bot, _ := agent.BotUserID(ctx, database.Pool())
		mention := "<@" + bot.String() + ">"
		channel := must(c.call("POST", ws+"/chat/conversations", rachelToken,
			map[string]any{"name": "Ops", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		root := post(rachelToken, channel, mention+" ask David for the report", nil)
		must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": channel, "root_message_id": root, "status": "running", "driver_user_id": rachel,
			"waiting_for_user_id": nil}))(204, "thread")
		token := must(c.call("POST", "/api/internal/agent/sessions", secret,
			map[string]any{"user_id": rachel, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
		exec("INSERT INTO agent_approval_modes (workspace_id, user_id, mode, updated_at) VALUES ($1, $2, 'risky_only', $3)",
			workspace, rachel, timestamp.Now())
		send := func(text string) (string, string) {
			t.Helper()
			sent := must(c.call("POST", ws+"/agent-tools/message", token, map[string]any{"tool": "send_direct_message",
				"to": "David", "text": text, "wait_for_reply": false, "call_id": id.New().String(),
				"conversation_id": channel, "root_message_id": root}))(200, "send")
			if sent["status"] != "ok" {
				t.Fatalf("send: %v", sent)
			}
			result := sent["result"].(map[string]any)
			return result["conversation_id"].(string), result["message_id"].(string)
		}
		dm, relayed := send("Rachel asks: is the report ready?")
		if n := count("SELECT COUNT(*) FROM chat_messages WHERE id = $1 AND body LIKE '%(mention me in it to ask me "+
			"instead)%'", relayed); n != 1 {
			t.Fatalf("the relayed message does not say how to ask the agent")
		}
		inputs()
		inRachelsThread := func() int64 {
			return count("SELECT COUNT(*) FROM chat_messages WHERE conversation_id = $1 AND thread_root_id = $2 "+
				"AND author_id = $3 AND body LIKE '**David** replied:%'", channel, root, bot)
		}
		relayOpen := func() int64 {
			return count("SELECT COUNT(*) FROM agent_relays WHERE sent_message_id = $1 AND closed_at IS NULL", relayed)
		}

		// David mentions the agent in the thread: his own instruction, in his DM with the agent, driven by him; nothing
		// goes to Rachel, and the relay stays open.
		task := post(davidToken, dm, mention+" draft the report and tell Rachel when it is done",
			map[string]any{"thread_root_id": relayed})
		in := inputOf(inputs(), task)
		relay, _ := in["relay"].(map[string]any)
		if in["kind"] != "instruction" || in["author_id"] != david.String() || in["conversation_id"] != dm ||
			in["thread_key"] != relayed || relay == nil || relay["requester_name"] != "Rachel" ||
			relay["requester_id"] != rachel.String() || relay["message_id"] != relayed || relay["open"] != true ||
			!strings.HasPrefix(relay["body"].(string), "Rachel asks: is the report ready?") {
			t.Fatalf("David's instruction: %v", in)
		}
		if inRachelsThread() != 0 || relayOpen() != 1 {
			t.Fatalf("a mention was relayed to Rachel (%d) or closed the relay (open %d)", inRachelsThread(), relayOpen())
		}
		// While the agent works there for David, his plain reply steers that run; it is not relayed either.
		must(c.call("PUT", "/api/internal/agent/threads/"+relayed, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": dm, "root_message_id": relayed, "status": "running", "driver_user_id": david,
			"waiting_for_user_id": nil}))(204, "David's run")
		steer := post(davidToken, dm, "use the Q4 numbers", map[string]any{"thread_root_id": relayed})
		if in := inputOf(inputs(), steer); in["refused"] != nil || in["author_id"] != david.String() || inRachelsThread() != 0 {
			t.Fatalf("a reply during David's run: %v", in)
		}
		// Without a mention and with the agent idle there, a reply answers Rachel as before, once; a quote reply
		// says which message it answers.
		must(c.call("PUT", "/api/internal/agent/threads/"+relayed, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": dm, "root_message_id": relayed, "status": "idle", "driver_user_id": david,
			"waiting_for_user_id": nil}))(204, "idle")
		post(davidToken, dm, "Yes, it is ready.", map[string]any{"thread_root_id": relayed, "reply_to_id": steer})
		inputs()
		if inRachelsThread() != 1 || relayOpen() != 0 || count("SELECT COUNT(*) FROM chat_messages WHERE "+
			"thread_root_id = $1 AND body = $2", root, "**David** replied:\n> Yes, it is ready.\n\n"+
			"_In reply to David's message:_\n> use the Q4 numbers") != 1 {
			t.Fatalf("a plain reply: relayed %d, open %d", inRachelsThread(), relayOpen())
		}

		// A quote reply in the DM, and one with a mention in a channel: the input names the quoted message.
		quotedDm := post(davidToken, dm, "Explain this.", map[string]any{"reply_to_id": relayed})
		quotedChannel := post(rachelToken, channel, mention+" what does this mean?", map[string]any{"reply_to_id": root})
		all := inputs()
		for _, check := range []struct{ message, body string }{
			{quotedDm, "Rachel asks: is the report ready?"},
			{quotedChannel, mention + " ask David for the report"},
		} {
			in := inputOf(all, check.message)
			reply, _ := in["reply_to"].(map[string]any)
			if reply == nil || !strings.HasPrefix(reply["body"].(string), check.body) || reply["author_name"] == "" ||
				reply["created_at"] == nil || reply["files"] == nil || reply["cards"] == nil || in["relay"] != nil {
				t.Fatalf("the quote reply %s: %v", check.message, in)
			}
		}
		// A quote of a deleted message is dropped.
		exec("UPDATE chat_messages SET deleted_at = $1 WHERE id = $2", timestamp.Now(), root)
		again := post(rachelToken, channel, mention+" and now?", nil)
		exec("UPDATE chat_messages SET reply_to_id = $1 WHERE id = $2", root, again)
		if in := inputOf(inputs(), again); in["reply_to"] != nil {
			t.Fatalf("a deleted quote reached the agent: %v", in)
		}
	})
}
