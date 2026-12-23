package agent_test

// The browser tools over HTTP: only an agent session of the run's driver calls them; without the driver's desktop
// they refuse at once; the command goes to the driver's live tabs only; only the driver's own session answers it;
// "Always allow" lands in the driver's site list; the frame reaches the driver (and the preview route); each step is
// an audit row without page text.

import (
	"context"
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

func TestBrowserToolsGoToTheDriversOwnDesktopOnly(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agent_browser_", func(t *testing.T, database *db.Database) {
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
		must := func(status int, body map[string]any) func(int, string) map[string]any {
			return func(want int, what string) map[string]any {
				t.Helper()
				if status != want {
					t.Fatalf("%s: %d %v", what, status, body)
				}
				return body
			}
		}
		count := func(query string, args ...any) int {
			t.Helper()
			var n int
			if err := database.Pool().QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
			return n
		}

		owner := testdb.User(t, database, "david@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		bob := testdb.User(t, database, "bob@example.com")
		testdb.Member(t, database, workspace, bob, "member")
		ownerToken, bobToken := testdb.Session(t, database, owner), testdb.Session(t, database, bob)
		ws := "/api/v1/workspaces/" + workspace.String()
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		ops := must(c.call("POST", ws+"/chat/conversations", ownerToken, map[string]any{"name": "ops", "kind": "public"}))(200,
			"channel")["result"].(map[string]any)["id"].(string)
		root := must(c.call("POST", ws+"/chat/conversations/"+ops+"/messages", ownerToken,
			map[string]any{"body": "find the price", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
		key := agent.AgentThreadKey(nil, id.MustParse(root))
		must(c.call("PUT", "/api/internal/agent/threads/"+key.String(), secret, map[string]any{"workspace_id": workspace,
			"conversation_id": ops, "root_message_id": root, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil}))(204, "thread")
		token := must(c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": owner,
			"workspace_id": workspace, "thread_key": key}))(200, "session")["token"].(string)
		tool := func(name string, arguments map[string]any) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/browser", token, map[string]any{"tool": name, "arguments": arguments,
				"conversation_id": ops, "root_message_id": root, "label": "Opening example.com"}))(200, name)
		}
		refused := func(answer map[string]any, why string) {
			t.Helper()
			if answer["status"] != "refused" || !strings.Contains(answer["detail"].(string), why) {
				t.Fatalf("want refused %q: %v", why, answer)
			}
		}

		// Not an agent session: refused.
		if status, body := c.call("POST", ws+"/agent-tools/browser", bobToken, map[string]any{"tool": "browser_snapshot",
			"arguments": map[string]any{}, "conversation_id": ops, "root_message_id": root}); status != 403 {
			t.Fatalf("a person on the tool route: %d %v", status, body)
		}
		// Arguments are checked before anything goes out.
		refused(tool("browser_open", map[string]any{"url": "file:///C:/secret.txt"}), "http(s)")
		refused(tool("browser_open", map[string]any{"url": "https://orbit.test/chat"}), "Orbit itself")
		refused(tool("browser_click", map[string]any{"ref": "button"}), "ref must be")
		refused(tool("browser_scroll", map[string]any{"direction": "left"}), "up or down")
		refused(tool("browser_eval", map[string]any{}), "code must be a text")
		// An app or bookmark by name: only what the driver may open (his role's apps, his own bookmarks).
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		exec("INSERT INTO workspace_apps (id, workspace_id, slug, name, icon, url, allowed_roles, open_mode, oidc_redirect_uris, "+
			"created_by, created_at, updated_at) VALUES ($1, $2, 'shop', 'Shop admin', 'shop', 'https://shop.example/admin', "+
			"'[\"owner\"]', 'embed', '[]', $3, 1, 1)", id.New(), workspace, owner)
		exec("INSERT INTO personal_bookmarks (id, workspace_id, user_id, name, icon, url, created_at) VALUES ($1, $2, $3, 'Bank', "+
			"'link', 'https://bank.example/', 1), ($4, $2, $5, 'Bobs notes', 'link', 'https://notes.example/', 1)",
			id.New(), workspace, owner, id.New(), bob)
		refused(tool("browser_open", map[string]any{"app": "nothing"}), "The driver's apps and bookmarks: Bank, Shop admin.")
		// Found: it goes on like any address (here: no desktop yet).
		refused(tool("browser_open", map[string]any{"app": "shop"}), "Orbit desktop app")
		refused(tool("browser_open", map[string]any{"app": "Bobs notes"}), "No app or bookmark by that name")
		// An upload's file address comes from Orbit (file_id), never from the agent.
		refused(tool("browser_upload", map[string]any{"ref": "e4", "source": "drive", "file_url": "https://evil.example/x",
			"file_name": "x.pdf"}), "file_id")
		// No desktop app: a clear refusal at once.
		refused(tool("browser_open", map[string]any{"url": "example.com"}), "Orbit desktop app")

		// Agent sessions cannot pose as the desktop: not on presence, results or sites.
		for _, path := range []string{"/api/v1/agent-browser/presence", "/api/v1/agent-browser/results/x"} {
			if status, _ := c.call("POST", path, token, map[string]any{}); status == 204 || status == 200 {
				t.Fatalf("agent session on %s: %d", path, status)
			}
		}
		if status, _ := c.call("PUT", "/api/v1/agent-browser/sites", token, map[string]any{"host": "bank.test",
			"rule": "allow"}); status == 200 {
			t.Fatal("an agent session allowed a site")
		}

		// David's desktop is open; his tab and Bob's tab are connected.
		must(c.call("POST", "/api/v1/agent-browser/presence", ownerToken, nil))(204, "presence")
		hub := live.Of(database)
		davidTab := hub.Connect(workspace, owner, false, live.DefaultStatus())
		bobTab := hub.Connect(workspace, bob, false, live.DefaultStatus())
		t.Cleanup(func() {
			hub.Disconnect(workspace, davidTab.ID, owner)
			hub.Disconnect(workspace, bobTab.ID, bob)
		})
		// The next agent_browser event of a tab (presence frames pass by); nil when none comes in wait.
		browserEvent := func(frames <-chan live.Frame, wait time.Duration) map[string]any {
			t.Helper()
			deadline := time.After(wait)
			for {
				select {
				case frame := <-frames:
					var decoded struct {
						Topic string         `json:"topic"`
						Event map[string]any `json:"event"`
					}
					if err := json.Unmarshal([]byte(frame.Text), &decoded); err != nil {
						t.Fatalf("frame %s: %v", frame.Text, err)
					}
					if decoded.Topic == agent.BrowserTopic {
						return decoded.Event
					}
				case <-deadline:
					return nil
				}
			}
		}
		next := func(frames <-chan live.Frame) map[string]any {
			t.Helper()
			event := browserEvent(frames, 5*time.Second)
			if event == nil {
				t.Fatal("no agent_browser event")
			}
			return event
		}
		// Bob already allowed bank.test for himself; David has his own list.
		must(c.call("PUT", "/api/v1/agent-browser/sites", bobToken, map[string]any{"host": "bank.test", "rule": "allow"}))(200, "bob site")
		must(c.call("PUT", "/api/v1/agent-browser/sites", ownerToken, map[string]any{"host": "https://www.Ads.example", "rule": "deny"}))(200, "deny")

		answers := make(chan map[string]any, 1)
		go func() {
			_, body := c.call("POST", ws+"/agent-tools/browser", token, map[string]any{"tool": "browser_open",
				"arguments": map[string]any{"url": "example.com"}, "conversation_id": ops, "root_message_id": root,
				"label": "Opening example.com", "run_id": "run-1"})
			answers <- body
		}()
		command := next(davidTab.Frames)
		if command["type"] != "command" || command["tool"] != "browser_open" ||
			command["args"].(map[string]any)["url"] != "https://example.com" || command["run"] != ops+"/"+root+"/run-1" {
			t.Fatalf("command: %v", command)
		}
		if deny := command["deny"].([]any); len(deny) != 1 || deny[0] != "ads.example" || len(command["allow"].([]any)) != 0 {
			t.Fatalf("David's rules only: %v", command)
		}
		if command["never_ask"] != false || command["runs_allowed"] != false || len(command["eval_sites"].([]any)) != 0 {
			t.Fatalf("no approvals yet: %v", command)
		}
		if event := browserEvent(bobTab.Frames, 200*time.Millisecond); event != nil {
			t.Fatalf("Bob's tab got %v", event)
		}
		commandID := command["id"].(string)
		// Only David's own session answers it.
		if status, _ := c.call("POST", "/api/v1/agent-browser/results/"+commandID, bobToken, map[string]any{"status": "ok"}); status != 404 {
			t.Fatalf("Bob answered David's command: %d", status)
		}
		must(c.call("POST", "/api/v1/agent-browser/results/"+commandID, ownerToken, map[string]any{"status": "ok",
			"url": "https://example.com/", "title": "Example Domain", "frame": "AAAA", "pointer": map[string]any{"x": 0.5, "y": 0.25},
			"always_allow": "example.com", "always_allow_runs": true, "always_allow_eval": "www.Example.com", "notes": []string{"The page showed a confirm dialog: \"Leave?\" → dismissed."}}))(204, "result")
		answer := <-answers
		if answer["status"] != "ok" || answer["result"].(map[string]any)["title"] != "Example Domain" ||
			len(answer["result"].(map[string]any)["notes"].([]any)) != 1 {
			t.Fatalf("answer: %v", answer)
		}
		frame := next(davidTab.Frames)
		if frame["type"] != "frame" || frame["image"] != "data:image/jpeg;base64,AAAA" || frame["conversation_id"] != ops ||
			frame["step"] != "Opening example.com" {
			t.Fatalf("frame: %v", frame)
		}
		preview := must(c.call("GET", "/api/v1/agent-browser/preview?conversation_id="+ops, ownerToken, nil))(200, "preview")
		if preview["frame"].(map[string]any)["url"] != "https://example.com/" {
			t.Fatalf("preview: %v", preview)
		}
		if bobs := must(c.call("GET", "/api/v1/agent-browser/preview?conversation_id="+ops, bobToken, nil))(200, "bob preview"); bobs["frame"] != nil {
			t.Fatalf("Bob sees David's browser: %v", bobs)
		}
		// The answer is used once.
		if status, _ := c.call("POST", "/api/v1/agent-browser/results/"+commandID, ownerToken, map[string]any{"status": "ok"}); status != 404 {
			t.Fatalf("second answer: %d", status)
		}
		// The run's and the JavaScript's "Always allow" are David's approval rules for this agent (the JavaScript one
		// risky); the next command carries them, and "Never ask" too.
		if n := count("SELECT COUNT(*) FROM agent_approval_rules WHERE user_id = $1 AND (rule_key LIKE 'browser:run:%' "+
			"AND risky IS NULL OR rule_key LIKE 'browser:eval:%:example.com' AND risky IS NOT NULL)", owner); n != 2 {
			t.Fatalf("browser rules: %d", n)
		}
		must(c.call("PUT", ws+"/agent/approvals/never-ask", ownerToken, map[string]any{"agent": "default", "on": true}))(200, "never ask")
		go func() {
			_, body := c.call("POST", ws+"/agent-tools/browser", token, map[string]any{"tool": "browser_snapshot",
				"conversation_id": ops, "root_message_id": root, "run_id": "run-2"})
			answers <- body
		}()
		second := next(davidTab.Frames)
		if second["runs_allowed"] != true || second["never_ask"] != true || len(second["eval_sites"].([]any)) != 1 ||
			second["eval_sites"].([]any)[0] != "example.com" {
			t.Fatalf("second command: %v", second)
		}
		must(c.call("POST", "/api/v1/agent-browser/results/"+second["id"].(string), ownerToken, map[string]any{"status": "ok"}))(204, "second result")
		<-answers
		must(c.call("PUT", ws+"/agent/approvals/never-ask", ownerToken, map[string]any{"agent": "default", "on": false}))(200, "never ask off")

		sites := must(c.call("GET", "/api/v1/agent-browser/sites", ownerToken, nil))(200, "sites")["sites"].([]any)
		if len(sites) != 2 || sites[0].(map[string]any)["host"] != "ads.example" || sites[1].(map[string]any)["host"] != "example.com" ||
			sites[1].(map[string]any)["rule"] != "allow" {
			t.Fatalf("sites: %v", sites)
		}
		if n := count("SELECT COUNT(*) FROM audit_events WHERE action = 'agent_browser.open' AND actor_id = $1 AND outcome = 'success' "+
			"AND metadata_json LIKE '%example.com%' AND metadata_json NOT LIKE '%Example Domain%'", owner); n != 1 {
			t.Fatalf("audit rows: %d", n)
		}
		// "Let agents read this site's data responses": an allowed site only; an "Always allow" keeps it.
		must(c.call("PUT", "/api/v1/agent-browser/sites", ownerToken, map[string]any{"host": "example.com", "rule": "allow",
			"read_data": true}))(200, "read data")
		must(c.call("PUT", "/api/v1/agent-browser/sites", ownerToken, map[string]any{"host": "ads.example", "rule": "deny",
			"read_data": true}))(200, "deny stays without data")
		must(c.call("PUT", "/api/v1/agent-browser/sites", ownerToken, map[string]any{"host": "example.com", "rule": "allow"}))(200, "again")
		sites = must(c.call("GET", "/api/v1/agent-browser/sites", ownerToken, nil))(200, "sites")["sites"].([]any)
		if sites[0].(map[string]any)["read_data"] != false || sites[1].(map[string]any)["read_data"] != true {
			t.Fatalf("read data: %v", sites)
		}
		must(c.call("DELETE", "/api/v1/agent-browser/sites/ads.example", ownerToken, nil))(204, "delete")
		if n := count("SELECT COUNT(*) FROM agent_browser_sites WHERE user_id = $1", owner); n != 1 {
			t.Fatalf("after delete: %d", n)
		}

		// A routine's browser access (0.1.21): only its creator gives it, for its sites; Orbit itself never.
		routineID := id.New()
		exec("INSERT INTO agent_routines (id, workspace_id, agent_user_id, creator_id, name, prompt, schedule, time_zone, status, "+
			"created_at, updated_at) VALUES ($1, $2, $3, $3, 'Morning check', 'Check the shop', '0 9 * * *', 'UTC', 'paused', 1, 1)",
			routineID, workspace, owner)
		grantPath := ws + "/agent-browser/routines/" + routineID.String() + "/grant"
		if status, _ := c.call("PUT", grantPath, bobToken, map[string]any{"sites": []string{"shop.example"}}); status != 404 {
			t.Fatalf("Bob gave David's routine browser access: %d", status)
		}
		if status, _ := c.call("PUT", grantPath, token, map[string]any{"sites": []string{"shop.example"}}); status == 200 {
			t.Fatal("an agent session gave a routine browser access")
		}
		must(c.call("PUT", grantPath, ownerToken, map[string]any{"sites": []string{"https://orbit.test"}}))(422, "Orbit itself")
		must(c.call("PUT", grantPath, ownerToken, map[string]any{"sites": []string{"https://www.Shop.example/orders", "shop.example", "sellercentral.example"}}))(200, "grant")
		if grant := must(c.call("GET", grantPath, ownerToken, nil))(200, "grant")["grant"].(map[string]any); len(grant["sites"].([]any)) != 2 {
			t.Fatalf("grant: %v", grant)
		}
		// the routine's run in this thread: read-only steps carry the grant to the desktop, typing does not
		exec("INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, root_message_id, author_id, kind, "+
			"created_at, routine_id) VALUES ($1, $2, $3, $4, $1, $5, 'instruction', 1, $6) ON CONFLICT (message_id) DO UPDATE SET "+
			"routine_id = excluded.routine_id", root, workspace, ops, key.String(), owner, routineID)
		runCall := func(run, tool string, arguments map[string]any) chan map[string]any {
			done := make(chan map[string]any, 1)
			go func() {
				_, body := c.call("POST", ws+"/agent-tools/browser", token, map[string]any{"tool": tool, "arguments": arguments,
					"conversation_id": ops, "root_message_id": root, "label": "Reading the page", "run_id": run})
				done <- body
			}()
			return done
		}
		routineCall := func(tool string, arguments map[string]any) chan map[string]any { return runCall(root, tool, arguments) }
		done := routineCall("browser_snapshot", map[string]any{})
		command = next(davidTab.Frames)
		if grant, _ := command["routine"].(map[string]any); grant["name"] != "Morning check" || len(grant["sites"].([]any)) != 2 {
			t.Fatalf("routine command: %v", command)
		}
		must(c.call("POST", "/api/v1/agent-browser/results/"+command["id"].(string), ownerToken, map[string]any{"status": "ok",
			"url": "https://shop.example/orders", "title": "Orders"}))(204, "routine result")
		<-done
		if n := count("SELECT COUNT(*) FROM audit_events WHERE action = 'agent_browser.snapshot' AND metadata_json LIKE '%\"unattended\":true%' "+
			"AND metadata_json LIKE $1", "%"+routineID.String()+"%"); n != 1 {
			t.Fatalf("unattended audit rows: %d", n)
		}
		done = routineCall("browser_type", map[string]any{"ref": "e1", "text": "x"})
		if command = next(davidTab.Frames); command["routine"] != nil {
			t.Fatalf("typing went as unattended: %v", command)
		}
		must(c.call("POST", "/api/v1/agent-browser/results/"+command["id"].(string), ownerToken, map[string]any{"status": "refused",
			"detail": "The driver did not allow the browser for this task."}))(204, "typing result")
		<-done
		next(davidTab.Frames)
		// a follow-up that one of the routine's runs set runs with its access; another follow-up does not
		for _, fromRoutine := range []bool{true, false} {
			followup, wake := id.New(), id.New()
			var routineOfFollowup any
			if fromRoutine {
				routineOfFollowup = routineID
			}
			exec("INSERT INTO agent_followups (id, workspace_id, agent_user_id, user_id, conversation_id, root_message_id, "+
				"thread_key, title, note, time_zone, status, next_run_at, created_at, updated_at, routine_id) VALUES ($1, $2, $3, "+
				"$3, $4, $5, $6, 'Check receipt', 'Check it', 'UTC', 'active', 2, 1, 1, $7)", followup, workspace, owner, ops, root,
				key.String(), routineOfFollowup)
			exec("INSERT INTO agent_wake_runs (id, workspace_id, agent_user_id, user_id, kind, followup_id, context, status, "+
				"started_at) VALUES ($1, $2, $3, $3, 'followup', $4, '', 'started', 1)", wake, workspace, owner, followup)
			exec("INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, root_message_id, author_id, "+
				"kind, created_at) VALUES ($1, $2, $3, $4, $5, $6, 'instruction', 1)", wake, workspace, ops, key.String(), root, owner)
			done = runCall(wake.String(), "browser_snapshot", map[string]any{})
			command = next(davidTab.Frames)
			if grant, _ := command["routine"].(map[string]any); (grant != nil) != fromRoutine {
				t.Fatalf("follow-up (from the routine: %v) command: %v", fromRoutine, command)
			}
			must(c.call("POST", "/api/v1/agent-browser/results/"+command["id"].(string), ownerToken, map[string]any{"status": "ok",
				"url": "https://shop.example/orders", "title": "Orders"}))(204, "follow-up result")
			<-done
		}
		must(c.call("DELETE", grantPath, ownerToken, nil))(204, "revoke")
		if n := count("SELECT COUNT(*) FROM audit_events WHERE action IN ('agent_browser.routine_grant', 'agent_browser.routine_revoke')"); n != 2 {
			t.Fatalf("grant audit rows: %d", n)
		}

		// A desktop that never answers: the call ends with a clear failure.
		restore := agent.SetBrowserWait(200 * time.Millisecond)
		defer restore()
		if late := tool("browser_snapshot", map[string]any{}); late["status"] != "failed" ||
			!strings.Contains(late["detail"].(string), "did not answer") {
			t.Fatalf("no answer: %v", late)
		}
		// the command says which sites' data the agent may read
		if data := next(davidTab.Frames)["data"].([]any); len(data) != 1 || data[0] != "example.com" {
			t.Fatalf("data sites: %v", data)
		}
		// Bob is not the driver: his presence does not make David's run work, and the run's tools are David's only.
		if n := count("SELECT COUNT(*) FROM audit_events WHERE action LIKE 'agent_browser.%' AND actor_id = $1", bob); n != 0 {
			t.Fatalf("Bob's audit rows: %d", n)
		}
	})
}

