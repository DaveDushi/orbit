package agent_test

// Connectors (connectors.go) over HTTP, with the fake OAuth MCP server of signin_flow_test.go: each person's own
// sign-in serves only their runs, an ended one asks only its owner to reconnect, members cannot touch the team's
// sign-in or the agents, the catalog adds a bundle once, and the agent's connect card says what to post.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestConnectorsPersonalSignInsStayEachPersons(t *testing.T) {
	t.Setenv("ORBIT_AGENT_INTEGRATION_TEST_HOSTS", "127.0.0.1")
	testdb.EachBackendNamed(t, "go_connectors_", func(t *testing.T, database *db.Database) {
		fake := &fakeOAuthMCP{}
		mcpServer := httptest.NewServer(fake)
		t.Cleanup(mcpServer.Close)
		fake.base = mcpServer.URL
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
		chat.AgentCardOwner = agent.CardOwner
		chat.AgentCardThreadKey = agent.AgentThreadKey
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}

		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspace, member, "member")
		ownerToken, memberToken := testdb.Session(t, database, owner), testdb.Session(t, database, member)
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
		noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		callback := func(authorize, code, token string) string {
			t.Helper()
			parsed, err := url.Parse(authorize)
			if err != nil {
				t.Fatal(err)
			}
			request, _ := http.NewRequest("GET", server.URL+agent.MCPCallbackPath+"?code="+code+"&state="+
				url.QueryEscape(parsed.Query().Get("state")), nil)
			request.Header.Set("Authorization", "Bearer "+token)
			response, err := noRedirect.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			return response.Header.Get("Location")
		}
		count := func(query string, args ...any) int {
			t.Helper()
			var n int
			if err := database.Pool().QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}

		// A server where each person signs in with their own account.
		integration := must(c.call("POST", ws+"/agent-integrations", ownerToken, map[string]any{"kind": "mcp",
			"name": "CRM", "url": mcpServer.URL + "/mcp", "connect_mode": "personal"}))(201, "create")["id"].(string)
		connected := "/settings/connectors?integration=" + integration + "&connect=connected"

		// The member connects their own account (code-1, token a1); the tools are read with it, the first time.
		start := must(c.call("POST", ws+"/connectors/"+integration+"/connect", memberToken,
			map[string]any{"scope": "personal"}))(200, "member connect")
		fake.set("a1", "")
		if where := callback(start["authorize_url"].(string), "code-1", memberToken); where != connected {
			t.Fatalf("member callback: %s", where)
		}
		must(c.call("PATCH", ws+"/agent-integrations/"+integration, ownerToken,
			map[string]any{"enabled_tools": []string{"whoami"}}))(200, "tools")
		// The member's own sign-in is not the team's, and nobody else's.
		if count("SELECT COUNT(*) FROM agent_integrations WHERE id = $1 AND oauth_sealed_connection IS NOT NULL", integration) != 0 ||
			count("SELECT COUNT(*) FROM agent_integration_user_connections WHERE integration_id = $1 AND user_id = $2",
				integration, member) != 1 {
			t.Fatal("the member's sign-in went to the wrong place")
		}
		list := must(c.call("GET", ws+"/connectors", memberToken, nil))(200, "member list")
		item := list["items"].([]any)[0].(map[string]any)
		if item["mine"] == nil || item["team"] != nil || item["connect_mode"] != "personal" || list["can_manage"] != false ||
			item["agent_ids"] != nil {
			t.Fatalf("member list: %v", list)
		}
		if own := must(c.call("GET", ws+"/connectors", ownerToken, nil))(200, "owner list")["items"].([]any)[0].(map[string]any); own["mine"] != nil {
			t.Fatalf("the owner sees the member's sign-in as theirs: %v", own)
		}

		// Runs: a thread in a channel.
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		channel := must(c.call("POST", ws+"/chat/conversations", ownerToken,
			map[string]any{"name": "Sales", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		root := must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", ownerToken,
			map[string]any{"body": "who am I in the CRM?", "nonce": "n1"}))(200, "root")["result"].(map[string]any)["id"].(string)
		run := func(driver any) string {
			t.Helper()
			must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
				"conversation_id": channel, "root_message_id": root, "status": "running", "driver_user_id": driver,
				"waiting_for_user_id": nil}))(204, "thread")
			return must(c.call("POST", "/api/internal/agent/sessions", secret,
				map[string]any{"user_id": driver, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
		}
		call := func(token string) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/call", token, map[string]any{"tool": "crm__whoami",
				"arguments": map[string]any{}, "conversation_id": channel, "root_message_id": root}))(200, "call")
		}
		if answer := call(run(member)); answer["status"] != "ok" {
			t.Fatalf("member call: %v", answer)
		}
		// The owner has no sign-in of their own: never the member's. They may connect their own.
		answer := call(run(owner))
		if answer["status"] != "sign_in_required" || answer["scope"] != "personal" || answer["can_sign_in"] != true ||
			answer["reconnect"] != false {
			t.Fatalf("owner without a sign-in: %v", answer)
		}

		// The owner connects (a2). The member's a1 is refused and its refresh too: only the member must reconnect.
		start = must(c.call("POST", ws+"/connectors/"+integration+"/connect", ownerToken,
			map[string]any{"scope": "personal"}))(200, "owner connect")
		fake.set("a2", "")
		if where := callback(start["authorize_url"].(string), "code-2", ownerToken); where != connected {
			t.Fatalf("owner callback: %s", where)
		}
		ownerRun := run(owner)
		if answer := call(ownerRun); answer["status"] != "ok" {
			t.Fatalf("owner call: %v", answer)
		}
		answer = call(run(member))
		if answer["status"] != "sign_in_required" || answer["reconnect"] != true || answer["scope"] != "personal" {
			t.Fatalf("member reconnect: %v", answer)
		}
		if count("SELECT COUNT(*) FROM agent_integration_user_connections WHERE oauth_invalid_at IS NOT NULL AND user_id = $1", member) != 1 ||
			count("SELECT COUNT(*) FROM agent_integration_user_connections WHERE oauth_invalid_at IS NOT NULL AND user_id = $1", owner) != 0 {
			t.Fatal("the wrong sign-in was marked")
		}
		if answer := call(run(owner)); answer["status"] != "ok" {
			t.Fatalf("owner after the member's refusal: %v", answer)
		}

		// Members never touch the team's sign-in or the agents.
		if status, body := c.call("POST", ws+"/connectors/"+integration+"/connect", memberToken,
			map[string]any{"scope": "team"}); status != 422 {
			t.Fatalf("team connect of a personal connector: %d %v", status, body)
		}
		must(c.call("PATCH", ws+"/agent-integrations/"+integration, ownerToken, map[string]any{"connect_mode": "either"}))(200, "either")
		if status, body := c.call("POST", ws+"/connectors/"+integration+"/connect", memberToken,
			map[string]any{"scope": "team"}); status != 403 {
			t.Fatalf("member team connect: %d %v", status, body)
		}
		if status, _, _ := c.raw("DELETE", ws+"/connectors/"+integration+"/connection?scope=team", memberToken, nil); status != 403 {
			t.Fatalf("member team disconnect: %d", status)
		}
		if status, body := c.call("PUT", ws+"/connectors/"+integration+"/agents", memberToken,
			map[string]any{"agent_ids": []string{}}); status != 403 {
			t.Fatalf("member agents: %d %v", status, body)
		}
		// An agent session never reaches Connectors.
		if status, _, _ := c.raw("GET", ws+"/connectors", ownerRun, nil); status != 403 {
			t.Fatalf("agent session: %d", status)
		}

		// The agent's connect card: connected, a catalog entry (only owners and admins can add it), unknown.
		connectCard := func(token, connector string) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/connect-card", token, map[string]any{"connector": connector,
				"conversation_id": channel, "root_message_id": root}))(200, "connect card "+connector)
		}
		ownerRun = run(owner)
		if card := connectCard(ownerRun, "crm"); card["status"] != "connected" || card["scope"] != "personal" {
			t.Fatalf("connected: %v", card)
		}
		if card := connectCard(ownerRun, "Klaviyo"); card["status"] != "catalog" || card["catalog_id"] != "klaviyo" ||
			card["can_add"] != true {
			t.Fatalf("catalog for an owner: %v", card)
		}
		memberRun := run(member)
		if card := connectCard(memberRun, "klaviyo"); card["status"] != "catalog" || card["can_add"] != false {
			t.Fatalf("catalog for a member: %v", card)
		}
		if card := connectCard(memberRun, "CRM"); card["status"] != "sign_in_required" || card["reconnect"] != true {
			t.Fatalf("member's ended sign-in: %v", card)
		}
		if card := connectCard(memberRun, "nothing like it"); card["status"] != "not_found" {
			t.Fatalf("unknown: %v", card)
		}

		// The default agent may not use it any more: Orbit refuses the call.
		must(c.call("PUT", ws+"/connectors/"+integration+"/agents", ownerToken, map[string]any{"agent_ids": []string{}}))(204, "agents off")
		if status, body := c.call("POST", ws+"/agent-tools/call", run(owner), map[string]any{"tool": "crm__whoami",
			"arguments": map[string]any{}, "conversation_id": channel, "root_message_id": root}); status != 403 {
			t.Fatalf("agent not allowed: %d %v", status, body)
		}
		must(c.call("PUT", ws+"/connectors/"+integration+"/agents", ownerToken, map[string]any{"agent_ids": []string{"default"}}))(204, "agents on")
		// A custom agent with no connector yet lacks use_integration; turning it on here gives it the tool (the agent
		// dialog's tick boxes did, and they are gone).
		writer := must(c.call("POST", ws+"/agents", ownerToken, map[string]any{"name": "Writer", "tools": []string{"memory_recall"}}))(200, "custom agent")
		if tools := writer["tools"].([]any); slices.Contains(tools, any("use_integration")) {
			t.Fatalf("a new agent has the tool: %v", tools)
		}
		must(c.call("PUT", ws+"/connectors/"+integration+"/agents", ownerToken,
			map[string]any{"agent_ids": []string{"default", writer["user_id"].(string)}}))(204, "custom agent on")
		var tools string
		if err := database.Pool().QueryRowContext(ctx, "SELECT tools FROM agent_profiles WHERE id = $1", writer["id"]).Scan(&tools); err != nil ||
			!strings.Contains(tools, `"use_integration"`) || !strings.Contains(tools, `"memory_recall"`) {
			t.Fatalf("tools after the switch: %q %v", tools, err)
		}
		if status, body := c.call("PUT", ws+"/connectors/"+integration+"/agents", ownerToken,
			map[string]any{"agent_ids": []string{"01990000-0000-7000-8000-000000000000"}}); status != 422 {
			t.Fatalf("an unknown agent: %d %v", status, body)
		}

		// The team's only now: every person's own sign-in goes.
		must(c.call("PATCH", ws+"/agent-integrations/"+integration, ownerToken, map[string]any{"connect_mode": "team"}))(200, "team")
		if n := count("SELECT COUNT(*) FROM agent_integration_user_connections WHERE integration_id = $1", integration); n != 0 {
			t.Fatalf("personal sign-ins left: %d", n)
		}

		// The catalog: members read it, only owners and admins add; a bundle once, one integration per server.
		must(c.call("GET", ws+"/connectors/catalog", memberToken, nil))(200, "catalog")
		if status, _ := c.call("POST", ws+"/connectors/catalog/cloudflare", memberToken, nil); status != 403 {
			t.Fatalf("member adds: %d", status)
		}
		added := must(c.call("POST", ws+"/connectors/catalog/cloudflare", ownerToken, nil))(200, "add")["items"].([]any)
		again := must(c.call("POST", ws+"/connectors/catalog/cloudflare", ownerToken, nil))(200, "add again")["items"].([]any)
		if len(added) != 2 || len(again) != 2 || added[0].(map[string]any)["id"] != again[0].(map[string]any)["id"] ||
			added[1].(map[string]any)["catalog_id"] != "cloudflare" || added[1].(map[string]any)["connect_mode"] != "team" {
			t.Fatalf("bundle: %v %v", added, again)
		}
		if status, _ := c.call("POST", ws+"/connectors/catalog/tiktok", ownerToken, map[string]any{"connect_mode": "personal"}); status != 422 {
			t.Fatalf("a mode the entry does not have: %d", status)
		}
	})
}
