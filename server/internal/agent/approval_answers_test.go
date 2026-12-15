package agent_test

// The driver's answer on the agent's question goes on the question (chat/fork_approval.go): from a button or a typed
// reply, once, with the update every device gets.

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const questionTail = "\nReply **yes** in this thread within 30 minutes to allow it once. Any other answer does not allow it." +
	"\nThis is a risky action (deleting): it asks every time."

func TestApprovalAnswersGoOnTheQuestion(t *testing.T) {
	testdb.EachBackendNamed(t, "go_approval_answers_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		defaultAnswer := chat.AnswerApproval
		chat.AnswerApproval = agent.AnswerApproval
		t.Cleanup(func() { chat.AnswerApproval = defaultAnswer })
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
		other := testdb.User(t, database, "other@example.com")
		testdb.Member(t, database, workspace, other, "member")
		ownerToken := testdb.Session(t, database, owner)
		otherToken := testdb.Session(t, database, other)
		ws := "/api/v1/workspaces/" + workspace.String()
		_, body := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		bot := body["bot_user_id"].(string)
		status, body := c.call("POST", ws+"/chat/dms", ownerToken, map[string]any{"user_ids": []string{bot}})
		if status != 200 && status != 201 {
			t.Fatalf("dm: %d %v", status, body)
		}
		dm := body["result"].(map[string]any)["id"].(string)
		dmID := id.MustParse(dm)
		subject := agent.ApprovesDrive(workspace.String())

		// The agent asks (Approve, then its question with the nonce approve:<id>).
		ask := func(hash string) (string, string) {
			t.Helper()
			question, err := agent.Approve(ctx, database, subject, owner, dm, nil, "drive_trash", hash, nil)
			if err != nil || question.Granted {
				t.Fatalf("question: %v %v", question, err)
			}
			status, body := c.call("POST", "/api/internal/agent/messages", secret, map[string]any{
				"workspace_id": workspace, "conversation_id": dm, "root_message_id": nil, "nonce": "approve:" + question.ID,
				"body": "<@" + owner.String() + "> I need your approval to move a file to the Trash:\n```\nplan.pdf\n```" + questionTail})
			if status != 200 {
				t.Fatalf("question post: %d %v", status, body)
			}
			return question.ID, body["id"].(string)
		}
		granted := func(hash string) bool {
			t.Helper()
			approval, err := agent.Approve(ctx, database, subject, owner, dm, nil, "drive_trash", hash, nil)
			if err != nil {
				t.Fatal(err)
			}
			return approval.Granted
		}
		message := func(messageID string) map[string]any {
			t.Helper()
			status, body := c.call("GET", ws+"/chat/conversations/"+dm+"/messages", ownerToken, nil)
			if status != 200 {
				t.Fatalf("messages: %d %v", status, body)
			}
			for _, item := range body["items"].([]any) {
				if item.(map[string]any)["id"] == messageID {
					return item.(map[string]any)
				}
			}
			t.Fatalf("message %s not found", messageID)
			return nil
		}
		answerOf := func(messageID string) map[string]any {
			t.Helper()
			blocks, _ := message(messageID)["blocks"].([]any)
			for _, block := range blocks {
				if block.(map[string]any)["type"] == "agent_approval" {
					return block.(map[string]any)
				}
			}
			return nil
		}
		answer := func(token, approval, answer string) (int, map[string]any) {
			t.Helper()
			return c.call("POST", ws+"/agent/approvals/"+approval+"/answer", token, map[string]any{"answer": answer})
		}

		// A button: the reply "yes" in the thread, and the answer on the question, which loses its reply
		// instructions and starts with the answer (so the old iPhone app shows no buttons).
		first, firstMessage := ask("h1")
		if status, body := answer(otherToken, first, "allow"); status != 404 {
			t.Fatalf("someone else's button: %d %v", status, body)
		}
		if status, body := answer(ownerToken, first, "allow"); status != 200 {
			t.Fatalf("allow: %d %v", status, body)
		}
		block := answerOf(firstMessage)
		if block == nil || block["answer"] != "allowed" || block["approval_id"] != first || block["by_id"] != owner.String() ||
			block["by_name"] == nil {
			t.Fatalf("answer: %v", block)
		}
		text := message(firstMessage)["body"].(string)
		if !strings.HasPrefix(text, "✅ **Allowed once** by ") || strings.Contains(text, "Reply **yes**") ||
			!strings.Contains(text, "plan.pdf") || message(firstMessage)["nonce"] != "approve:"+first {
			t.Fatalf("body: %q", text)
		}
		if !granted("h1") {
			t.Fatal("the button's yes did not allow it")
		}
		// A second answer, from another device or a stale card, is refused, and changes nothing.
		for _, again := range []string{"allow", "deny", "always"} {
			if status, body := answer(ownerToken, first, again); status != 409 || body["code"] != "agent_approval_answered" {
				t.Fatalf("second %s: %d %v", again, status, body)
			}
		}
		if answerOf(firstMessage)["answer"] != "allowed" {
			t.Fatal("the second answer changed the first")
		}

		// A typed "yes" answers it too, in the reply's transaction, with the update for every device.
		second, secondMessage := ask("h2")
		sent, err := store.SendMessage(ctx, workspace, owner, chat.SendInput{ConversationID: dmID, Body: "yes please",
			Nonce: "typed-yes", TypedByPerson: true})
		if err != nil {
			t.Fatal(err)
		}
		updated := false
		for _, emitted := range sent.Events {
			if event, ok := emitted.Event.(chat.MessageUpdated); ok && event.Message.ID.String() == secondMessage {
				answered := chat.ApprovalOf(event.Message.Blocks)
				updated = answered != nil && answered.Answer == "allowed" && answered.ApprovalID == second
			}
		}
		if !updated {
			t.Fatalf("no message.updated with the answer: %+v", sent.Events)
		}
		if !granted("h2") {
			t.Fatal("the typed yes did not allow it")
		}
		if status, _ := answer(ownerToken, second, "allow"); status != 409 {
			t.Fatalf("a button after a typed yes: %d", status)
		}

		// A typed "no" denies it for good: a later "yes" does not allow it, and the agent asks again.
		third, thirdMessage := ask("h3")
		if status, _ := c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
			map[string]any{"body": "no", "nonce": "typed-no"}); status != 200 && status != 201 {
			t.Fatal("no")
		}
		if status, _ := c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
			map[string]any{"body": "yes", "nonce": "typed-yes-late"}); status != 200 && status != 201 {
			t.Fatal("late yes")
		}
		if block := answerOf(thirdMessage); block == nil || block["answer"] != "denied" ||
			!strings.HasPrefix(message(thirdMessage)["body"].(string), "🚫 **Denied** by ") {
			t.Fatalf("denied: %v", block)
		}
		if again, err := agent.Approve(ctx, database, subject, owner, dm, nil, "drive_trash", "h3", nil); err != nil ||
			again.Granted || again.ID == third {
			t.Fatalf("a yes after the no: %v %v", again, err)
		}

		// Always allow: the rule the question offered, and the answer.
		fourth, fourthMessage := ask("h4")
		if _, err := database.Pool().ExecContext(ctx, "UPDATE agent_drive_approvals SET rule_key = 'drive_trash', "+
			"rule_label = 'Moving files to the Trash' WHERE id = $1", fourth); err != nil {
			t.Fatal(err)
		}
		if status, body := answer(ownerToken, fourth, "always"); status != 200 {
			t.Fatalf("always: %d %v", status, body)
		}
		var rules int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_approval_rules WHERE user_id = $1 "+
			"AND rule_key = 'drive_trash'", owner).Scan(&rules); err != nil || rules != 1 {
			t.Fatalf("rule: %d %v", rules, err)
		}
		if block := answerOf(fourthMessage); block == nil || block["answer"] != "always" {
			t.Fatalf("always: %v", block)
		}

		// A question that stored no rule (asked before risky actions offered one) has no Always allow; an expired one
		// takes no answer.
		fifth, _ := ask("h5")
		if status, body := answer(ownerToken, fifth, "always"); status != 409 || body["code"] != "agent_approval_no_rule" {
			t.Fatalf("always on a question without a rule: %d %v", status, body)
		}
		if _, err := database.Pool().ExecContext(ctx, "UPDATE agent_drive_approvals SET expires_at = 1 WHERE id = $1",
			fifth); err != nil {
			t.Fatal(err)
		}
		if status, body := answer(ownerToken, fifth, "allow"); status != 410 || body["code"] != "agent_approval_expired" {
			t.Fatalf("expired: %d %v", status, body)
		}
		if status, _ := answer(ownerToken, id.New().String(), "allow"); status != 404 {
			t.Fatalf("unknown question: %d", status)
		}

		// Only Orbit writes the answer: an integration's or an agent's blocks cannot carry one.
		if _, err := chat.ParseAgentBlocks([]any{map[string]any{"type": "agent_approval", "approval_id": "x",
			"answer": "allowed", "at": 1}}); err == nil {
			t.Fatal("the agent sent an answer")
		}
	})
}
