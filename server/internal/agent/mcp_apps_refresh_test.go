package agent_test

// A snapshot without app links (Test ran before MCP Apps, or the server added its apps later): the agent's call reads
// the links again and shows the app, without a new Test. The fake server has the shape of a real one (Wellrox
// Product Development, 2026-12-07): both _meta.ui.resourceUri and the flat _meta["ui/resourceUri"], an `execution`
// field, no Mcp-Session-Id, and a resource with empty CSP lists.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const workspaceAppURI = "ui://wellrox-product-development/workspace.html"

// laterAppMCP lists list_products (read-only) and create_product (a write); with apps, list_products links to the
// workspace app and its description changes too.
type laterAppMCP struct {
	mu       sync.Mutex
	withApps bool
	lists    int
	reads    int
}

func (f *laterAppMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete || refusesModern(w, r) {
		return
	}
	var message map[string]any
	_ = json.NewDecoder(r.Body).Decode(&message)
	reply := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": result})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	object := map[string]any{"type": "object"}
	execution := map[string]any{"taskSupport": "forbidden"}
	switch message["method"] {
	case "initialize":
		reply(map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{},
			"resources": map[string]any{}}, "serverInfo": map[string]any{"name": "products", "version": "1"}})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		f.lists++
		list := map[string]any{"name": "list_products", "title": "List products", "description": "List products.",
			"inputSchema": object, "annotations": map[string]any{"readOnlyHint": true}, "execution": execution}
		if f.withApps {
			list["description"] = "List products, now in an app."
			list["_meta"] = map[string]any{"ui": map[string]any{"resourceUri": workspaceAppURI},
				"ui/resourceUri": workspaceAppURI}
		}
		reply(map[string]any{"tools": []any{list, map[string]any{"name": "create_product", "description": "Create.",
			"inputSchema": object, "annotations": map[string]any{"readOnlyHint": false}, "execution": execution}}})
	case "resources/read":
		f.reads++
		params, _ := message["params"].(map[string]any)
		reply(map[string]any{"contents": []any{map[string]any{"uri": params["uri"], "mimeType": "text/html;profile=mcp-app",
			"text": appHTML, "_meta": map[string]any{"ui": map[string]any{
				"csp": map[string]any{"connectDomains": []any{}, "resourceDomains": []any{}}}}}}})
	case "tools/call":
		reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": "2 products"}},
			"structuredContent": map[string]any{"products": []any{}}})
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func TestAnAppAddedAfterTheTestShowsWithoutANewTest(t *testing.T) {
	t.Setenv("ORBIT_AGENT_INTEGRATION_TEST_HOSTS", "127.0.0.1")
	testdb.EachBackendNamed(t, "go_mcp_app_links_", func(t *testing.T, database *db.Database) {
		fake := &laterAppMCP{}
		mcpServer := httptest.NewServer(fake)
		t.Cleanup(mcpServer.Close)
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

		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		ownerToken := testdb.Session(t, database, owner)
		ws := "/api/v1/workspaces/" + workspace.String()
		integration := must(c.call("POST", ws+"/agent-integrations", ownerToken,
			map[string]any{"kind": "mcp", "name": "Products", "url": mcpServer.URL + "/mcp"}))(201, "create")["id"].(string)
		// The admin's Test sees no app yet.
		if tested := must(c.call("POST", ws+"/agent-integrations/"+integration+"/test", ownerToken, nil))(200,
			"test"); tested["ok"] != true {
			t.Fatalf("test: %v", tested)
		}
		snapshot := func() (string, int64) {
			t.Helper()
			var tools string
			var checked int64
			if err := database.Pool().QueryRowContext(context.Background(), "SELECT tools, tools_checked_at "+
				"FROM agent_integrations WHERE id = $1", integration).Scan(&tools, &checked); err != nil {
				t.Fatal(err)
			}
			return tools, checked
		}
		before, checkedBefore := snapshot()

		// The server adds its app later.
		fake.mu.Lock()
		fake.withApps = true
		fake.mu.Unlock()

		status, body := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		must(status, body)(200, "inputs")
		channel := must(c.call("POST", ws+"/chat/conversations", ownerToken,
			map[string]any{"name": "Products", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		root := must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", ownerToken,
			map[string]any{"body": "list the products", "nonce": "n1"}))(200, "root")["result"].(map[string]any)["id"].(string)
		must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": channel, "root_message_id": root, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil}))(204, "thread")
		token := must(c.call("POST", "/api/internal/agent/sessions", secret,
			map[string]any{"user_id": owner, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
		agentCall := func() {
			t.Helper()
			if result := must(c.call("POST", ws+"/agent-tools/call", token, map[string]any{"tool": "products__list_products",
				"arguments": map[string]any{}, "conversation_id": channel, "root_message_id": root}))(200,
				"agent call"); result["status"] != "ok" {
				t.Fatalf("agent call: %v", result)
			}
		}
		apps := func() int {
			t.Helper()
			page := must(c.call("GET", ws+"/chat/threads/"+root, ownerToken, nil))(200, "thread")
			count := 0
			for _, item := range page["items"].([]any) {
				if blocks, _ := item.(map[string]any)["blocks"].([]any); len(blocks) > 0 &&
					blocks[0].(map[string]any)["type"] == "mcp_app" {
					count++
				}
			}
			return count
		}

		agentCall()
		if count := apps(); count != 1 || fake.reads != 1 || fake.lists != 2 {
			t.Fatalf("first call: %d apps, %d reads, %d lists", count, fake.reads, fake.lists)
		}
		// Only the app link is new in the snapshot: the description stays the one the admin tested, and the
		// time of the last Test does not move.
		after, checkedAfter := snapshot()
		var tools []map[string]any
		_ = json.Unmarshal([]byte(after), &tools)
		ui, _ := tools[0]["ui"].(map[string]any)
		if after == before || checkedAfter != checkedBefore || ui["resourceUri"] != workspaceAppURI ||
			tools[0]["description"] != "List products." || tools[1]["ui"] != nil {
			t.Fatalf("snapshot: %s", after)
		}
		// In the same hour, a call does not read the tools again.
		agentCall()
		if count := apps(); count != 2 || fake.lists != 2 {
			t.Fatalf("second call: %d apps, %d lists", count, fake.lists)
		}
	})
}