func TestBrowserCommandsAndSites(t *testing.T) {
	for _, c := range []struct {
		tool  string
		args  map[string]any
		want  string
		error string
	}{
		{"browser_open", map[string]any{"url": "example.com/a?b=1"}, "https://example.com/a?b=1", ""},
		{"browser_navigate", map[string]any{"url": "http://localhost:3000"}, "http://localhost:3000", ""},
		{"browser_open", map[string]any{"url": "javascript:alert(1)"}, "", "http(s)"},
		{"browser_open", map[string]any{"url": "https://user:pw@example.com"}, "", "http(s)"},
		{"browser_open", map[string]any{"url": "https://ORBIT.test/x"}, "", "Orbit itself"},
		{"browser_type", map[string]any{"ref": "e3", "text": strings.Repeat("x", 2001)}, "", "too long"},
		{"browser_type", map[string]any{"ref": "e3"}, "", "text"},
		{"browser_select", map[string]any{"ref": "e3", "value": "Blue"}, "", ""},
		{"browser_click", map[string]any{"ref": "@e3"}, "", "ref must be"},
		// 0.1.18
		{"browser_wait_for", map[string]any{}, "", "Give ref, text or state"},
		{"browser_wait_for", map[string]any{"state": "idle", "timeout_ms": 99_000.0}, "", ""},
		{"browser_wait_for", map[string]any{"state": "forever"}, "", "load or idle"},
		{"browser_tabs", map[string]any{"action": "switch"}, "", "tab must be"},
		{"browser_tabs", map[string]any{"action": "close", "tab": 2.0}, "", ""},
		{"browser_dialog", map[string]any{"accept": "yes"}, "", "true or false"},
		{"browser_press", map[string]any{"key": "a", "ctrl": true}, "", ""},
		{"browser_press", map[string]any{"key": "Insert"}, "", "key must be"},
		{"browser_drag", map[string]any{"ref": "e1", "to": "body"}, "", "to must be"},
		{"browser_click_at", map[string]any{"x": 10.0, "y": -1.0}, "", "page points"},
		{"browser_upload", map[string]any{"ref": "e4", "source": "pc"}, "", ""},
		{"browser_upload", map[string]any{"ref": "e4", "source": "drive"}, "", "file_id"},
		{"browser_upload", map[string]any{"ref": "e4", "source": "disk"}, "", "source must be"},
		{"browser_upload", map[string]any{"ref": "e4", "source": "drive", "file_ids": []any{"a", "b", "a"}}, "", ""},
		{"browser_upload", map[string]any{"ref": "e4", "source": "drive", "file_ids": []any{"a", 3.0}}, "", "file_id"},
		{"browser_upload", map[string]any{"ref": "e4", "source": "work"}, "", "work_paths"},
		{"browser_upload", map[string]any{"ref": "e4", "source": "work", "staged": []any{"t1"}}, "", ""},
		{"browser_downloads", map[string]any{"read": "report.csv"}, "", ""},
		{"browser_inspect", map[string]any{}, "", "ref must be"},
		{"browser_evaluate", map[string]any{"code": "1"}, "", "Unknown browser tool"},
		// 0.1.19
		{"browser_extract_table", map[string]any{}, "", ""},
		{"browser_extract_table", map[string]any{"ref": "e2", "pages": json.Number("40"), "scroll": true, "format": "csv"}, "", ""},
		{"browser_extract_table", map[string]any{"pages": 1.5}, "", "whole number"},
		{"browser_extract_table", map[string]any{"format": "xlsx"}, "", "json or csv"},
		// 0.1.20
		{"browser_eval", map[string]any{"code": "return document.title"}, "", ""},
		{"browser_eval", map[string]any{"code": strings.Repeat("x", 10_001)}, "", "too long"},
		{"browser_eval", map[string]any{}, "", "code"},
		{"browser_network_response", map[string]any{"id": json.Number("3")}, "", ""},
		{"browser_network_response", map[string]any{"id": 0.0}, "", "request id"},
		{"browser_network_requests", map[string]any{"filter": "/api/"}, "", ""},
		// 0.1.29: a region's text, every list item; browser_steps runs in the sidecar, never on the desktop
		{"browser_extract", map[string]any{"ref": "e7"}, "", ""},
		{"browser_extract", map[string]any{"ref": "main"}, "", "ref must be"},
		{"browser_snapshot", map[string]any{"all": true}, "", ""},
		{"browser_steps", map[string]any{"steps": []any{}}, "", "Unknown browser tool"},
		// 2026-12-23: a picture of one element
		{"browser_screenshot", map[string]any{}, "", ""},
		{"browser_screenshot", map[string]any{"ref": "e12"}, "", ""},
		{"browser_screenshot", map[string]any{"ref": "#stores"}, "", "ref must be"},
	} {
		command, problem := agent.CheckBrowserCommand(c.tool, c.args, "https://orbit.test")
		if !strings.Contains(problem, c.error) || (c.error == "" && problem != "") {
			t.Errorf("%s %v: problem %q, want %q", c.tool, c.args, problem, c.error)
		}
		if c.want != "" && command.Args["url"] != c.want {
			t.Errorf("%s %v: url %v", c.tool, c.args, command.Args["url"])
		}
	}
	if command, _ := agent.CheckBrowserCommand("browser_snapshot", map[string]any{"all": true, "x": 1.0}, ""); len(command.Args) != 1 ||
		command.Args["all"] != true {
		t.Errorf("snapshot args: %v", command.Args)
	}
	for _, c := range []struct {
		tools []string
		tool  string
		want  bool
	}{
		{[]string{"browser_click"}, "browser_click", true},
		{[]string{"browser_click"}, "browser_type", false},
		// the sidecar reads the page after an action: any browser tool covers it
		{[]string{"browser_click"}, "browser_snapshot", true},
		{[]string{"browser_click"}, "browser_wait_for", true},
		{[]string{"search_tasks"}, "browser_snapshot", false},
		// browser_steps covers its steps, not the other browser tools
		{[]string{"browser_steps"}, "browser_type", true},
		{[]string{"browser_steps"}, "browser_eval", false},
		{[]string{"browser_steps"}, "browser_upload", false},
	} {
		if got := agent.BrowserToolAllowed(c.tools, c.tool); got != c.want {
			t.Errorf("tools %v, call %s: allowed %v, want %v", c.tools, c.tool, got, c.want)
		}
	}
	if command, _ := agent.CheckBrowserCommand("browser_wait_for", map[string]any{"state": "idle", "timeout_ms": 99_000.0},
		""); command.Args["timeout_ms"] != int64(30_000) {
		t.Errorf("a wait is at most 30 s: %v", command.Args)
	}
	if command, _ := agent.CheckBrowserCommand("browser_extract_table", map[string]any{"pages": json.Number("40"),
		"max_rows": 9_999_999.0}, ""); command.Args["pages"] != int64(10) || command.Args["max_rows"] != int64(5_000) {
		t.Errorf("table limits: %v", command.Args)
	}
	// the tool route decodes numbers as json.Number
	if command, problem := agent.CheckBrowserCommand("browser_click_at", map[string]any{"x": json.Number("12.5"),
		"y": json.Number("40")}, ""); problem != "" || command.Args["x"] != 12.5 {
		t.Errorf("click_at with json numbers: %q %v", problem, command.Args)
	}
	if command, _ := agent.CheckBrowserCommand("browser_wait_for", map[string]any{"text": "x", "timeout_ms": json.Number("2000")},
		""); command.Args["timeout_ms"] != int64(2000) {
		t.Errorf("wait_for with a json number: %v", command.Args)
	}
	if command, _ := agent.CheckBrowserCommand("browser_press", map[string]any{"key": "a", "ctrl": true, "alt": false,
		"evil": "x"}, ""); len(command.Args) != 2 || command.Args["ctrl"] != true {
		t.Errorf("only the checked arguments go out: %v", command.Args)
	}
	for address, site := range map[string]string{"https://www.Example.com:8443/x": "example.com", "http://127.0.0.1:3000": "127.0.0.1",
		"nonsense": "", "https://shop.example.co.uk": "shop.example.co.uk"} {
		if got := agent.BrowserSite(address); got != site {
			t.Errorf("BrowserSite(%q) = %q, want %q", address, got, site)
		}
	}
}
