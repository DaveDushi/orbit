package agent_test

// browser_save_oauth_client (oauth_capture.go): an owner's agent saves the Google client its browser read from the
// console; the secret is sealed and never in an answer, a log line or an audit row. Members cannot; an old desktop
// app is refused before any card; another site or a wrong shape saves nothing; texts for the agent hide secrets.

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const (
	googleClientID = "123456789012-" + "abcdefghijklmnopqrstuvwxyz012345" + ".apps.googleusercontent.com"
	googleSecret   = "GOCSPX" + "-AbCdEfGhIjKlMnOpQrStUvWxYz12"
)

func TestAgentSavesGoogleClientFromTheBrowser(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agent_oauth_capture_", func(t *testing.T, database *db.Database) {
		var logs bytes.Buffer
		defaultLogger := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		t.Cleanup(func() { slog.SetDefault(defaultLogger) })
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test"})
		agent.Register(router, service)
		defaultAnswer := chat.AnswerApproval
		chat.AnswerApproval = agent.AnswerApproval
		t.Cleanup(func() { chat.AnswerApproval = defaultAnswer })
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}
		answers := []string{}
		must := func(status int, body map[string]any) func(int, string) map[string]any {
			return func(want int, what string) map[string]any {
				t.Helper()
				if status != want {
					t.Fatalf("%s: %d %v", what, status, body)
				}
				encoded, _ := json.Marshal(body)
				answers = append(answers, string(encoded))
				return body
			}
		}
		owner := testdb.User(t, database, "david@example.com")
		member := testdb.User(t, database, "mo@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		testdb.Member(t, database, workspace, member, "member")
		ownerToken := testdb.Session(t, database, owner)
		memberToken := testdb.Session(t, database, member)
		ws := "/api/v1/workspaces/" + workspace.String()
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		ops := must(c.call("POST", ws+"/chat/conversations", ownerToken, map[string]any{"name": "ops", "kind": "public"}))(200,
			"channel")["result"].(map[string]any)["id"].(string)
		// a running thread of driver, and the agent's session for it
		thread := func(driver id.ID, token string) (string, string) {
			root := must(c.call("POST", ws+"/chat/conversations/"+ops+"/messages", token,
				map[string]any{"body": "set up Google Analytics", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
			key := agent.AgentThreadKey(nil, id.MustParse(root))
			must(c.call("PUT", "/api/internal/agent/threads/"+key.String(), secret, map[string]any{"workspace_id": workspace,
				"conversation_id": ops, "root_message_id": root, "status": "running", "driver_user_id": driver,
				"waiting_for_user_id": nil}))(204, "thread")
			session := must(c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": driver,
				"workspace_id": workspace, "thread_key": key}))(200, "session")["token"].(string)
			return root, session
		}
		root, agentToken := thread(owner, ownerToken)

		// Before: connect_card for Google Analytics gives the owner's agent the setup guide, with this server's
		// redirect URI and the scopes the Google connectors need.
		guide := must(c.call("POST", ws+"/agent-tools/connect-card", agentToken, map[string]any{"connector": "Google Analytics",
			"conversation_id": ops, "root_message_id": root}))(200, "connect card")
		detail, _ := guide["detail"].(string)
		if guide["status"] != "oauth_app_missing" || !strings.Contains(detail, "https://orbit.test/api/v1/agent-integrations/oauth/callback") ||
			!strings.Contains(detail, "https://www.googleapis.com/auth/analytics.readonly") ||
			!strings.Contains(detail, "yt-analytics.readonly") || !strings.Contains(detail, "browser_save_oauth_client") {
			t.Fatalf("guide: %v", guide)
		}

		hub := live.Of(database)
		tab := hub.Connect(workspace, owner, false, live.DefaultStatus())
		t.Cleanup(func() { hub.Disconnect(workspace, tab.ID, owner) })
		next := func() map[string]any {
			t.Helper()
			deadline := time.After(5 * time.Second)
			for {
				select {
				case frame := <-tab.Frames:
					var decoded struct {
						Topic string         `json:"topic"`
						Event map[string]any `json:"event"`
					}
					if err := json.Unmarshal([]byte(frame.Text), &decoded); err != nil {
						t.Fatalf("frame %s: %v", frame.Text, err)
					}
					if decoded.Topic == agent.BrowserTopic && decoded.Event["type"] == "command" {
						return decoded.Event
					}
				case <-deadline:
					t.Fatal("no command")
				}
			}
		}
		call := func(token, run, tool string, arguments map[string]any, desktop ...func(command map[string]any) map[string]any) map[string]any {
			t.Helper()
			done := make(chan map[string]any, 1)
			go func() {
				_, body := c.call("POST", ws+"/agent-tools/browser", token, map[string]any{"tool": tool, "arguments": arguments,
					"conversation_id": ops, "root_message_id": root, "label": "Step", "run_id": run})
				done <- body
			}()
			for _, answer := range desktop {
				command := next()
				must(c.call("POST", "/api/v1/agent-browser/results/"+command["id"].(string), ownerToken, answer(command)))(204, "result")
			}
			select {
			case body := <-done:
				encoded, _ := json.Marshal(body)
				answers = append(answers, string(encoded))
				return body
			case <-time.After(5 * time.Second):
				t.Fatal("no answer")
				return nil
			}
		}
		captured := func(address, clientID, clientSecret string) func(map[string]any) map[string]any {
			return func(command map[string]any) map[string]any {
				args := command["args"].(map[string]any)
				if command["tool"] != "browser_save_oauth_client" || args["provider"] != "google" ||
					args["secret_pattern"] == nil || args["client_id_pattern"] == nil {
					t.Fatalf("command: %v", command)
				}
				return map[string]any{"status": "ok", "url": address, "title": "Clients",
					"capture": map[string]any{"client_id": clientID, "client_secret": clientSecret}}
			}
		}
		save := map[string]any{"provider": "google"}
		saved := func() (string, []byte) {
			var clientID string
			var sealed []byte
			_ = database.Pool().QueryRow("SELECT client_id, sealed_client_secret FROM agent_oauth_apps WHERE workspace_id = $1 "+
				"AND app = 'google'", workspace).Scan(&clientID, &sealed)
			return clientID, sealed
		}

		// An unknown provider is refused by the check.
		if got := call(agentToken, "run-0", "browser_save_oauth_client", map[string]any{"provider": "hubspot"}); got["status"] != "refused" {
			t.Fatalf("unknown provider: %v", got)
		}
		// A desktop app older than 0.1.32 (its presence names no version): refused at once, no card, no command.
		must(c.call("POST", "/api/v1/agent-browser/presence", ownerToken, nil))(204, "presence")
		if got := call(agentToken, "run-1", "browser_save_oauth_client", save); got["status"] != "refused" ||
			!strings.Contains(got["detail"].(string), "0.1.32") {
			t.Fatalf("old desktop: %v", got)
		}
		must(c.call("POST", "/api/v1/agent-browser/presence", ownerToken, map[string]any{"app": "0.1.32"}))(204, "presence")

		// A member's agent: refused, nothing saved.
		memberRoot, memberAgent := thread(member, memberToken)
		_, body := c.call("POST", ws+"/agent-tools/browser", memberAgent, map[string]any{"tool": "browser_save_oauth_client",
			"arguments": save, "conversation_id": ops, "root_message_id": memberRoot, "label": "Step", "run_id": "m-1"})
		if body["status"] != "refused" || !strings.Contains(body["detail"].(string), "owner or admin") {
			t.Fatalf("member: %v", body)
		}

		// The owner's agent: one card first (risky, with Always allow), the browser not used yet.
		card := call(agentToken, "run-2", "browser_save_oauth_client", save)
		action, _ := card["action"].(string)
		offer, _ := card["always_allow"].(string)
		if card["status"] != "approval_required" || !strings.Contains(action, "Save the Google OAuth client") ||
			!strings.Contains(action, "console.cloud.google.com") || !strings.Contains(offer, "Google OAuth client") ||
			card["risky"] == nil {
			t.Fatalf("card: %v", card)
		}
		approval := card["approval_id"].(string)
		// another person cannot answer the owner's card
		if status, _ := c.call("POST", ws+"/agent/approvals/"+approval+"/answer", memberToken, map[string]any{"answer": "allow"}); status != 404 {
			t.Fatalf("member answered the owner's card: %d", status)
		}
		must(c.call("POST", "/api/internal/agent/messages", secret, map[string]any{"workspace_id": workspace,
			"conversation_id": ops, "root_message_id": root, "nonce": "approve:" + approval + ":always",
			"body": "<@" + owner.String() + "> I need your approval to use your Orbit browser:\n```\nx\n```\n" +
				"Reply **yes** in this thread within 30 minutes to allow it once."}))(200, "question")
		must(c.call("POST", ws+"/agent/approvals/"+approval+"/answer", ownerToken, map[string]any{"answer": "allow"}))(200, "allow")

		// After the yes (a new run): the desktop reads the client from another site: refused, nothing saved.
		if got := call(agentToken, "run-3", "browser_save_oauth_client", save,
			captured("https://evil.example/clients", googleClientID, googleSecret)); got["status"] != "refused" {
			t.Fatalf("another site: %v", got)
		}
		// a client ID of the wrong shape: failed
		if got := call(agentToken, "run-3", "browser_save_oauth_client", save,
			captured("https://console.cloud.google.com/auth/clients", "abc.example.com", googleSecret)); got["status"] != "failed" {
			t.Fatalf("bad shape: %v", got)
		}
		if clientID, _ := saved(); clientID != "" {
			t.Fatalf("saved %q", clientID)
		}
		// the console's own page: saved and sealed; the agent gets only the client ID's ending
		got := call(agentToken, "run-3", "browser_save_oauth_client", save,
			captured("https://console.cloud.google.com/auth/clients?project=orbit-519210", googleClientID, googleSecret))
		text, _ := got["result"].(map[string]any)["text"].(string)
		if got["status"] != "ok" || !strings.Contains(text, "…012345") || !strings.Contains(text, "connect_card") {
			t.Fatalf("save: %v", got)
		}
		clientID, sealed := saved()
		if clientID != googleClientID || bytes.Contains(sealed, []byte(googleSecret)) {
			t.Fatalf("stored %q %q", clientID, sealed)
		}
		if opened, err := secretbox.DecryptSecret(&appKey, sealed); err != nil || opened != googleSecret {
			t.Fatalf("sealed secret: %q %v", opened, err)
		}
		// the yes was used: the next save asks again
		if again := call(agentToken, "run-4", "browser_save_oauth_client", save); again["status"] != "approval_required" {
			t.Fatalf("second save: %v", again)
		}

		// Any browser text for the agent hides a client secret (an outline, a downloaded client_secret.json).
		read := call(agentToken, "run-4", "browser_snapshot", map[string]any{}, func(map[string]any) map[string]any {
			return map[string]any{"status": "ok", "url": "https://console.cloud.google.com/auth/clients",
				"text": `- textbox "Client secret" value="` + googleSecret + `"`, "notes": []string{"Downloaded " + googleSecret}}
		})
		if encoded, _ := json.Marshal(read); read["status"] != "ok" || strings.Contains(string(encoded), "GOCSPX") ||
			!strings.Contains(string(encoded), "[client secret hidden]") {
			t.Fatalf("snapshot: %v", read)
		}

		// After: connect_card posts the normal Connect card (catalog), no guide.
		if after := must(c.call("POST", ws+"/agent-tools/connect-card", agentToken, map[string]any{"connector": "Google Analytics",
			"conversation_id": ops, "root_message_id": root}))(200, "connect card"); after["status"] != "catalog" {
			t.Fatalf("after save: %v", after)
		}

		// The audit: the save by the owner, through the agent's browser, without the secret.
		var metadata string
		if err := database.Pool().QueryRow("SELECT CAST(metadata_json AS TEXT) FROM audit_events WHERE workspace_id = $1 "+
			"AND action = 'agent_oauth_app.set'", workspace).Scan(&metadata); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(metadata, "agent_browser") || !strings.Contains(metadata, "012345") {
			t.Fatalf("audit: %s", metadata)
		}
		var leaked int64
		if err := database.Pool().QueryRow("SELECT COUNT(*) FROM audit_events WHERE CAST(metadata_json AS TEXT) LIKE $1",
			"%GOCSPX%").Scan(&leaked); err != nil || leaked != 0 {
			t.Fatalf("audit rows with the secret: %d %v", leaked, err)
		}
		for _, answer := range answers {
			if strings.Contains(answer, googleSecret) {
				t.Fatalf("an answer has the secret: %s", answer)
			}
		}
		if strings.Contains(logs.String(), "GOCSPX") {
			t.Fatalf("a log line has the secret:\n%s", logs.String())
		}
	})
}
