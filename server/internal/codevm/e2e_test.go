package codevm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const sidecarSecret = "0123456789abcdef0123456789abcdef-code"

// The whole path with fakes for exe.dev and GitHub: an agent session of the driver calls code_task through the HTTP
// stack (scope layer, agent route), the driver approves the card, the same call starts the task and posts its card
// as the agent, the loop runs it on the VM and opens the pull request, and the card shows it.
func TestCodeTaskFromAnAgentRunToAPullRequest(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		f.host.manifest = "STAT 1 1 1\nM 100644 " + b64("README.md") + " " + b64("hello world\n") + "\n"
		ctx := context.Background()
		key := [32]byte{1, 2, 3}
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		agents := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: sidecarSecret},
			Auth: auth, Chat: store, AppKey: &key, PublicOrigin: "https://orbit.test"})
		agent.Register(router, agents)
		code := New(Options{DB: database, Auth: auth, Identity: identity.NewStore(database), AppKey: &key,
			Github: f.s.github, Chat: chat.NewAgentChat(store), Agent: agents, Origin: "https://orbit-app.example.com",
			NewHost: f.s.newHost})
		code.now = f.s.now
		f.s = code
		Register(router, code)
		agents.SetCodeWorkspaces(code)
		defaultAnswer := chat.AnswerApproval
		chat.AnswerApproval = agent.AnswerApproval
		t.Cleanup(func() { chat.AnswerApproval = defaultAnswer })
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		call := func(method, path, token string, body any) (int, map[string]any) {
			t.Helper()
			encoded, _ := json.Marshal(body)
			request, _ := http.NewRequest(method, server.URL+path, bytes.NewReader(encoded))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+token)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var out map[string]any
			_ = json.NewDecoder(response.Body).Decode(&out)
			return response.StatusCode, out
		}
		must := func(want int) func(int, map[string]any) map[string]any {
			return func(status int, body map[string]any) map[string]any {
				t.Helper()
				if status != want {
					t.Fatalf("status %d (want %d): %v", status, want, body)
				}
				return body
			}
		}
		bot := testdb.User(t, database, "donna@example.com")
		f.exec("INSERT INTO agent_bot (id, user_id) VALUES (1, $1)", bot)
		testdb.Member(t, database, f.ws, bot, "member")
		memberToken := testdb.Session(t, database, f.member)
		ws := "/api/v1/workspaces/" + f.ws.String()
		must(200)(call("GET", "/api/internal/agent/inputs?wait=0", sidecarSecret, nil))
		channel := must(200)(call("POST", ws+"/chat/conversations", memberToken, map[string]any{"name": "dev",
			"kind": "public"}))["result"].(map[string]any)["id"].(string)
		root := must(200)(call("POST", ws+"/chat/conversations/"+channel+"/messages", memberToken,
			map[string]any{"body": "please fix the greeting", "nonce": id.New().String()}))["result"].(map[string]any)["id"].(string)
		threadKey := agent.AgentThreadKey(nil, id.MustParse(root))
		must(204)(call("PUT", "/api/internal/agent/threads/"+threadKey.String(), sidecarSecret, map[string]any{
			"workspace_id": f.ws, "conversation_id": channel, "root_message_id": root, "status": "running",
			"driver_user_id": f.member, "waiting_for_user_id": nil}))
		token := must(200)(call("POST", "/api/internal/agent/sessions", sidecarSecret, map[string]any{"user_id": f.member,
			"workspace_id": f.ws, "thread_key": threadKey}))["token"].(string)
		tool := func(name string, arguments map[string]any) map[string]any {
			return must(200)(call("POST", ws+"/agent-tools/code", token, map[string]any{"tool": name,
				"arguments": arguments, "conversation_id": channel, "root_message_id": root}))
		}
		// The agent lists the projects with a code workspace: the member sees App, not the private project.
		listed := tool("code_task_status", map[string]any{})["result"].(map[string]any)["projects_with_code_workspace"].([]any)
		if len(listed) != 1 || listed[0].(map[string]any)["project_id"] != f.project.String() {
			t.Fatalf("projects %v", listed)
		}
		// The private project is "not available", before any question.
		if refused := tool("code_task", map[string]any{"project_id": f.private.String(), "brief": "x"}); refused["status"] != "refused" {
			t.Fatalf("private project: %v", refused)
		}
		args := map[string]any{"project_id": f.project.String(), "brief": "Fix the greeting\n\nSay hello world."}
		asked := tool("code_task", args)
		if asked["status"] != "approval_required" || !strings.Contains(asked["action"].(string), "acme/app") ||
			asked["risky"] == nil {
			t.Fatalf("question %v", asked)
		}
		var tasks int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM code_tasks").Scan(&tasks); err != nil || tasks != 0 {
			t.Fatalf("%d tasks before the yes", tasks)
		}
		approval := asked["approval_id"].(string)
		must(200)(call("POST", "/api/internal/agent/messages", sidecarSecret, map[string]any{"workspace_id": f.ws,
			"conversation_id": channel, "root_message_id": root, "nonce": "approve:" + approval,
			"body": "<@" + f.member.String() + "> I need your approval to start this code task."}))
		// Another member cannot answer it.
		ownerToken := testdb.Session(t, database, f.owner)
		must(404)(call("POST", ws+"/agent/approvals/"+approval+"/answer", ownerToken, map[string]any{"answer": "allow"}))
		must(200)(call("POST", ws+"/agent/approvals/"+approval+"/answer", memberToken, map[string]any{"answer": "allow"}))
		started := tool("code_task", args)
		if started["status"] != "ok" {
			t.Fatalf("start %v", started)
		}
		taskID := started["result"].(map[string]any)["task_id"].(string)
		row := f.rounds(taskID, 20)
		if row.Status != Done || row.PullURL == nil || row.Message == nil {
			t.Fatalf("task %s %v card %v", row.Status, row.Error, row.Message)
		}
		// The card is the agent's message in the thread, and shows the pull request.
		var author, body string
		if err := database.Pool().QueryRowContext(ctx, "SELECT author_id, body FROM chat_messages WHERE id = $1",
			*row.Message).Scan(&author, &body); err != nil {
			t.Fatal(err)
		}
		if author != bot.String() || !strings.Contains(body, "https://github.com/acme/app/pull/7") {
			t.Fatalf("card by %s: %s", author, body)
		}
		status := tool("code_task_status", map[string]any{"task_id": taskID})["result"].(map[string]any)
		if status["status"] != "done" || status["pull_url"] != "https://github.com/acme/app/pull/7" {
			t.Fatalf("status %v", status)
		}
		// The agent session cannot turn the code workspace off (people only).
		must(403)(call("PUT", ws+"/projects/"+f.project.String()+"/code-workspace", token, map[string]any{"enabled": false}))
	})
}
