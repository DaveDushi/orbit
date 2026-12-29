package agent_test

// "Let agents read this site's data responses" is on by default (David, 2026-12-29): a site the driver turned off, or
// every site while the global switch is off, asks with an approval card in the chat, never "go to Settings". The fake
// desktop answers as desktop 0.1.31 does: a site that is not in the command's data list is refused with its text.

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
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

func TestBrowserDataIsOnByDefaultAndAsksWhenOff(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agent_browser_data_", func(t *testing.T, database *db.Database) {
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

		// desktop: the fake app on site (the agent tab's): refused unless data covers it, then the page's data
		desktop := func(site string) func(map[string]any) map[string]any {
			return func(command map[string]any) map[string]any {
				data, _ := command["data"].([]any)
				// a rule covers its subdomains (the desktop's listed)
				if !slices.ContainsFunc(data, func(rule any) bool { return site == rule || strings.HasSuffix(site, "."+rule.(string)) }) {
					return map[string]any{"status": "refused", "detail": "The driver has not let agents read " + site +
						"'s data: they turn on \"Let agents read this site's data responses\" for it in Settings → " +
						"Agentic → You → Your Orbit browser. Meanwhile use browser_extract_table or browser_extract."}
				}
				return map[string]any{"status": "ok", "url": "https://" + site + "/orders", "title": "Orders",
					"text": "GET https://" + site + "/api/orders?page=2&access_token=abc123 → 200 application/json\n" +
						`{"orders": [{"id": 5678901234567, "total": "12.50"}], "csrfToken": "zz9", "card": "4111 1111 1111 1111"}` +
						"\nAuthorization: Bearer abcdefghijklmnop"}
			}
		}
		requests := func(run string, answers ...func(map[string]any) map[string]any) map[string]any {
			t.Helper()
			return call(run, "browser_network_requests", map[string]any{}, answers...)
		}
		noSettings := func(got map[string]any) {
			t.Helper()
			if text, _ := json.Marshal(got); strings.Contains(string(text), "Settings") {
				t.Fatalf("the agent is sent to Settings: %v", got)
			}
		}

		// On by default: no card; the server sends the step again with the site, and secrets never reach the agent.
		got := requests("run-1", desktop("admin.shopify.com"), desktop("admin.shopify.com"))
		text, _ := got["result"].(map[string]any)["text"].(string)
		if got["status"] != "ok" || !strings.Contains(text, "5678901234567") {
			t.Fatalf("default on: %v", got)
		}
		for _, secret := range []string{"abc123", "zz9", "4111", "abcdefghijklmnop"} {
			if strings.Contains(text, secret) {
				t.Fatalf("secret %s in %s", secret, text)
			}
		}
		var redacted string
		if err := database.Pool().QueryRow("SELECT metadata_json FROM audit_events WHERE action = 'agent_browser.network_requests' "+
			"AND actor_id = $1", owner).Scan(&redacted); err != nil || !strings.Contains(redacted, `"redacted":4`) {
			t.Fatalf("audit: %s %v", redacted, err)
		}
		listed := must(c.call("GET", "/api/v1/agent-browser/sites", ownerToken, nil))(200, "sites")
		if listed["read_data"] != true {
			t.Fatalf("global switch: %v", listed)
		}

		// A site turned off: a card (Allow once / Always allow / Deny); once is once.
		must(c.call("PUT", "/api/v1/agent-browser/sites", ownerToken, map[string]any{"host": "shop.example", "rule": "allow",
			"read_data": false}))(200, "site off")
		approval := card(requests("run-2", desktop("shop.example")),
			"Read the data responses (network requests) of shop.example; passwords, tokens, cookies and card numbers are removed",
			"reads data responses of shop.example", false)
		noSettings(map[string]any{"approval": approval})
		answer(approval, "allow")
		if got := requests("run-2", desktop("shop.example"), desktop("shop.example")); got["status"] != "ok" {
			t.Fatalf("allowed once: %v", got)
		}
		approval = card(requests("run-2", desktop("shop.example")), "Read the data responses (network requests) of shop.example; "+
			"passwords, tokens, cookies and card numbers are removed", "reads data responses of shop.example", false)
		answer(approval, "always")
		if got := requests("run-3", desktop("shop.example"), desktop("shop.example")); got["status"] != "ok" {
			t.Fatalf("always allowed: %v", got)
		}
		// browser_eval asks for its code itself (desktop), so an off site needs no data card
		if got := call("run-3", "browser_eval", map[string]any{"code": "document.title"}, desktop("app.shop.example"),
			desktop("app.shop.example")); got["status"] != "ok" {
			t.Fatalf("eval: %v", got)
		}
		// turning the site off again drops the Always allow
		must(c.call("PUT", "/api/v1/agent-browser/sites", ownerToken, map[string]any{"host": "shop.example", "rule": "allow",
			"read_data": false}))(200, "site off again")
		var rules int64
		if err := database.Pool().QueryRow("SELECT COUNT(*) FROM agent_approval_rules WHERE user_id = $1 AND rule_key LIKE "+
			"'browser:data:%'", owner).Scan(&rules); err != nil || rules != 0 {
			t.Fatalf("data rules after off: %d %v", rules, err)
		}

		// The global switch off: every site asks, an allowed site with Read data on is not sent as readable.
		must(c.call("PUT", "/api/v1/agent-browser/sites", ownerToken, map[string]any{"host": "on.example", "rule": "allow"}))(200, "on site")
		must(c.call("PUT", "/api/v1/agent-browser/read-data", ownerToken, map[string]any{"on": false}))(200, "global off")
		got = requests("run-5", func(command map[string]any) map[string]any {
			if data, _ := command["data"].([]any); len(data) != 0 {
				t.Fatalf("data while off: %v", command)
			}
			return desktop("on.example")(command)
		})
		card(got, "Read the data responses (network requests) of on.example; passwords, tokens, cookies and card numbers "+
			"are removed", "reads data responses of on.example", false)
		if listed := must(c.call("GET", "/api/v1/agent-browser/sites", ownerToken, nil))(200, "sites"); listed["read_data"] != false {
			t.Fatalf("global off: %v", listed)
		}
		must(c.call("PUT", "/api/v1/agent-browser/read-data", ownerToken, map[string]any{"on": true}))(200, "global on")
		got = requests("run-6", func(command map[string]any) map[string]any {
			if data, _ := command["data"].([]any); !slices.Contains(data, any("on.example")) {
				t.Fatalf("data: %v", command)
			}
			return desktop("on.example")(command)
		})
		if got["status"] != "ok" {
			t.Fatalf("global on: %v", got)
		}

		// No page, or a denied site: a refusal in words for the agent, no card, no Settings.
		got = requests("run-7", func(map[string]any) map[string]any {
			return map[string]any{"status": "refused", "detail": "The driver has not let agents read this page's data: they turn on …"}
		})
		if got["status"] == "approval_required" || !strings.Contains(string(must2(got)), "browser_open") {
			t.Fatalf("no page: %v", got)
		}
		noSettings(got)
		must(c.call("PUT", "/api/v1/agent-browser/sites", ownerToken, map[string]any{"host": "ads.example", "rule": "deny"}))(200, "deny")
		got = requests("run-7", desktop("ads.example"))
		if got["status"] == "approval_required" || !strings.Contains(string(must2(got)), "never allows agents on ads.example") {
			t.Fatalf("denied: %v", got)
		}
		noSettings(got)
	})
}

func must2(value map[string]any) []byte {
	text, _ := json.Marshal(value)
	return text
}
