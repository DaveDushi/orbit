package agent_test

// send_direct_message end to end over HTTP: who the driver may message, the approval, the DM as the agent, the
// external agent's input, the reply brought back into the driver's thread, the expiry and the audit.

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

func TestMessagesToPeopleAndAgentsAreTheDriversAndTheirRepliesComeBack(t *testing.T) {
	// As the app wires them: inputs from chat, and the agents' "Who can use this agent" in DMs.
	record, mayUse, unusable, viewer := chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer
	chat.RecordAgentInput, hooks.AgentUnusableSQL, hooks.AgentViewer = agent.RecordInput, agent.UnusableAgentSQL, agent.Viewer
	hooks.AgentMayUse = func(ctx context.Context, q db.Querier, agentID, userID id.ID) (bool, error) {
		return agent.MayUse(ctx, q, agentID, userID)
	}
	t.Cleanup(func() {
		chat.RecordAgentInput, hooks.AgentMayUse, hooks.AgentUnusableSQL, hooks.AgentViewer = record, mayUse, unusable, viewer
	})
	testdb.EachBackendNamed(t, "go_agent_dm_", func(t *testing.T, database *db.Database) {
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

		person := func(name, role string, workspace id.ID) id.ID {
			user := testdb.User(t, database, strings.ToLower(name)+"@example.com")
			exec("UPDATE users SET display_name = $1 WHERE id = $2", name, user)
			if role != "" {
				testdb.Member(t, database, workspace, user, role)
			}
			return user
		}
		owner := testdb.User(t, database, "david@example.com")
		exec("UPDATE users SET display_name = 'David' WHERE id = $1", owner)
		workspace := testdb.Workspace(t, database, owner, "Acme")
		ann, bob := person("Ann", "member", workspace), person("Bob", "member", workspace)
		guest, sue := person("Gus", "guest", workspace), person("Sue", "member", workspace)
		bea, _ := person("Bea", "member", workspace), person("Olga", "", workspace)
		exec("UPDATE users SET suspended_at = $1 WHERE id = $2", timestamp.Now(), sue)
		exec("INSERT INTO user_blocks (blocker_id, blocked_id, created_at) VALUES ($1, $2, $3)", bea, owner, timestamp.Now())
		// Cody: an external agent only David may use; Quiet: one without DMs; Ivy: an agent that runs in Orbit.
		agentUser := func(name, kind string, dms int64, onlyOwner bool) id.ID {
			user := person(name, "member", workspace)
			profile := id.New()
			exec("INSERT INTO agent_profiles (id, workspace_id, user_id, created_at, updated_at, kind, scopes, allow_dms, "+
				"selected_users_only) VALUES ($1, $2, $3, $4, $4, $5, 'chat:read chat:write', $6, $7)", profile, workspace,
				user, timestamp.Now(), kind, dms, map[bool]int64{true: 1, false: 0}[onlyOwner])
			if onlyOwner {
				exec("INSERT INTO agent_profile_users (agent_id, user_id) VALUES ($1, $2)", profile, owner)
			}
			return user
		}
		cody := agentUser("Cody", "external", 1, true)
		agentUser("Quiet", "external", 0, false)
		agentUser("Ivy", "internal", 1, false)
		ownerToken, bobToken := testdb.Session(t, database, owner), testdb.Session(t, database, bob)
		codyToken, annToken := testdb.Session(t, database, cody), testdb.Session(t, database, ann)
		ws := "/api/v1/workspaces/" + workspace.String()

		// The bot joins; a thread in a channel run by David, and one run by Bob, each with its agent session.
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		channel := must(c.call("POST", ws+"/chat/conversations", ownerToken,
			map[string]any{"name": "Ops", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		thread := func(token string, driver id.ID) (string, string) {
			root := must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", token,
				map[string]any{"body": "ask someone", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
			must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
				"conversation_id": channel, "root_message_id": root, "status": "running", "driver_user_id": driver,
				"waiting_for_user_id": nil}))(204, "thread")
			session := must(c.call("POST", "/api/internal/agent/sessions", secret,
				map[string]any{"user_id": driver, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
			return root, session
		}
		root, token := thread(ownerToken, owner)
		bobRoot, bobSession := thread(bobToken, bob)
		send := func(session, threadRoot, to, text string, wait bool) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/message", session, map[string]any{"tool": "send_direct_message",
				"to": to, "text": text, "wait_for_reply": wait, "call_id": id.New().String(), "conversation_id": channel,
				"root_message_id": threadRoot}))(200, "message "+to)
		}
		refused := func(session, threadRoot, to, why string) {
			t.Helper()
			answer := send(session, threadRoot, to, "hello", true)
			if answer["status"] != "refused" || !strings.Contains(answer["detail"].(string), why) {
				t.Fatalf("to %s: %v", to, answer)
			}
		}

		// Who David may message: members, and agents he may use that take DMs; never guests, suspended accounts,
		// people who blocked him, outsiders or himself. An agent that runs in Orbit gets a handover (package scheduled,
		// agents_ask_test.go); without that hook it is refused.
		refused(token, root, "Gus", "guest")
		refused(token, root, "Sue", "suspended")
		refused(token, root, "Bea", "does not take messages")
		refused(token, root, "Olga", "No member")
		refused(token, root, "nobody", "No member")
		refused(token, root, guest.String(), "guest")
		refused(token, root, "Quiet", "does not take direct messages")
		refused(token, root, "Ivy", "handovers are off")
		// Cody's card lists only David: for Bob, Cody does not exist.
		refused(bobSession, bobRoot, "Cody", "No member")
		// A session cannot use another driver's thread.
		if status, _ := c.call("POST", ws+"/agent-tools/message", bobSession, map[string]any{"tool": "send_direct_message",
			"to": "Ann", "text": "hi", "conversation_id": channel, "root_message_id": root}); status != 403 {
			t.Fatalf("another driver's thread: %d", status)
		}
		if n := count("SELECT COUNT(*) FROM chat_conversations WHERE kind = 'dm'"); n != 0 {
			t.Fatalf("a refusal opened %d DMs", n)
		}

		// ask_all: a message to a person needs David's yes, and offers its own rule.
		question := send(token, root, "@ann", "Which project is late?", true)
		if question["status"] != "approval_required" || question["always_allow"] != "Message people for you" ||
			question["risky"] != nil || !strings.Contains(question["action"].(string), "to Ann (person)") {
			t.Fatalf("question: %v", question)
		}
		if n := count("SELECT COUNT(*) FROM chat_conversations WHERE kind = 'dm'"); n != 0 {
			t.Fatalf("a question opened %d DMs", n)
		}
		must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", ownerToken,
			map[string]any{"body": "yes", "nonce": "yes-1", "thread_root_id": root}))(200, "yes")
		sent := send(token, root, "@ann", "Which project is late?", true)
		if sent["status"] != "ok" {
			t.Fatalf("after yes: %v", sent)
		}
		result := sent["result"].(map[string]any)
		annDm := result["conversation_id"].(string)
		var body, author string
		if err := database.Pool().QueryRowContext(ctx, "SELECT body, author_id FROM chat_messages WHERE id = $1",
			result["message_id"]).Scan(&body, &author); err != nil {
			t.Fatal(err)
		}
		bot, _ := agent.BotUserID(ctx, database.Pool())
		if author != bot.String() || body != "Which project is late?\n\n_Reply in this thread to answer David (mention me in it to ask me "+
			"instead); other messages go to me as usual._" {
			t.Fatalf("the DM: %q by %s", body, author)
		}
		if n := count("SELECT COUNT(*) FROM chat_members WHERE conversation_id = $1 AND user_id IN ($2, $3)", annDm,
			ann, bot); n != 2 {
			t.Fatalf("DM members: %d", n)
		}
		// Every sent message is audited: who asked, whom, where.
		var metadata string
		if err := database.Pool().QueryRowContext(ctx, "SELECT metadata_json FROM audit_events WHERE action = "+
			"'agent_message.sent' AND actor_id = $1 AND resource_id = $2", owner, annDm).Scan(&metadata); err != nil {
			t.Fatalf("audit: %v", err)
		}
		for _, want := range []string{ann.String(), root, `"target_kind":"person"`} {
			if !strings.Contains(metadata, want) {
				t.Fatalf("audit metadata %s lacks %s", metadata, want)
			}
		}

		// risky_only: a message to an agent David may use runs without a question; Cody gets it as an input.
		exec("INSERT INTO agent_approval_modes (workspace_id, user_id, mode, updated_at) VALUES ($1, $2, 'risky_only', $3)",
			workspace, owner, timestamp.Now())
		toCody := send(token, root, "Cody", "Is the deploy done?", true)
		if toCody["status"] != "ok" {
			t.Fatalf("to Cody: %v", toCody)
		}
		codyDm := toCody["result"].(map[string]any)["conversation_id"].(string)
		if n := count("SELECT COUNT(*) FROM agent_inputs WHERE agent_user_id = $1 AND conversation_id = $2 "+
			"AND author_id = $3 AND acked_at IS NULL", cody, codyDm, bot); n != 1 {
			t.Fatalf("Cody's input: %d", n)
		}

		// (The sidecar took the earlier messages of the channel, David's "yes" among them.)
		exec("UPDATE agent_inputs SET acked_at = $1 WHERE conversation_id = $2", timestamp.Now(), channel)
		// The run waits for Cody. Cody answers in the DM: the answer comes back into David's thread as the agent,
		// and the agent gets it there as an answer; the DM itself starts no run.
		must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": channel, "root_message_id": root, "status": "waiting", "driver_user_id": owner,
			"waiting_for_user_id": cody}))(204, "waiting")
		must(c.call("POST", ws+"/chat/conversations/"+codyDm+"/messages", codyToken,
			map[string]any{"body": "Yes, deployed at 14:00.", "nonce": "cody-1"}))(200, "Cody's reply")
		var inputs []any
		for range 3 {
			inputs = must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")["inputs"].([]any)
			if len(inputs) > 0 {
				break
			}
		}
		if len(inputs) != 1 {
			t.Fatalf("inputs after the reply: %v", inputs)
		}
		answer := inputs[0].(map[string]any)
		if answer["kind"] != "answer" || answer["author_id"] != cody.String() || answer["conversation_id"] != channel ||
			answer["root_message_id"] != root || answer["body"] != "**Cody** replied:\n> Yes, deployed at 14:00." {
			t.Fatalf("the answer: %v", answer)
		}
		var relayAuthor string
		if err := database.Pool().QueryRowContext(ctx, "SELECT author_id FROM chat_messages WHERE id = $1 "+
			"AND thread_root_id = $2", answer["message_id"], root).Scan(&relayAuthor); err != nil || relayAuthor != bot.String() {
			t.Fatalf("the relay message: %s %v", relayAuthor, err)
		}
		if n := count("SELECT COUNT(*) FROM agent_inputs WHERE conversation_id = $1 AND author_id = $2 "+
			"AND acked_at IS NULL", codyDm, cody); n != 0 {
			t.Fatalf("the DM left %d inputs", n)
		}

		// Ann never answers: after 24 hours the relay closes, the thread stops waiting, and a note says so.
		must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": channel, "root_message_id": root, "status": "waiting", "driver_user_id": owner,
			"waiting_for_user_id": ann}))(204, "waiting for Ann")
		exec("UPDATE agent_relays SET expires_at = $1 WHERE target_user_id = $2", int64(timestamp.Now())-1, ann)
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		if n := count("SELECT COUNT(*) FROM agent_threads WHERE thread_key = $1 AND status = 'idle'", root); n != 1 {
			t.Fatalf("the thread still waits")
		}
		if n := count("SELECT COUNT(*) FROM chat_messages WHERE thread_root_id = $1 AND author_id = $2 "+
			"AND body LIKE 'No answer from **Ann** in 24 hours%'", root, bot); n != 1 {
			t.Fatalf("expiry notes: %d", n)
		}
		// A late reply of Ann is a plain DM to the agent again (an instruction from Ann), not a relay.
		must(c.call("POST", ws+"/chat/conversations/"+annDm+"/messages", annToken,
			map[string]any{"body": "Sorry, late: project X.", "nonce": "ann-1"}))(200, "Ann's late reply")
		if n := count("SELECT COUNT(*) FROM agent_inputs WHERE conversation_id = $1 AND kind = 'instruction' "+
			"AND refused IS NULL AND author_id = $2", annDm, ann); n != 1 {
			t.Fatalf("Ann's late reply: %d", n)
		}

		// Only a reply in the thread of the relayed message goes back, once; nothing else of Ann's DM with the agent
		// ever reaches the askers' threads (a relay once took every DM message of its target for 24 hours).
		exec("INSERT INTO agent_approval_modes (workspace_id, user_id, mode, updated_at) VALUES ($1, $2, 'risky_only', $3)",
			workspace, bob, timestamp.Now())
		must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": channel, "root_message_id": root, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil}))(204, "running again")
		relayed := func(sent map[string]any) string {
			t.Helper()
			if sent["status"] != "ok" {
				t.Fatalf("send: %v", sent)
			}
			return sent["result"].(map[string]any)["message_id"].(string)
		}
		fromDavid := relayed(send(token, root, "Ann", "Is the report done?", true))
		fromBob := relayed(send(bobSession, bobRoot, "Ann", "Lunch on Friday?", false))
		if n := count("SELECT COUNT(*) FROM chat_messages WHERE id = $1 AND body LIKE '%Reply in this thread to "+
			"answer Bob (mention me in it to ask me instead); other messages go to me as usual._'", fromBob); n != 1 {
			t.Fatalf("Bob's relayed message lacks the thread note")
		}
		post := func(text string, thread *string) string {
			t.Helper()
			payload := map[string]any{"body": text, "nonce": id.New().String()}
			if thread != nil {
				payload["thread_root_id"] = *thread
			}
			return must(c.call("POST", ws+"/chat/conversations/"+annDm+"/messages", annToken,
				payload))(200, "Ann: "+text)["result"].(map[string]any)["id"].(string)
		}
		poll := func() {
			for range 3 {
				must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
			}
		}
		inOrigin := func(text string) int64 {
			t.Helper()
			return count("SELECT COUNT(*) FROM chat_messages WHERE conversation_id = $1 AND body LIKE $2", channel,
				"%"+text+"%")
		}
		normal := func(message string) {
			t.Helper()
			if n := count("SELECT COUNT(*) FROM agent_inputs WHERE message_id = $1 AND refused IS NULL "+
				"AND agent_user_id IS NULL", message); n != 1 {
				t.Fatalf("message %s is not a plain input of the agent", message)
			}
		}
		// A top-level message is Ann's own message to the agent: an input as usual, never relayed (the leak).
		private := post("Please book my dentist for Tuesday.", nil)
		poll()
		normal(private)
		if n := inOrigin("dentist"); n != 0 {
			t.Fatalf("Ann's private message leaked into the askers' channel %d times", n)
		}
		if n := count("SELECT COUNT(*) FROM agent_relays WHERE target_user_id = $1 AND closed_at IS NULL", ann); n != 2 {
			t.Fatalf("open relays after a top-level message: %d", n)
		}
		// Each thread goes back to its own asker, once.
		post("Friday works.", &fromBob)
		post("Yes, sent at noon.", &fromDavid)
		poll()
		if n := count("SELECT COUNT(*) FROM chat_messages WHERE conversation_id = $1 AND thread_root_id = $2 "+
			"AND body = '**Ann** replied:\n> Friday works.'", channel, bobRoot); n != 1 {
			t.Fatalf("Bob's answer in Bob's thread: %d", n)
		}
		if n := count("SELECT COUNT(*) FROM chat_messages WHERE conversation_id = $1 AND thread_root_id = $2 "+
			"AND body = '**Ann** replied:\n> Yes, sent at noon.'", channel, root); n != 1 {
			t.Fatalf("David's answer in David's thread: %d", n)
		}
		if inOrigin("Friday works") != 1 || inOrigin("sent at noon") != 1 {
			t.Fatalf("an answer went to the wrong thread")
		}
		// An answered relay is closed: a second reply in its thread stays with the agent.
		again := post("And the slides too.", &fromDavid)
		poll()
		normal(again)
		if n := inOrigin("slides"); n != 0 {
			t.Fatalf("a closed relay took a second reply")
		}
		// A relay that has an answer (answered_at) or has expired takes nothing, even while not yet closed.
		answeredRelay := relayed(send(token, root, "Ann", "Budget?", false))
		exec("UPDATE agent_relays SET answered_at = $1 WHERE sent_message_id = $2", timestamp.Now(), answeredRelay)
		expiredRelay := relayed(send(token, root, "Ann", "Deadline?", false))
		exec("UPDATE agent_relays SET expires_at = $1 WHERE sent_message_id = $2", int64(timestamp.Now())-1, expiredRelay)
		late := post("Budget is 10k.", &answeredRelay)
		later := post("Deadline is May.", &expiredRelay)
		poll()
		normal(late)
		normal(later)
		if inOrigin("10k") != 0 || inOrigin("May.") != 0 {
			t.Fatalf("an answered or expired relay took a reply")
		}
		// David himself: from the channel thread, the text goes into his private DM with the agent, unasked.
		toDriver := send(token, root, "@David", "Your mailbox: 2 unread.", true)
		toDriverResult, _ := toDriver["result"].(map[string]any)
		if toDriver["status"] != "ok" || toDriverResult["kind"] != "driver" || inOrigin("2 unread") != 0 ||
			count("SELECT COUNT(*) FROM chat_messages WHERE conversation_id = $1 AND body = 'Your mailbox: 2 unread.'",
				toDriverResult["conversation_id"]) != 1 {
			t.Fatalf("to the driver: %v", toDriver)
		}
	})
}

func TestMessagesToPeopleAndToAgentsHaveTheirOwnRules(t *testing.T) {
	workspace := id.New()
	person, toAgent := agent.MessagePolicy(workspace, false), agent.MessagePolicy(workspace, true)
	if person.RuleKey == toAgent.RuleKey || person.Risky != "" || toAgent.Risky != "" {
		t.Fatalf("policies: %+v %+v", person, toAgent)
	}
}
