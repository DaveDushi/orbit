package agent_test

// The Google Analytics connector (oauth_apps.go) over HTTP, with a fake Google: no client registration, its protected
// resource metadata names the issuer with a trailing slash and two scopes, and its token endpoint takes only the
// workspace's own client. Owners and admins set the app up; each person signs in with their own account and asks for
// the read-only scope only; refreshes use the saved client (a new secret applies at once); an ungranted scope saves
// nothing; the secret never shows in an answer or a log.

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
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

const (
	readonlyScope = "https://www.googleapis.com/auth/analytics.readonly"
	fullScope     = "https://www.googleapis.com/auth/analytics"
	googleClient  = "1234-abc.apps.googleusercontent.com"
)

// fakeGoogle is Google's authorization server and the GA MCP server in one.
type fakeGoogle struct {
	mu        sync.Mutex
	base      string
	secret    string            // the client secret the token endpoint takes
	access    map[string]string // valid access token → person (code suffix)
	refreshes int
	issued    int
}

func (f *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	writeJSON := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	switch r.URL.Path {
	case "/.well-known/oauth-protected-resource/mcp/v1":
		writeJSON(200, map[string]any{"resource": f.base + "/mcp/v1", "authorization_servers": []string{f.base + "/"},
			"scopes_supported": []string{readonlyScope, fullScope}, "bearer_methods_supported": []string{"header"}})
	case "/.well-known/oauth-authorization-server":
		// No registration_endpoint, no client ID metadata documents.
		writeJSON(200, map[string]any{"issuer": f.base, "authorization_endpoint": f.base + "/o/oauth2/v2/auth",
			"token_endpoint": f.base + "/token", "code_challenge_methods_supported": []string{"plain", "S256"},
			"response_types_supported":              []string{"code"},
			"token_endpoint_auth_methods_supported": []string{"client_secret_post", "client_secret_basic"}})
	case "/token":
		_ = r.ParseForm()
		if r.Form.Get("client_id") != googleClient || r.Form.Get("client_secret") != f.secret {
			writeJSON(401, map[string]any{"error": "invalid_client"})
			return
		}
		f.issued++
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			person, ok := strings.CutPrefix(r.Form.Get("code"), "code-")
			if !ok {
				writeJSON(400, map[string]any{"error": "invalid_grant"})
				return
			}
			scope := readonlyScope
			if person == "untick" {
				scope = "openid"
			}
			token := "at-" + person + "-" + strconv.Itoa(f.issued)
			f.access[token] = person
			// expires_in under Orbit's renew margin: every call refreshes.
			writeJSON(200, map[string]any{"access_token": token, "expires_in": 30, "refresh_token": "rt-" + person,
				"scope": scope, "token_type": "Bearer"})
		case "refresh_token":
			person, ok := strings.CutPrefix(r.Form.Get("refresh_token"), "rt-")
			if !ok {
				writeJSON(400, map[string]any{"error": "invalid_grant"})
				return
			}
			f.refreshes++
			token := "at-" + person + "-" + strconv.Itoa(f.issued)
			f.access[token] = person
			// Google sends no new refresh token.
			writeJSON(200, map[string]any{"access_token": token, "expires_in": 30, "scope": readonlyScope,
				"token_type": "Bearer"})
		}
	case "/mcp/v1":
		if r.Method == http.MethodDelete {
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
				"serverInfo": map[string]any{"name": "StatelessServer", "version": "ESF"}})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			reply(map[string]any{"tools": []any{map[string]any{"name": "run_report", "description": "A report.",
				"inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true}}}})
		case "tools/call":
			person, ok := f.access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
			if !ok {
				w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+f.base+`/.well-known/oauth-protected-resource/mcp/v1"`)
				writeJSON(401, map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": map[string]any{
					"content": []any{map[string]any{"type": "text", "text": "missing credential"}}, "isError": true}})
				return
			}
			reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": "report of " + person}}})
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestGoogleAnalyticsWithTheWorkspacesOAuthApp(t *testing.T) {
	t.Setenv("ORBIT_AGENT_INTEGRATION_TEST_HOSTS", "127.0.0.1")
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	testdb.EachBackendNamed(t, "go_oauth_apps_", func(t *testing.T, database *db.Database) {
		google := &fakeGoogle{secret: "GOCSPX-first-secret", access: map[string]string{}}
		googleServer := httptest.NewServer(google)
		t.Cleanup(googleServer.Close)
		google.base = googleServer.URL
		t.Cleanup(agent.SetOAuthAppIssuer("google", googleServer.URL))
		t.Cleanup(agent.SetCatalogServerURL("google_analytics", googleServer.URL+"/mcp/v1"))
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
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspace, member, "member")
		ownerToken, memberToken := testdb.Session(t, database, owner), testdb.Session(t, database, member)
		ws := "/api/v1/workspaces/" + workspace.String()
		var answers strings.Builder
		must := func(status int, body map[string]any) func(int, string) map[string]any {
			return func(want int, what string) map[string]any {
				t.Helper()
				if status != want {
					t.Fatalf("%s: %d %v", what, status, body)
				}
				data, _ := json.Marshal(body)
				answers.Write(data)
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
				url.QueryEscape(parsed.Query().Get("state"))+"&iss="+url.QueryEscape(googleServer.URL), nil)
			request.Header.Set("Authorization", "Bearer "+token)
			response, err := noRedirect.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			return response.Header.Get("Location")
		}

		// The owner adds Google Analytics: each person connects their own account.
		added := must(c.call("POST", ws+"/connectors/catalog/google_analytics", ownerToken, nil))(200, "add")["items"].([]any)
		integration := added[0].(map[string]any)["id"].(string)
		if added[0].(map[string]any)["connect_mode"] != "personal" {
			t.Fatalf("mode: %v", added[0])
		}
		connectedPage := "/settings/connectors?integration=" + integration + "&connect="

		// Without the app, the sign-in cannot start, and says where to set it up.
		start := must(c.call("POST", ws+"/connectors/"+integration+"/connect", memberToken,
			map[string]any{"scope": "personal"}))(200, "connect without app")
		if start["ok"] != false || !strings.Contains(start["detail"].(string), "Set up Google sign-in") {
			t.Fatalf("no app: %v", start)
		}

		// Only owners and admins set it up; a value that is not a Google client ID is refused.
		app := map[string]any{"client_id": " " + googleClient + " ", "client_secret": google.secret}
		if status, body := c.call("PUT", ws+"/connectors/oauth-apps/google", memberToken, app); status != 403 {
			t.Fatalf("member sets the app: %d %v", status, body)
		}
		if status, body := c.call("PUT", ws+"/connectors/oauth-apps/google", ownerToken,
			map[string]any{"client_id": "my-project", "client_secret": "x"}); status != 422 {
			t.Fatalf("a wrong client ID: %d %v", status, body)
		}
		if status, body := c.call("PUT", ws+"/connectors/oauth-apps/nope", ownerToken, app); status != 404 {
			t.Fatalf("unknown app: %d %v", status, body)
		}
		if status, _, _ := c.raw("PUT", ws+"/connectors/oauth-apps/google", ownerToken, app); status != 204 {
			t.Fatalf("set the app: %d", status)
		}
		apps := must(c.call("GET", ws+"/connectors/oauth-apps", memberToken, nil))(200, "member apps")["items"].([]any)
		seen := apps[0].(map[string]any)
		if seen["id"] != "google" || seen["configured"] != true || seen["client_id"] != nil ||
			seen["redirect_uri"] != "https://orbit.test"+agent.MCPCallbackPath {
			t.Fatalf("member apps: %v", seen)
		}
		seen = must(c.call("GET", ws+"/connectors/oauth-apps", ownerToken, nil))(200, "owner apps")["items"].([]any)[0].(map[string]any)
		if seen["client_id"] != googleClient {
			t.Fatalf("owner apps: %v", seen)
		}

		// The member signs in: the workspace's client, the read-only scopes of every Google connector (one sign-in for
		// all), offline access with consent.
		start = must(c.call("POST", ws+"/connectors/"+integration+"/connect", memberToken,
			map[string]any{"scope": "personal"}))(200, "member connect")
		authorize, _ := url.Parse(start["authorize_url"].(string))
		query := authorize.Query()
		if authorize.Path != "/o/oauth2/v2/auth" || query.Get("client_id") != googleClient || query.Get("scope") != "openid email "+readonlyScope+
			" https://www.googleapis.com/auth/webmasters.readonly https://www.googleapis.com/auth/youtube.readonly "+
			"https://www.googleapis.com/auth/yt-analytics.readonly" || query.Get("include_granted_scopes") != "true" ||
			query.Get("access_type") != "offline" || query.Get("prompt") != "consent" ||
			query.Get("code_challenge_method") != "S256" || query.Get("redirect_uri") != "https://orbit.test"+agent.MCPCallbackPath {
			t.Fatalf("authorize URL: %s", authorize)
		}
		if strings.Contains(start["authorize_url"].(string), "GOCSPX") {
			t.Fatal("the secret is in the authorize URL")
		}
		if where := callback(start["authorize_url"].(string), "code-member", memberToken); where != connectedPage+"connected" {
			t.Fatalf("member callback: %s", where)
		}
		must(c.call("PATCH", ws+"/agent-integrations/"+integration, ownerToken,
			map[string]any{"enabled_tools": []string{"run_report"}}))(200, "tools")

		// A person who unticks the scope on Google's page connects nothing.
		start = must(c.call("POST", ws+"/connectors/"+integration+"/connect", ownerToken,
			map[string]any{"scope": "personal"}))(200, "owner connect")
		if where := callback(start["authorize_url"].(string), "code-untick", ownerToken); where != connectedPage+"scope" {
			t.Fatalf("ungranted scope: %s", where)
		}
		var n int
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_integration_user_connections "+
			"WHERE integration_id = $1", integration).Scan(&n); err != nil || n != 1 {
			t.Fatalf("connections: %d %v", n, err)
		}

		// Runs: each call refreshes (the token lives 30 s) and reports as the driver.
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		channel := must(c.call("POST", ws+"/chat/conversations", ownerToken,
			map[string]any{"name": "Marketing", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		root := must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", ownerToken,
			map[string]any{"body": "visits last week?", "nonce": "n1"}))(200, "root")["result"].(map[string]any)["id"].(string)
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
			return must(c.call("POST", ws+"/agent-tools/call", token, map[string]any{"tool": "google_analytics__run_report",
				"arguments": map[string]any{}, "conversation_id": channel, "root_message_id": root}))(200, "call")
		}
		answer := call(run(member))
		if answer["status"] != "ok" || !strings.Contains(asJSON(answer), "report of member") || google.refreshes == 0 {
			t.Fatalf("member call: %v (refreshes %d)", answer, google.refreshes)
		}
		// The owner has no sign-in of their own: never the member's.
		if answer := call(run(owner)); answer["status"] != "sign_in_required" || answer["scope"] != "personal" {
			t.Fatalf("owner without a sign-in: %v", answer)
		}

		// A new secret applies at once to the saved sign-ins.
		google.mu.Lock()
		google.secret = "GOCSPX-second-secret"
		google.mu.Unlock()
		app["client_secret"] = google.secret
		if status, _, _ := c.raw("PUT", ws+"/connectors/oauth-apps/google", ownerToken, app); status != 204 {
			t.Fatalf("rotate: %d", status)
		}
		if answer := call(run(member)); answer["status"] != "ok" {
			t.Fatalf("after the new secret: %v", answer)
		}

		// Without the app, the next refresh ends the sign-in: only its owner must reconnect.
		if status, _, _ := c.raw("DELETE", ws+"/connectors/oauth-apps/google", memberToken, nil); status != 403 {
			t.Fatalf("member deletes the app: %d", status)
		}
		if status, _, _ := c.raw("DELETE", ws+"/connectors/oauth-apps/google", ownerToken, nil); status != 204 {
			t.Fatalf("delete the app: %d", status)
		}
		if answer := call(run(member)); answer["status"] != "sign_in_required" || answer["reconnect"] != true {
			t.Fatalf("after the app went: %v", answer)
		}

		// The secret never shows in an answer or a log.
		for _, leaked := range []string{"GOCSPX-first-secret", "GOCSPX-second-secret", "rt-member"} {
			if strings.Contains(answers.String(), leaked) || strings.Contains(logs.String(), leaked) {
				t.Fatalf("%s leaked", leaked)
			}
		}
	})
}

func asJSON(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}
