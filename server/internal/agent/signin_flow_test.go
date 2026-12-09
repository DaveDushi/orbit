package agent_test

// The sign-in card in the thread (signin.go) over HTTP, with a fake MCP server that uses OAuth: a refused token is
// renewed first; only a refused refresh asks the driver to sign in; the card's sign-in is bound to the driver, the
// integration and the browser session; after it, the driver's run in the thread goes on.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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

// fakeOAuthMCP is an MCP server whose only accepted token is valid, with its OAuth metadata, registration and
// token endpoints. Codes are "code-<n>"; each gives the access token "a<n>". A refresh gives refreshTo, or 400 when
// it is empty.
type fakeOAuthMCP struct {
	mu        sync.Mutex
	base      string
	valid     string
	refreshTo string
}

func (f *fakeOAuthMCP) set(valid, refreshTo string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.valid, f.refreshTo = valid, refreshTo
}

func (f *fakeOAuthMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	valid, refreshTo := f.valid, f.refreshTo
	f.mu.Unlock()
	writeJSON := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	switch r.URL.Path {
	case "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource":
		writeJSON(200, map[string]any{"resource": f.base + "/mcp", "authorization_servers": []string{f.base}})
	case "/.well-known/oauth-authorization-server":
		writeJSON(200, map[string]any{"issuer": f.base, "authorization_endpoint": f.base + "/authorize",
			"token_endpoint": f.base + "/token", "registration_endpoint": f.base + "/register",
			"code_challenge_methods_supported": []string{"S256"}, "response_types_supported": []string{"code"},
			"token_endpoint_auth_methods_supported": []string{"none"}})
	case "/register":
		writeJSON(201, map[string]any{"client_id": "orbit-client"})
	case "/token":
		_ = r.ParseForm()
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			code, ok := strings.CutPrefix(r.Form.Get("code"), "code-")
			if !ok {
				writeJSON(400, map[string]any{"error": "invalid_grant"})
				return
			}
			writeJSON(200, map[string]any{"access_token": "a" + code, "refresh_token": "r" + code, "token_type": "Bearer"})
		case "refresh_token":
			if refreshTo == "" {
				writeJSON(400, map[string]any{"error": "invalid_grant"})
				return
			}
			writeJSON(200, map[string]any{"access_token": refreshTo, "token_type": "Bearer"})
		}
	case "/mcp":
		if r.Method == http.MethodDelete {
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+valid || valid == "" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+f.base+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if refusesModern(w, r) {
			return
		}
		var message map[string]any
		_ = json.NewDecoder(r.Body).Decode(&message)
		reply := func(result any) {
			writeJSON(200, map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": result})
		}
		switch message["method"] {
		case "initialize":
			reply(map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "crm", "version": "1"}})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			reply(map[string]any{"tools": []any{map[string]any{"name": "whoami", "description": "Who signed in.",
				"inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true}}}})
		case "tools/call":
			reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": "signed in with " + valid}}})
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestSignInCardAsksTheDriverAndTheRunGoesOn(t *testing.T) {
	t.Setenv("ORBIT_AGENT_INTEGRATION_TEST_HOSTS", "127.0.0.1")
	testdb.EachBackendNamed(t, "go_signin_card_", func(t *testing.T, database *db.Database) {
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
		admin, member := testdb.User(t, database, "admin@example.com"), testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspace, admin, "admin")
		testdb.Member(t, database, workspace, member, "member")
		ownerToken, adminToken, memberToken := testdb.Session(t, database, owner), testdb.Session(t, database, admin),
			testdb.Session(t, database, member)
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
		// noRedirect is one GET that does not follow the answer's redirect: its Location.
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

		// The integration, connected in Settings (the shared sign-in, token a1), for every role.
		integration := must(c.call("POST", ws+"/agent-integrations", ownerToken,
			map[string]any{"kind": "mcp", "name": "CRM", "url": mcpServer.URL + "/mcp"}))(201, "create")["id"].(string)
		started := must(c.call("POST", ws+"/agent-integrations/"+integration+"/oauth", ownerToken, nil))(200, "connect")
		fake.set("a1", "")
		if where := callback(started["authorize_url"].(string), "code-1", ownerToken); where !=
			"/settings/agentic/workspace?agent_tool_connect=connected" {
			t.Fatalf("settings connect: %s", where)
		}
		must(c.call("PATCH", ws+"/agent-integrations/"+integration, ownerToken, map[string]any{
			"enabled_tools": []string{"whoami"}, "allowed_roles": []string{"owner", "admin", "member"}}))(200, "roles")

		// The first poll makes the agent's bot user. A thread in a channel, run by the owner.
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
		ownerRun := run(owner)
		if answer := call(ownerRun); answer["status"] != "ok" {
			t.Fatalf("first call: %v", answer)
		}

		// The server refuses a1: Orbit renews it with the refresh token, and the call works without a card.
		fake.set("a2", "a2")
		if answer := call(ownerRun); answer["status"] != "ok" {
			t.Fatalf("refreshed call: %v", answer)
		}
		// Now the refresh is refused too: the driver must sign in. Owners and admins can.
		fake.set("a3", "")
		answer := call(ownerRun)
		if answer["status"] != "sign_in_required" || answer["integration_id"] != integration ||
			answer["integration"] != "CRM" || answer["can_sign_in"] != true {
			t.Fatalf("sign in: %v", answer)
		}
		// The connection is marked: the next call asks at once, without a call to the server.
		if again := call(ownerRun); again["status"] != "sign_in_required" {
			t.Fatalf("again: %v", again)
		}
		// A member cannot connect the shared sign-in: the sidecar tells them to ask an admin.
		if answer := call(run(member)); answer["status"] != "sign_in_required" || answer["can_sign_in"] != false {
			t.Fatalf("member: %v", answer)
		}
		ownerRun = run(owner)

		// The card, as the sidecar posts it: it mentions the driver, and its nonce names the integration.
		postCard := func(body, nonce string) string {
			t.Helper()
			return must(c.call("POST", "/api/internal/agent/messages", secret, map[string]any{"workspace_id": workspace,
				"conversation_id": channel, "root_message_id": root, "body": body, "nonce": nonce}))(200, "card")["id"].(string)
		}
		card := postCard("<@"+owner.String()+"> To go on, sign in to **CRM**.", "signin:"+integration+":run1")
		forAdmin := postCard("<@"+admin.String()+"> To go on, sign in to **CRM**.", "signin:"+integration+":run2")
		otherIntegration := postCard("<@"+owner.String()+"> To go on, sign in to **CRM**.", "signin:01990000-0000-7000-8000-000000000000:x")
		start := func(token, messageID string) (int, map[string]any) {
			return c.call("POST", ws+"/agent-integrations/"+integration+"/oauth", token, map[string]any{"message_id": messageID})
		}
		// Only the driver the card mentions, only from a sign-in card of this integration, never a person's message.
		for name, attempt := range map[string]struct {
			token, message string
			status         int
		}{
			"another admin": {adminToken, card, 404}, "card of another integration": {ownerToken, otherIntegration, 404},
			"a person's message": {ownerToken, root, 404}, "not an id": {ownerToken, "x", 404},
			"a member": {memberToken, card, 403},
		} {
			if status, body := start(attempt.token, attempt.message); status != attempt.status {
				t.Errorf("%s: %d %v", name, status, body)
			}
		}
		// The admin's own card works for the admin; its state is not the owner's.
		adminStart := must(start(adminToken, forAdmin))(200, "admin start")
		if where := callback(adminStart["authorize_url"].(string), "code-9", ownerToken); where !=
			"/agent-sign-in?outcome=session" {
			t.Fatalf("another session: %s", where)
		}
		// That state is used up, even for its own session.
		if where := callback(adminStart["authorize_url"].(string), "code-9", adminToken); where !=
			"/settings/agentic/workspace?agent_tool_connect=expired" {
			t.Fatalf("used state: %s", where)
		}
		if n := count("SELECT COUNT(*) FROM agent_inputs WHERE kind = 'action'"); n != 0 {
			t.Fatalf("inputs before: %d", n)
		}

		// The driver signs in from the card: the page closes itself, and the run goes on as theirs in the thread.
		ownerStart := must(start(ownerToken, card))(200, "owner start")
		fake.set("a4", "")
		if where := callback(ownerStart["authorize_url"].(string), "code-4", ownerToken); where !=
			"/agent-sign-in?outcome=connected" {
			t.Fatalf("card connect: %s", where)
		}
		var (
			author, threadKey, cardMessage, action string
			rootID                                 *string
		)
		if err := database.Pool().QueryRowContext(ctx, "SELECT author_id, thread_key, root_message_id, card_message_id, "+
			"action FROM agent_inputs WHERE kind = 'action'").Scan(&author, &threadKey, &rootID, &cardMessage, &action); err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		_ = json.Unmarshal([]byte(action), &decoded)
		if author != owner.String() || threadKey != root || rootID == nil || *rootID != root || cardMessage != card ||
			decoded["type"] != "sign_in" || decoded["integration"] != "CRM" || decoded["slug"] != "crm" {
			t.Fatalf("input: %s %s %v %s %s", author, threadKey, rootID, cardMessage, action)
		}
		// No token in the input, the card or the audit.
		if strings.Contains(action, `"a4"`) || strings.Contains(action, `"r4"`) {
			t.Fatal(action)
		}
		// The card shows the driver it is done; the call works with the new sign-in.
		if status, _, sent := c.raw("GET", ws+"/chat/messages/"+card+"/actions", ownerToken, nil); status != 200 ||
			!strings.Contains(sent, `"element_id":"sign_in"`) {
			t.Fatalf("actions: %d %s", status, sent)
		}
		if answer := call(ownerRun); answer["status"] != "ok" {
			t.Fatalf("after sign-in: %v", answer)
		}
		if n := count("SELECT COUNT(*) FROM audit_events WHERE action = 'agent_integration.connect' " +
			"AND outcome = 'success' AND metadata_json LIKE '%\"from\":\"chat\"%'"); n != 1 {
			t.Fatalf("audit: %d", n)
		}
	})
}
