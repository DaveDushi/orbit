package agent_test

// MCP Apps over HTTP (Rust tests/agent_integrations.rs, "MCP Apps"): a fake MCP server with an app, the agent's
// call that shows it, who may read and use it, the frame's CSP, and the app's calls with visibility, roles,
// approvals and audit.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

const (
	appURI  = "ui://demo/counter"
	appHTML = "<!doctype html><html><body><p>Counter</p><script>parent.postMessage({}, '*')</script></body></html>"
)

// fakeAppMCP is an MCP server with an app: show (read-only, shows the app), add (a write only the app may call),
// peek (a read only the app may call) and summary (only the model may call it). It records each request.
type fakeAppMCP struct {
	mu   sync.Mutex
	seen []map[string]any
}

func (f *fakeAppMCP) calls(method string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var found []map[string]any
	for _, line := range f.seen {
		if line["method"] == method {
			found = append(found, line)
		}
	}
	return found
}

func (f *fakeAppMCP) toolCalls(name string) int {
	count := 0
	for _, line := range f.calls("tools/call") {
		if params, _ := line["params"].(map[string]any); params["name"] == name {
			count++
		}
	}
	return count
}

// refusesModern answers a request with an MCP version a legacy server does not know as the TypeScript SDK does:
// 400 with a JSON-RPC error that is not a modern one. Orbit then falls back to initialize.
func refusesModern(w http.ResponseWriter, r *http.Request) bool {
	if version := r.Header.Get("Mcp-Protocol-Version"); version == "" || version <= "2025-11-25" {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32000,"message":"Bad Request: Unsupported protocol version"}}`))
	return true
}

func (f *fakeAppMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete || refusesModern(w, r) {
		return
	}
	var message map[string]any
	_ = json.NewDecoder(r.Body).Decode(&message)
	f.mu.Lock()
	f.seen = append(f.seen, map[string]any{"method": message["method"], "params": message["params"]})
	f.mu.Unlock()
	reply := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": result})
	}
	app := func(visibility ...string) map[string]any {
		return map[string]any{"ui": map[string]any{"resourceUri": appURI, "visibility": visibility}}
	}
	object := map[string]any{"type": "object"}
	readOnly := map[string]any{"readOnlyHint": true}
	params, _ := message["params"].(map[string]any)
	switch message["method"] {
	case "initialize":
		reply(map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": "apps", "version": "1"}})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		reply(map[string]any{"tools": []any{
			map[string]any{"name": "show", "title": "Demo <@everyone> counter", "description": "Show the counter.",
				"inputSchema": object, "annotations": readOnly, "_meta": map[string]any{"ui": map[string]any{"resourceUri": appURI}}},
			map[string]any{"name": "add", "description": "Add one.", "inputSchema": object, "_meta": app("app")},
			map[string]any{"name": "peek", "description": "Read the count.", "inputSchema": object, "annotations": readOnly,
				"_meta": app("app")},
			map[string]any{"name": "summary", "description": "Only for the model.", "inputSchema": object,
				"annotations": readOnly, "_meta": map[string]any{"ui": map[string]any{"visibility": []string{"model"}}}},
		}})
	case "resources/read":
		reply(map[string]any{"contents": []any{map[string]any{"uri": params["uri"], "mimeType": "text/html;profile=mcp-app",
			"text": appHTML, "_meta": map[string]any{"ui": map[string]any{
				"csp": map[string]any{
					"resourceDomains": []string{"https://cdn.example.com", "'unsafe-eval'", "*",
						"https://a.example.com/path; script-src *"},
					"connectDomains": []string{"https://orbit.test", "https://*.orbit.test", "wss://live.example.net"},
				},
				"permissions":   map[string]any{"clipboardWrite": map[string]any{}, "camera": map[string]any{}},
				"prefersBorder": false,
			}}}}})
	case "tools/call":
		reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": params["name"].(string) + " ran"}},
			"structuredContent": map[string]any{"count": 1}})
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

// raw is one request with token: status, headers and body.
func (c client) raw(method, path, token string, body any) (int, http.Header, string) {
	c.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = strings.NewReader(string(encoded))
	}
	request, _ := http.NewRequest(method, c.server.URL+path, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		c.t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	return response.StatusCode, response.Header, string(data)
}

func TestMcpAppsShowInTheThreadAndTheirCallsFollowTheAgentsRules(t *testing.T) {
	t.Setenv("ORBIT_AGENT_INTEGRATION_TEST_HOSTS", "127.0.0.1")
	testdb.EachBackendNamed(t, "go_mcp_apps_", func(t *testing.T, database *db.Database) {
		fake := &fakeAppMCP{}
		mcpServer := httptest.NewServer(fake)
		t.Cleanup(mcpServer.Close)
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
		member, guest, outsider := testdb.User(t, database, "member@example.com"),
			testdb.User(t, database, "guest@example.com"), testdb.User(t, database, "outsider@example.com")
		testdb.Member(t, database, workspace, member, "member")
		testdb.Member(t, database, workspace, guest, "guest")
		ownerToken, memberToken := testdb.Session(t, database, owner), testdb.Session(t, database, member)
		guestToken, outsiderToken := testdb.Session(t, database, guest), testdb.Session(t, database, outsider)
		ws := "/api/v1/workspaces/" + workspace.String()
		must := func(status int, body map[string]any) func(int, string) map[string]any {
			return func(want int, what string) map[string]any {
				t.Helper()
				if status != want {
					t.Fatalf("%s: %d %v", what, status, body)
				}
				return body
			}
		}

		// The integration: Test reads the tools (marked), then all four on, for owners, admins and members.
		created := must(c.call("POST", ws+"/agent-integrations", ownerToken,
			map[string]any{"kind": "mcp", "name": "Demo [Apps]", "url": mcpServer.URL + "/mcp"}))(201, "create")
		integration := created["id"].(string)
		tested := must(c.call("POST", ws+"/agent-integrations/"+integration+"/test", ownerToken, nil))(200, "test")
		if tested["ok"] != true {
			t.Fatalf("test: %v", tested)
		}
		marks := map[string][2]any{}
		for _, tool := range tested["integration"].(map[string]any)["tools"].([]any) {
			tool := tool.(map[string]any)
			marks[tool["name"].(string)] = [2]any{tool["app"], tool["app_only"]}
		}
		if marks["show"] != [2]any{true, false} || marks["add"] != [2]any{true, true} || marks["summary"] != [2]any{false, false} {
			t.Fatalf("marks: %v", marks)
		}
		must(c.call("PATCH", ws+"/agent-integrations/"+integration, ownerToken, map[string]any{
			"enabled_tools": []string{"show", "add", "peek", "summary"}, "allowed_roles": []string{"owner", "admin", "member"}}))(
			200, "turn on")
		// Orbit offers the UI extension to the server.
		capabilities := fake.calls("initialize")[0]["params"].(map[string]any)["capabilities"].(map[string]any)
		ui := capabilities["extensions"].(map[string]any)["io.modelcontextprotocol/ui"].(map[string]any)
		if mime := ui["mimeTypes"].([]any); len(mime) != 1 || mime[0] != "text/html;profile=mcp-app" {
			t.Fatalf("capabilities: %v", capabilities)
		}

		// A thread in a public channel, run by the owner, and the owner's agent session.
		status, body := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		must(status, body)(200, "inputs")
		channel := must(c.call("POST", ws+"/chat/conversations", ownerToken,
			map[string]any{"name": "Apps", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		rootBody := must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", ownerToken,
			map[string]any{"body": "use the tools", "nonce": "n1"}))(200, "root")
		root := rootBody["result"].(map[string]any)["id"].(string)
		must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": channel, "root_message_id": root, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil}))(204, "thread")
		token := must(c.call("POST", "/api/internal/agent/sessions", secret,
			map[string]any{"user_id": owner, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
		agentCall := func(tool string, arguments map[string]any) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/call", token, map[string]any{"tool": tool, "arguments": arguments,
				"conversation_id": channel, "root_message_id": root}))(200, "agent call "+tool)
		}
		apps := func() []map[string]any {
			t.Helper()
			page := must(c.call("GET", ws+"/chat/threads/"+root, ownerToken, nil))(200, "thread")
			var found []map[string]any
			for _, item := range page["items"].([]any) {
				message := item.(map[string]any)
				if blocks, _ := message["blocks"].([]any); len(blocks) > 0 && blocks[0].(map[string]any)["type"] == "mcp_app" {
					found = append(found, message)
				}
			}
			return found
		}

		// The model never sees the app-only tools, and cannot call them.
		listed := must(c.call("GET", ws+"/agent-tools", token, nil))(200, "agent tools")
		var names []string
		for _, tool := range listed["tools"].([]any) {
			names = append(names, tool.(map[string]any)["name"].(string))
		}
		if strings.Join(names, ",") != "demo_apps__show,demo_apps__summary" {
			t.Fatalf("agent tools: %v", names)
		}
		if refused := agentCall("demo_apps__add", map[string]any{}); refused["status"] != "refused" ||
			refused["detail"] != "This tool is only for its app." {
			t.Fatalf("app-only tool: %v", refused)
		}
		// A tool without an app shows none.
		if plain := agentCall("demo_apps__summary", map[string]any{}); plain["status"] != "ok" || len(apps()) != 0 ||
			len(fake.calls("resources/read")) != 0 {
			t.Fatalf("a tool without an app: %v", plain)
		}

		// The agent calls the app's tool: Orbit reads the resource and posts the app as the agent.
		if shown := agentCall("demo_apps__show", map[string]any{"label": "Hi"}); shown["status"] != "ok" {
			t.Fatalf("show: %v", shown)
		}
		if reads := fake.calls("resources/read"); len(reads) != 1 || reads[0]["params"].(map[string]any)["uri"] != appURI {
			t.Fatalf("reads: %v", reads)
		}
		found := apps()
		if len(found) != 1 {
			t.Fatalf("apps: %v", found)
		}
		block := found[0]["blocks"].([]any)[0].(map[string]any)
		// Text from the server cannot mention anyone or add Markdown.
		if block["title"] != "Demo @everyone counter" || strings.Contains(found[0]["body"].(string), "<") ||
			found[0]["author_id"] == owner.String() {
			t.Fatalf("app message: %v", found[0])
		}
		view := block["view_id"].(string)

		details := must(c.call("GET", ws+"/mcp-apps/"+view, ownerToken, nil))(200, "view")
		if agent.Canonical(details["input"]) != `{"label":"Hi"}` || details["tool"].(map[string]any)["name"] != "show" ||
			details["integration"].(map[string]any)["name"] != "Demo [Apps]" || details["prefers_border"] != false ||
			agent.Canonical(details["csp"].(map[string]any)["resourceDomains"]) != `["https://cdn.example.com"]` ||
			agent.Canonical(details["permissions"]) != `{"clipboardWrite":{}}` ||
			details["result"].(map[string]any)["structuredContent"].(map[string]any)["count"] != float64(1) {
			t.Fatalf("view: %v", details)
		}

		status, headers, html := c.raw("GET", ws+"/mcp-apps/"+view+"/frame", ownerToken, nil)
		csp := headers.Get("Content-Security-Policy")
		if status != 200 || html != appHTML || !strings.HasPrefix(headers.Get("Content-Type"), "text/html") {
			t.Fatalf("frame: %d %q", status, html)
		}
		for _, part := range []string{"default-src 'none'", "script-src 'unsafe-inline' https://cdn.example.com;",
			"connect-src wss://live.example.net;", "frame-src 'none'", "object-src 'none'", "form-action 'none'",
			"frame-ancestors https://orbit.test;", "sandbox allow-scripts"} {
			if !strings.Contains(csp, part) {
				t.Errorf("%s is missing from %s", part, csp)
			}
		}
		// Never Orbit's own host (not even through a wildcard), never 'self' (Orbit's origin here).
		if strings.Contains(csp, "orbit.test ") || strings.Contains(csp, "*.orbit.test") || strings.Contains(csp, "'self'") {
			t.Fatal(csp)
		}

		// Others: no membership, a guest, an agent session, a made-up id. All answer as a missing view.
		for _, other := range []string{outsiderToken, guestToken} {
			if status, body := c.call("GET", ws+"/mcp-apps/"+view, other, nil); status != 404 {
				t.Fatalf("view: %d %v", status, body)
			}
			if status, _, _ := c.raw("GET", ws+"/mcp-apps/"+view+"/frame", other, nil); status != 404 {
				t.Fatalf("frame: %d", status)
			}
			if status, body := c.call("POST", ws+"/mcp-apps/"+view+"/call", other, map[string]any{"name": "peek"}); status != 404 {
				t.Fatalf("call: %d %v", status, body)
			}
		}
		if status, _ := c.call("GET", ws+"/mcp-apps/"+view, token, nil); status < 400 || status > 499 {
			t.Fatalf("an agent session got %d", status)
		}
		if status, _ := c.call("GET", ws+"/mcp-apps/"+id.New().String(), ownerToken, nil); status != 404 {
			t.Fatalf("made-up view: %d", status)
		}

		// The app's calls.
		appCall := func(token string, body map[string]any) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/mcp-apps/"+view+"/call", token, body))(200, "app call")
		}
		// A read only for apps runs at once; a tool only for the model does not.
		if read := appCall(ownerToken, map[string]any{"name": "peek"}); read["status"] != "ok" ||
			agent.Canonical(read["result"].(map[string]any)["content"]) != `[{"text":"peek ran","type":"text"}]` {
			t.Fatalf("peek: %v", read)
		}
		if refused := appCall(ownerToken, map[string]any{"name": "summary"}); refused["status"] != "refused" ||
			refused["detail"] != "This tool is not for apps." {
			t.Fatalf("summary: %v", refused)
		}
		if refused := appCall(ownerToken, map[string]any{"name": "nope"}); refused["status"] != "refused" {
			t.Fatalf("nope: %v", refused)
		}
		// A write asks the caller first.
		asked := appCall(ownerToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 1}})
		if asked["status"] != "approval_required" || !strings.Contains(asked["action"].(string), "add") {
			t.Fatalf("add: %v", asked)
		}
		approval := asked["approval_id"].(string)
		// Another person's call, other arguments or a made-up id do not use the approval.
		for _, other := range []struct {
			token string
			body  map[string]any
		}{
			{memberToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 1}, "approval_id": approval}},
			{ownerToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 2}, "approval_id": approval}},
			{ownerToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 1}, "approval_id": id.New().String()}},
		} {
			if answer := appCall(other.token, other.body); answer["status"] != "approval_required" {
				t.Fatalf("not approved: %v", answer)
			}
		}
		if fake.toolCalls("add") != 0 {
			t.Fatal("add ran without a yes")
		}
		// The caller's yes runs it once.
		if done := appCall(ownerToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 1},
			"approval_id": approval}); done["status"] != "ok" {
			t.Fatalf("approved: %v", done)
		}
		if again := appCall(ownerToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 1},
			"approval_id": approval}); again["status"] != "approval_required" || fake.toolCalls("add") != 1 {
			t.Fatalf("used twice: %v", again)
		}
		// A "yes" in the thread counts as for the agent's own calls (the same approval path).
		if asked := appCall(ownerToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 3}}); asked["status"] != "approval_required" {
			t.Fatalf("ask: %v", asked)
		}
		must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", ownerToken,
			map[string]any{"body": "yes", "thread_root_id": root, "nonce": "n2"}))(200, "yes")
		if done := appCall(ownerToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 3}}); done["status"] != "ok" ||
			fake.toolCalls("add") != 2 {
			t.Fatalf("yes in the thread: %v", done)
		}

		// The caller's "Always allow" rule (approval_policy.go) also lets the app's later calls of that tool run.
		asked = appCall(ownerToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 4}})
		if asked["status"] != "approval_required" || asked["always_allow"] == nil || !strings.HasSuffix(asked["always_allow"].(string), ": add") {
			t.Fatalf("ask with a rule offer: %v", asked)
		}
		must(c.call("POST", ws+"/agent/approvals/rules", ownerToken,
			map[string]any{"approval_id": asked["approval_id"]}))(200, "always allow")
		if done := appCall(ownerToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 5}}); done["status"] != "ok" ||
			fake.toolCalls("add") != 3 {
			t.Fatalf("always allow: %v", done)
		}
		// It is the caller's own rule: another member is still asked.
		if asked := appCall(memberToken, map[string]any{"name": "add", "arguments": map[string]any{"n": 6}}); asked["status"] != "approval_required" {
			t.Fatalf("member with the owner's rule: %v", asked)
		}

		// Each app call is audited as the caller, marked as from the app.
		rows, err := database.Pool().QueryContext(ctx, "SELECT metadata_json FROM audit_events "+
			"WHERE action = 'agent_integration.call' AND actor_id = $1", owner)
		if err != nil {
			t.Fatal(err)
		}
		fromApp := 0
		for rows.Next() {
			var text string
			if err := rows.Scan(&text); err != nil {
				t.Fatal(err)
			}
			var metadata map[string]any
			_ = json.Unmarshal([]byte(text), &metadata)
			if metadata["source"] == "mcp_app" {
				if metadata["view_id"] != view {
					t.Fatalf("audit: %v", metadata)
				}
				fromApp++
			}
		}
		rows.Close()
		if fromApp != 4 {
			t.Fatalf("app calls audited: %d", fromApp)
		}

		// The integration's roles hold for app calls: a member is refused once members are left out.
		if read := appCall(memberToken, map[string]any{"name": "peek"}); read["status"] != "ok" {
			t.Fatalf("member peek: %v", read)
		}
		must(c.call("PATCH", ws+"/agent-integrations/"+integration, ownerToken,
			map[string]any{"allowed_roles": []string{"owner", "admin"}}))(200, "roles")
		if refused := appCall(memberToken, map[string]any{"name": "peek"}); refused["status"] != "refused" {
			t.Fatalf("member after roles: %v", refused)
		}
		// A removed integration ends the app.
		if status, body := c.call("DELETE", ws+"/agent-integrations/"+integration, ownerToken, nil); status != 204 {
			t.Fatalf("remove: %d %v", status, body)
		}
		if status, _ := c.call("GET", ws+"/mcp-apps/"+view, ownerToken, nil); status != 404 {
			t.Fatalf("after removal: %d", status)
		}
	})
}
