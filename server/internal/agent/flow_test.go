package agent_test

// The sidecar's internal API end to end over HTTP: secret, inputs, threads, agent sessions and their scope, bot
// messages and cards, credentials, people and the team instructions.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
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

const secret = "0123456789abcdef0123456789abcdef-test"

var appKey = [32]byte{7}

type client struct {
	t      *testing.T
	server *httptest.Server
}

func (c client) call(method, path, token string, body any) (int, map[string]any) {
	c.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	request, _ := http.NewRequest(method, c.server.URL+path, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		c.t.Fatal(err)
	}
	defer response.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(response.Body).Decode(&out)
	return response.StatusCode, out
}

func TestTheSidecarAPI(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s7_agent_", func(t *testing.T, database *db.Database) {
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
		ownerToken := testdb.Session(t, database, owner)
		ws := "/api/v1/workspaces/" + workspace.String()

		// The secret.
		if status, body := c.call("GET", "/api/internal/agent/inputs", "wrong", nil); status != 401 ||
			body["code"] != "authentication_required" {
			t.Fatalf("wrong secret: %d %v", status, body)
		}
		// The first poll makes the bot and puts it into the workspace.
		status, body := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		if status != 200 || body["bot_name"] != agent.BotName || len(body["inputs"].([]any)) != 0 ||
			body["agent_sandbox"] != false || body["model"] != nil {
			t.Fatalf("inputs: %d %v", status, body)
		}
		bot := id.MustParse(body["bot_user_id"].(string))

		// The owner's DM with the bot, and one message in it, queued for the agent.
		status, body = c.call("POST", ws+"/chat/dms", ownerToken, map[string]any{"user_ids": []string{bot.String()}})
		if status != 200 && status != 201 {
			t.Fatalf("dm: %d %v", status, body)
		}
		dm := body["result"].(map[string]any)["id"].(string)
		status, body = c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
			map[string]any{"body": "Hello agent", "nonce": "n1"})
		if status != 200 && status != 201 {
			t.Fatalf("send: %d %v", status, body)
		}
		messageID := id.MustParse(body["result"].(map[string]any)["id"].(string))
		// The test calls the hook as SendMessage does, to control the transaction.
		tx, err := database.ImmediateTransaction(ctx)
		if err != nil {
			t.Fatal(err)
		}
		dmID := id.MustParse(dm)
		record := chat.MessageRecord{ID: messageID, ConversationID: dmID, AuthorID: owner, Body: "Hello agent",
			CreatedAt: timestamp.Now()}
		if err := agent.RecordInput(ctx, tx, chat.AgentInput{WorkspaceID: workspace, ConversationID: dmID, IsDm: true,
			Message: &record, TypedByPerson: true}); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		status, body = c.call("GET", "/api/internal/agent/inputs", secret, nil)
		inputs := body["inputs"].([]any)
		if status != 200 || len(inputs) != 1 {
			t.Fatalf("pending: %d %v", status, body)
		}
		input := inputs[0].(map[string]any)
		if input["kind"] != "instruction" || input["body"] != "Hello agent" || input["thread_key"] != dm ||
			input["root_message_id"] != nil || input["conversation_kind"] != "dm" ||
			input["conversation_members"] != float64(2) || input["answer_level"] != "normal" || input["agent"] != nil {
			t.Fatalf("input: %v", input)
		}

		// The run: the thread runs, driven by the owner; a session for them.
		status, _ = c.call("PUT", "/api/internal/agent/threads/"+dm, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": dm, "root_message_id": nil, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil})
		if status != 204 {
			t.Fatalf("thread: %d", status)
		}
		if status, _ = c.call("POST", "/api/internal/agent/inputs/"+messageID.String()+"/ack", secret, nil); status != 204 {
			t.Fatalf("ack: %d", status)
		}
		// Fork (read receipts): the agent took the message, so in the DM it shows as seen by the agent.
		var seen *string
		if err := database.Pool().QueryRowContext(ctx, "SELECT seen_message_id FROM chat_members "+
			"WHERE conversation_id = $1 AND user_id = $2", dmID, bot).Scan(&seen); err != nil || seen == nil ||
			*seen != messageID.String() {
			t.Fatalf("agent seen position after the ack: %v %v", seen, err)
		}
		stranger := testdb.User(t, database, "stranger@example.com")
		if status, body = c.call("POST", "/api/internal/agent/sessions", secret,
			map[string]any{"user_id": stranger, "workspace_id": workspace}); status != 403 ||
			body["code"] != "agent_session_refused" {
			t.Fatalf("a stranger's session: %d %v", status, body)
		}
		status, body = c.call("POST", "/api/internal/agent/sessions", secret,
			map[string]any{"user_id": owner, "workspace_id": workspace, "thread_key": dm})
		if status != 200 || body["dry_run"] != false || !strings.HasPrefix(body["token"].(string), "orbit-agent.") {
			t.Fatalf("session: %d %v", status, body)
		}
		agentToken := body["token"].(string)
		// Fork: the agent's thread of a huddle (huddles/voice_turns.go) gets a session whose writes Orbit refuses.
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO huddle_voice_turns (id, workspace_id, huddle_id, "+
			"thread_key, reason, status, created_at, updated_at) VALUES ($1, $2, $3, $4, 'asked', 'running', 1, 1)",
			id.New(), workspace, id.New(), dm); err != nil {
			t.Fatal(err)
		}
		if status, body = c.call("POST", "/api/internal/agent/sessions", secret,
			map[string]any{"user_id": owner, "workspace_id": workspace, "thread_key": dm}); status != 200 || body["dry_run"] != true {
			t.Fatalf("a huddle thread's session: %d %v", status, body)
		}
		if _, err := database.Pool().ExecContext(ctx, "DELETE FROM huddle_voice_turns WHERE thread_key = $1", dm); err != nil {
			t.Fatal(err)
		}
		// The scope: chat reads pass, the agent's own settings do not.
		if status, body = c.call("GET", ws+"/chat/conversations", agentToken, nil); status != 200 {
			t.Fatalf("agent chat read: %d %v", status, body)
		}
		if status, body = c.call("GET", ws+"/agent", agentToken, nil); status != 403 || body["code"] != "agent_scope" {
			t.Fatalf("agent settings: %d %v", status, body)
		}
		request, _ := http.NewRequest("GET", server.URL+ws+"/chat/conversations", nil)
		request.Header.Set("Cookie", "__Host-orbit_session="+agentToken)
		response, _ := http.DefaultClient.Do(request)
		response.Body.Close()
		if response.StatusCode != 401 {
			t.Fatalf("an agent token in a cookie: %d", response.StatusCode)
		}

		// The pushes of the bot's messages: the placeholder and its progress edits notify nobody, the answer once.
		var pushed []chat.MessageRecord
		var pushedMu sync.Mutex
		defaultPush := chat.PushChatMessage
		chat.PushChatMessage = func(_ *db.Database, message *chat.MessageRecord) {
			if message.AuthorID == bot {
				pushedMu.Lock()
				pushed = append(pushed, *message)
				pushedMu.Unlock()
			}
		}
		t.Cleanup(func() { chat.PushChatMessage = defaultPush })
		pushes := func() []chat.MessageRecord {
			pushedMu.Lock()
			defer pushedMu.Unlock()
			return slices.Clone(pushed)
		}

		// The bot answers, then edits its answer with a card.
		status, body = c.call("POST", "/api/internal/agent/messages", secret, map[string]any{"workspace_id": workspace,
			"conversation_id": dm, "root_message_id": nil, "body": "Working on it", "nonce": "agent:" + messageID.String(),
			"silent": true})
		if status != 200 {
			t.Fatalf("post: %d %v", status, body)
		}
		answer := body["id"].(string)
		if status, body = c.call("PATCH", "/api/internal/agent/messages/"+answer, secret, map[string]any{
			"workspace_id": workspace, "body": "Working on it: step 2"}); status != 204 {
			t.Fatalf("progress edit: %d %v", status, body)
		}
		if got := pushes(); len(got) != 0 {
			t.Fatalf("the placeholder or a progress edit pushed: %+v", got)
		}
		card := []any{map[string]any{"type": "ui", "version": 1, "title": "Result", "spec": map[string]any{
			"root": "card", "elements": map[string]any{"card": map[string]any{"type": "Card",
				"props": map[string]any{"title": "Done"}, "children": []any{"text", "go"}},
				"text": map[string]any{"type": "Text", "props": map[string]any{"text": "All good"}},
				"go": map[string]any{"type": "Button", "props": map[string]any{"label": "Go", "action": "reply",
					"params": map[string]any{"step": 2}}}}}}}
		if status, body = c.call("PATCH", "/api/internal/agent/messages/"+answer, secret, map[string]any{
			"workspace_id": workspace, "body": "Done", "blocks": card, "notify": true}); status != 204 {
			t.Fatalf("edit: %d %v", status, body)
		}
		if got := pushes(); len(got) != 1 || got[0].ID.String() != answer || got[0].Body != "Done" {
			t.Fatalf("the answer's push: %+v", got)
		}
		var blocks string
		if err := database.Pool().QueryRow("SELECT blocks FROM chat_messages WHERE id = $1", answer).Scan(&blocks); err != nil ||
			!strings.Contains(blocks, `"block_id":"ui0"`) {
			t.Fatalf("stored card: %q %v", blocks, err)
		}
		bad := []any{map[string]any{"type": "ui", "version": 2, "title": "x", "spec": map[string]any{}}}
		if status, body = c.call("PATCH", "/api/internal/agent/messages/"+answer, secret, map[string]any{
			"workspace_id": workspace, "body": "Done", "blocks": bad}); status != 422 || body["code"] != "agent_card_invalid" {
			t.Fatalf("bad card: %d %v", status, body)
		}

		// A click on the card is the agent's next input; the clicker sees it as sent.
		chat.AgentCardOwner = agent.CardOwner
		chat.AgentCardThreadKey = agent.AgentThreadKey
		answerID := id.MustParse(answer)
		if queued, err := store.QueueAgentAction(ctx, workspace, owner, answerID, "ui0", "text", nil); queued || err == nil {
			t.Fatalf("a click on text: %v %v", queued, err)
		}
		if queued, err := store.QueueAgentAction(ctx, workspace, owner, answerID, "ui0", "go", nil); !queued || err != nil {
			t.Fatalf("click: %v %v", queued, err)
		}
		_, body = c.call("GET", "/api/internal/agent/inputs", secret, nil)
		inputs = body["inputs"].([]any)
		if len(inputs) != 1 || inputs[0].(map[string]any)["kind"] != "action" ||
			inputs[0].(map[string]any)["action"].(map[string]any)["label"] != "Go" ||
			inputs[0].(map[string]any)["thread_key"] != dm {
			t.Fatalf("action input: %v", body)
		}
		if sent, err := store.SentAgentActions(ctx, workspace, owner, answerID); err != nil || len(sent) != 1 ||
			sent[0].ElementID != "go" {
			t.Fatalf("sent: %v %v", sent, err)
		}

		// Memory: the agent notes in the team memory as its driver; people read it; an agent never names another.
		for i, line := range []string{"Ada likes tea", "Deploys run on Fridays", "The office is in Bern"} {
			status, body = c.call("POST", ws+"/agent-memory/team", agentToken, map[string]any{"body": line,
				"source": map[string]any{"conversation_id": dm, "root_message_id": nil}})
			if status != 200 || body["position"] != float64(i) {
				t.Fatalf("note %d: %d %v", i, status, body)
			}
			if i == 1 {
				due := body["due"].(map[string]any)
				if due["lo"] != float64(0) || due["hi"] != float64(1) || len(due["halves"].([]any)) != 2 {
					t.Fatalf("due: %v", due)
				}
				status, body = c.call("POST", ws+"/agent-memory/team/summaries", agentToken, map[string]any{
					"block": "0-1", "claim": due["claim"], "body": "Ada likes tea; deploys on Fridays"})
				if status != 200 || body["saved"] != true {
					t.Fatalf("summary: %d %v", status, body)
				}
			}
		}
		if status, body = c.call("GET", ws+"/agent-memory/team/wake?bytes=110", agentToken, nil); status != 200 ||
			body["total"] != float64(3) || !strings.Contains(body["text"].(string), "#0-1 Ada likes tea; deploys on Fridays") {
			t.Fatalf("wake: %d %v", status, body)
		}
		if status, body = c.call("GET", ws+"/agent-memory/team?query=TEA", ownerToken, nil); status != 200 ||
			len(body["items"].([]any)) != 1 || body["can_delete"] != true {
			t.Fatalf("list: %d %v", status, body)
		}
		if status, body = c.call("GET", ws+"/agent-memory/team?agent="+owner.String(), agentToken, nil); status != 403 ||
			body["code"] != "agent_memory_other_agent" {
			t.Fatalf("other agent: %d %v", status, body)
		}
		if status, _ = c.call("DELETE", ws+"/agent-memory/team/memories/0", agentToken, nil); status != 403 {
			t.Fatalf("an agent deletes memory: %d", status)
		}
		if status, _ = c.call("DELETE", ws+"/agent-memory/team/memories/0", ownerToken, nil); status != 204 {
			t.Fatalf("owner deletes memory: %d", status)
		}
		if status, body = c.call("GET", ws+"/agent-memory/team/summaries/0-1", ownerToken, nil); status != 200 ||
			body["lines"].([]any)[0].(map[string]any)["body"] != "(deleted)" {
			t.Fatalf("zoom: %d %v", status, body)
		}

		// Credentials, sealed with the app key.
		path := "/api/internal/agent/credentials/" + owner.String()
		if status, _ = c.call("PUT", path, secret, map[string]any{"credential": map[string]any{"access": "a"},
			"account_id": "acct"}); status != 204 {
			t.Fatalf("write credential: %d", status)
		}
		if status, body = c.call("GET", path, secret, nil); status != 200 ||
			body["credential"].(map[string]any)["access"] != "a" {
			t.Fatalf("read credential: %d %v", status, body)
		}
		if status, body = c.call("GET", "/api/v1/agent", ownerToken, nil); status != 200 || body["enabled"] != true ||
			body["online"] != false || body["chatgpt"].(map[string]any)["account_id"] != "acct" {
			t.Fatalf("status: %d %v", status, body)
		}
		if status, _ = c.call("POST", path+"/invalid", secret, nil); status != 204 {
			t.Fatalf("invalidate: %d", status)
		}
		if status, body = c.call("GET", path, secret, nil); status != 200 || body["credential"] != nil {
			t.Fatalf("invalid credential: %d %v", status, body)
		}

		// People, and the team instructions (owners write, members read).
		if status, body = c.call("GET", "/api/internal/agent/workspaces/"+workspace.String()+"/people", secret, nil); status != 200 ||
			len(body["people"].([]any)) != 2 {
			t.Fatalf("people: %d %v", status, body)
		}
		if status, body = c.call("PUT", ws+"/agent", ownerToken, map[string]any{"instructions": " Be brief. "}); status != 200 ||
			body["instructions"] != "Be brief." || body["can_edit"] != true {
			t.Fatalf("team: %d %v", status, body)
		}
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspace, member, "member")
		memberToken := testdb.Session(t, database, member)
		if status, body = c.call("PUT", ws+"/agent", memberToken, map[string]any{"instructions": "x"}); status != 403 {
			t.Fatalf("member team write: %d %v", status, body)
		}
		if status, body = c.call("GET", ws+"/agent", memberToken, nil); status != 200 || body["can_edit"] != false {
			t.Fatalf("member team read: %d %v", status, body)
		}
	})
}
