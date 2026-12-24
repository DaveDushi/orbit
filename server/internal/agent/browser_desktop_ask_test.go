package agent_test

// The desktop app's questions (0.1.31) are approval cards in the chat, as the cloud browser's: every kind offers
// "Always allow" (JavaScript as risky), the rule matches the same kind's later steps on the site (another file, another
// step), and the call after the yes carries the question's key to the desktop (David, 2026-12-24: one question per
// uploaded image, Allow / Deny only, timed out after 100 s).

import (
	"encoding/json"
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
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestDesktopQuestionsAreApprovalCardsWithAlwaysAllow(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agent_browser_ask_", func(t *testing.T, database *db.Database) {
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
		ownerToken := testdb.Session(t, database, owner)
		ws := "/api/v1/workspaces/" + workspace.String()
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		ops := must(c.call("POST", ws+"/chat/conversations", ownerToken, map[string]any{"name": "ops", "kind": "public"}))(200,
			"channel")["result"].(map[string]any)["id"].(string)
		root := must(c.call("POST", ws+"/chat/conversations/"+ops+"/messages", ownerToken,
			map[string]any{"body": "update the covers", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
		key := agent.AgentThreadKey(nil, id.MustParse(root))
		must(c.call("PUT", "/api/internal/agent/threads/"+key.String(), secret, map[string]any{"workspace_id": workspace,
			"conversation_id": ops, "root_message_id": root, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil}))(204, "thread")
		token := must(c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": owner,
			"workspace_id": workspace, "thread_key": key}))(200, "session")["token"].(string)
		must(c.call("POST", "/api/v1/agent-browser/presence", ownerToken, nil))(204, "presence")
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
		// call: the agent's step in run; the fake desktop answers each command it gets in turn
		call := func(run, tool string, arguments map[string]any, answers ...func(command map[string]any) map[string]any) map[string]any {
			t.Helper()
			done := make(chan map[string]any, 1)
			go func() {
				_, body := c.call("POST", ws+"/agent-tools/browser", token, map[string]any{"tool": tool, "arguments": arguments,
					"conversation_id": ops, "root_message_id": root, "label": "Step", "run_id": run})
				done <- body
			}()
			for _, answer := range answers {
				command := next()
				if command["chat"] != true {
					t.Fatalf("the desktop asks in the bar: %v", command)
				}
				must(c.call("POST", "/api/v1/agent-browser/results/"+command["id"].(string), ownerToken, answer(command)))(204, "result")
			}
			select {
			case body := <-done:
				return body
			case <-time.After(5 * time.Second):
				t.Fatal("no answer")
				return nil
			}
		}
		ask := func(kind, host, name, key string) func(map[string]any) map[string]any {
			return func(map[string]any) map[string]any {
				return map[string]any{"status": "ask", "ask": map[string]any{"kind": kind, "host": host, "name": name, "key": key}}
			}
		}
		// ok: the desktop ran the step, which the call allowed with approved (the yes's key)
		ok := func(approved string) func(map[string]any) map[string]any {
			return func(command map[string]any) map[string]any {
				if command["approved"] != approved {
					t.Fatalf("approved %q, want %q: %v", command["approved"], approved, command)
				}
				return map[string]any{"status": "ok", "url": "https://etm.example/style/221", "title": "Style"}
			}
		}
		answer := func(approval, how string) {
			t.Helper()
			must(c.call("POST", "/api/internal/agent/messages", secret, map[string]any{"workspace_id": workspace,
				"conversation_id": ops, "root_message_id": root, "nonce": "approve:" + approval + ":always",
				"body": "<@" + owner.String() + "> I need your approval to use your Orbit browser:\n```\nx\n```\n" +
					"Reply **yes** in this thread within 30 minutes to allow it once."}))(200, "question")
			must(c.call("POST", ws+"/agent/approvals/"+approval+"/answer", ownerToken, map[string]any{"answer": how}))(200,
				"answer "+how)
		}
		card := func(got map[string]any, action, always string, risky bool) string {
			t.Helper()
			offer, _ := got["always_allow"].(string)
			if got["status"] != "approval_required" || got["action"] != action || !strings.Contains(offer, always) ||
				(got["risky"] != nil) != risky {
				t.Fatalf("card: %v", got)
			}
			return got["approval_id"].(string)
		}

		// The run on a new site: one card; Always allow saves the site and the agent's use of the browser, so the
		// next steps (another run too) carry them and the desktop asks nothing.
		approval := card(call("run-1", "browser_open", map[string]any{"url": "https://etm.example/style/221"},
			ask("site", "etm.example", "", "site:etm.example")), "Open etm.example", "opens etm.example", false)
		answer(approval, "always")
		if got := call("run-2", "browser_open", map[string]any{"url": "https://etm.example/style/221"},
			ask("site", "etm.example", "", "site:etm.example"), ok("site:etm.example")); got["status"] != "ok" {
			t.Fatalf("after Always allow: %v", got)
		}
		for i := range 5 {
			got := call("run-2", "browser_click", map[string]any{"ref": "e4"}, func(command map[string]any) map[string]any {
				allow, _ := command["allow"].([]any)
				if command["runs_allowed"] != true || len(allow) != 1 || allow[0] != "etm.example" {
					t.Fatalf("step %d: %v", i, command)
				}
				return ok("")(command)
			})
			if got["status"] != "ok" {
				t.Fatalf("step %d: %v", i, got)
			}
		}

		// Uploads: one card ("Always allow uploads to the site"); the next file on the site goes at once.
		approval = card(call("run-2", "browser_click", map[string]any{"ref": "e9"},
			ask("upload", "etm.example", "cover-fall.jpg", "upload:etm.example:cover-fall.jpg")),
			"Upload cover-fall.jpg to etm.example", "uploads files to etm.example", false)
		answer(approval, "always")
		for _, file := range []string{"cover-fall.jpg", "cover-spring.jpg", "cover-winter.jpg"} {
			key := "upload:etm.example:" + file
			if got := call("run-3", "browser_click", map[string]any{"ref": "e9"}, ask("upload", "etm.example", file, key),
				ok(key)); got["status"] != "ok" {
				t.Fatalf("upload %s: %v", file, got)
			}
		}
		// another site still asks
		card(call("run-3", "browser_click", map[string]any{"ref": "e9"},
			ask("upload", "shop.example", "a.jpg", "upload:shop.example:a.jpg")), "Upload a.jpg to shop.example",
			"uploads files to shop.example", false)

		// JavaScript: risky, with Always allow; the rule reaches the desktop as an eval site.
		approval = card(call("run-3", "browser_eval", map[string]any{"code": "document.title"},
			ask("eval", "etm.example", "document.title", "eval:etm.example:1")),
			"Run this JavaScript on etm.example:\ndocument.title", "runs JavaScript on etm.example", true)
		answer(approval, "always")
		got := call("run-4", "browser_eval", map[string]any{"code": "document.title"}, func(command map[string]any) map[string]any {
			if sites, _ := command["eval_sites"].([]any); len(sites) != 1 || sites[0] != "etm.example" {
				t.Fatalf("eval sites: %v", command)
			}
			return ok("")(command)
		})
		if got["status"] != "ok" {
			t.Fatalf("eval: %v", got)
		}

		// Reading a download: Always allow too.
		approval = card(call("run-4", "browser_downloads", map[string]any{"read": "r.pdf"},
			ask("read", "", "r.pdf", "read:r.pdf")), "Read the download r.pdf", "reads your downloads", false)
		answer(approval, "always")
		if got := call("run-5", "browser_downloads", map[string]any{"read": "s.pdf"}, ask("read", "", "s.pdf", "read:s.pdf"),
			ok("read:s.pdf")); got["status"] != "ok" {
			t.Fatalf("read: %v", got)
		}

		// Never ask: the command says so (the desktop asks nothing) and a card would pass at once.
		must(c.call("PUT", ws+"/agent/approvals/never-ask", ownerToken, map[string]any{"agent": "default", "on": true}))(200, "never ask")
		if got := call("run-6", "browser_click", map[string]any{"ref": "e9"}, func(command map[string]any) map[string]any {
			if command["never_ask"] != true {
				t.Fatalf("never ask: %v", command)
			}
			return ask("upload", "new.example", "x.jpg", "upload:new.example:x.jpg")(command)
		}, ok("upload:new.example:x.jpg")); got["status"] != "ok" {
			t.Fatalf("never ask: %v", got)
		}

		// A question the server does not know, or without its site, is a failed step (no card).
		for _, bad := range []map[string]any{{"kind": "pay", "host": "etm.example", "key": "pay"},
			{"kind": "upload", "host": "", "key": "upload::x"}} {
			got := call("run-7", "browser_click", map[string]any{"ref": "e1"}, func(map[string]any) map[string]any {
				return map[string]any{"status": "ask", "ask": bad}
			})
			if got["status"] != "failed" {
				t.Fatalf("%v: %v", bad, got)
			}
		}
	})
}
