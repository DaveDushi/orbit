package agent_test

// Google tool sets (google_tools.go) over HTTP, with a fake Google: its authorization server, the GA Data MCP server
// and the REST APIs (GA Admin, YouTube Data and Analytics). Each person connects YouTube with their own account: no
// MCP server, so no protected resource metadata and no resource parameter; the sign-in asks for the read-only scopes,
// the account's email and include_granted_scopes. Tools with a wider scope (comments, edits) stay off until an admin
// turns them on, and only then does the sign-in ask for it. An edit asks the driver, then needs a reconnect with the
// new scope, then sends the whole snippet. GA gets the Admin tools on its MCP server's token. A person's token never
// serves another person; tokens and the secret never show in an answer or a log.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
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
	ytReadonly  = "https://www.googleapis.com/auth/youtube.readonly"
	ytAnalytics = "https://www.googleapis.com/auth/yt-analytics.readonly"
	ytForceSSL  = "https://www.googleapis.com/auth/youtube.force-ssl"
	scReadonly  = "https://www.googleapis.com/auth/webmasters.readonly"
)

// fakeGoogleAPIs is Google's authorization server, the GA Data MCP server and the REST APIs.
type fakeGoogleAPIs struct {
	mu       sync.Mutex
	base     string
	secret   string
	access   map[string]string   // access token → person
	scopes   map[string][]string // access token → granted scopes
	granted  map[string][]string // person → every scope granted so far (include_granted_scopes)
	codes    map[string][]string // code → scopes asked for
	issued   int
	requests []string // method path?query of each REST call
	puts     []map[string]any
}

func (f *fakeGoogleAPIs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	writeJSON := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	person, signedIn := f.access[token]
	has := func(scope string) bool { return slices.Contains(f.scopes[token], scope) }
	rest := func(scope string) bool {
		f.requests = append(f.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		if !signedIn {
			writeJSON(401, map[string]any{"error": map[string]any{"code": 401, "message": "Request had invalid authentication credentials.", "status": "UNAUTHENTICATED"}})
			return false
		}
		if !has(scope) {
			writeJSON(403, map[string]any{"error": map[string]any{"code": 403, "message": "Request had insufficient authentication scopes.",
				"status": "PERMISSION_DENIED", "details": []any{map[string]any{"reason": "ACCESS_TOKEN_SCOPE_INSUFFICIENT"}}}})
			return false
		}
		return true
	}
	switch r.URL.Path {
	case "/.well-known/oauth-protected-resource/mcp/v1":
		writeJSON(200, map[string]any{"resource": f.base + "/mcp/v1", "authorization_servers": []string{f.base + "/"},
			"scopes_supported": []string{readonlyScope, fullScope}})
	case "/.well-known/oauth-authorization-server":
		writeJSON(200, map[string]any{"issuer": f.base, "authorization_endpoint": f.base + "/o/oauth2/v2/auth",
			"token_endpoint": f.base + "/token", "code_challenge_methods_supported": []string{"S256"},
			"response_types_supported":              []string{"code"},
			"token_endpoint_auth_methods_supported": []string{"client_secret_post", "client_secret_basic"}})
	case "/token":
		_ = r.ParseForm()
		if r.Form.Get("client_id") != googleClient || r.Form.Get("client_secret") != f.secret {
			writeJSON(401, map[string]any{"error": "invalid_client"})
			return
		}
		f.issued++
		var who string
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			code := r.Form.Get("code")
			asked, ok := f.codes[code]
			if !ok {
				writeJSON(400, map[string]any{"error": "invalid_grant"})
				return
			}
			who, _, _ = strings.Cut(strings.TrimPrefix(code, "code-"), "-")
			for _, scope := range asked {
				if !slices.Contains(f.granted[who], scope) {
					f.granted[who] = append(f.granted[who], scope)
				}
			}
		case "refresh_token":
			var ok bool
			if who, ok = strings.CutPrefix(r.Form.Get("refresh_token"), "rt-"); !ok {
				writeJSON(400, map[string]any{"error": "invalid_grant"})
				return
			}
		}
		access := "at-" + who + "-" + strconv.Itoa(f.issued)
		f.access[access], f.scopes[access] = who, slices.Clone(f.granted[who])
		answer := map[string]any{"access_token": access, "expires_in": 30, "token_type": "Bearer",
			"scope": strings.Join(f.granted[who], " ")}
		if r.Form.Get("grant_type") == "authorization_code" {
			claims, _ := json.Marshal(map[string]any{"email": who + "@example.com"})
			answer["refresh_token"] = "rt-" + who
			answer["id_token"] = "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
		}
		writeJSON(200, answer)
	case "/mcp/v1":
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
		}
	case "/v1beta/accountSummaries":
		if rest(readonlyScope) {
			writeJSON(200, map[string]any{"accountSummaries": []any{map[string]any{"account": "accounts/1",
				"propertySummaries": []any{map[string]any{"property": "properties/42", "displayName": person + " shop"}}}}})
		}
	case "/v1beta/properties/42/dataStreams":
		if rest(readonlyScope) {
			writeJSON(200, map[string]any{"dataStreams": []any{}})
		}
	case "/youtube/v3/channels":
		if rest(ytReadonly) {
			writeJSON(200, map[string]any{"items": []any{map[string]any{"id": "UC" + person, "snippet": map[string]any{"title": person + " channel"}}}})
		}
	case "/v2/reports":
		if rest(ytAnalytics) {
			writeJSON(200, map[string]any{"rows": []any{[]any{"2026-12-01", 10}}})
		}
	case "/youtube/v3/videos":
		if r.Method == http.MethodGet {
			if rest(ytReadonly) {
				writeJSON(200, map[string]any{"items": []any{map[string]any{"id": "vid1", "snippet": map[string]any{
					"title": "Old", "description": "Keep me", "tags": []any{"a"}, "categoryId": "22",
					"defaultAudioLanguage": "de", "channelTitle": "not sent back"}}}})
			}
			return
		}
		if rest(ytForceSSL) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.puts = append(f.puts, body)
			writeJSON(200, body)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestGoogleToolSets(t *testing.T) {
	t.Setenv("ORBIT_AGENT_INTEGRATION_TEST_HOSTS", "127.0.0.1")
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	testdb.EachBackendNamed(t, "go_google_tools_", func(t *testing.T, database *db.Database) {
		google := &fakeGoogleAPIs{secret: "GOCSPX-tools-secret", access: map[string]string{}, scopes: map[string][]string{},
			granted: map[string][]string{}, codes: map[string][]string{}}
		googleServer := httptest.NewServer(google)
		t.Cleanup(googleServer.Close)
		google.base = googleServer.URL
		t.Cleanup(agent.SetOAuthAppIssuer("google", googleServer.URL))
		t.Cleanup(agent.SetCatalogServerURL("google_analytics", googleServer.URL+"/mcp/v1"))
		t.Cleanup(agent.SetCatalogServerURL("google_search_console", googleServer.URL+"/sc/mcp"))
		t.Cleanup(agent.SetGoogleAPIBase(googleServer.URL))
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
		codes := 0
		// connect starts a person's sign-in and lets fake Google answer it with all the asked scopes.
		connect := func(integration, token, who string) url.Values {
			t.Helper()
			start := must(c.call("POST", ws+"/connectors/"+integration+"/connect", token,
				map[string]any{"scope": "personal"}))(200, "connect")
			if start["ok"] != true {
				t.Fatalf("connect: %v", start)
			}
			authorize, _ := url.Parse(start["authorize_url"].(string))
			query := authorize.Query()
			codes++
			code := "code-" + who + "-" + strconv.Itoa(codes)
			google.mu.Lock()
			google.codes[code] = strings.Fields(query.Get("scope"))
			google.mu.Unlock()
			request, _ := http.NewRequest("GET", server.URL+agent.MCPCallbackPath+"?code="+code+"&state="+
				url.QueryEscape(query.Get("state"))+"&iss="+url.QueryEscape(googleServer.URL), nil)
			request.Header.Set("Authorization", "Bearer "+token)
			response, err := noRedirect.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if where := response.Header.Get("Location"); !strings.HasSuffix(where, "&connect=connected") {
				t.Fatalf("callback: %s", where)
			}
			return query
		}

		app := map[string]any{"client_id": googleClient, "client_secret": google.secret}
		if status, _, _ := c.raw("PUT", ws+"/connectors/oauth-apps/google", ownerToken, app); status != 204 {
			t.Fatalf("set the app: %d", status)
		}
		youtube := must(c.call("POST", ws+"/connectors/catalog/youtube", ownerToken, nil))(200, "add youtube")["items"].([]any)[0].(map[string]any)
		ytID := youtube["id"].(string)
		if youtube["connect_mode"] != "personal" {
			t.Fatalf("youtube mode: %v", youtube)
		}

		// The member connects YouTube: no MCP server, so no resource; email and the read-only scopes of every Google
		// connector (one sign-in for all of them), one grant.
		query := connect(ytID, memberToken, "member")
		if query.Get("scope") != "openid email "+readonlyScope+" "+scReadonly+" "+ytReadonly+" "+ytAnalytics ||
			query.Has("resource") ||
			query.Get("include_granted_scopes") != "true" || query.Get("access_type") != "offline" {
			t.Fatalf("youtube authorize query: %v", query)
		}
		var tools []string
		var enabled []string
		for _, raw := range must(c.call("GET", ws+"/agent-integrations", ownerToken, nil))(200, "list")["items"].([]any) {
			item := raw.(map[string]any)
			if item["id"] != ytID {
				continue
			}
			for _, tool := range item["tools"].([]any) {
				object := tool.(map[string]any)
				tools = append(tools, object["name"].(string))
				if object["enabled"] == true {
					enabled = append(enabled, object["name"].(string))
				}
			}
		}
		if len(tools) != 7 || slices.Contains(enabled, "update_video") || slices.Contains(enabled, "list_comments") ||
			!slices.Contains(enabled, "list_my_channels") || !slices.Contains(enabled, "analytics_report") {
			t.Fatalf("tools %v, enabled %v", tools, enabled)
		}
		var mine map[string]any
		for _, raw := range must(c.call("GET", ws+"/connectors", memberToken, nil))(200, "connectors")["items"].([]any) {
			if item := raw.(map[string]any); item["id"] == ytID {
				mine = item
			}
		}
		if !strings.Contains(asJSON(mine), "member@example.com") {
			t.Fatalf("connected as: %v", mine)
		}

		// Runs.
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		channel := must(c.call("POST", ws+"/chat/conversations", ownerToken,
			map[string]any{"name": "Marketing", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		root := must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", memberToken,
			map[string]any{"body": "views last week?", "nonce": "n1"}))(200, "root")["result"].(map[string]any)["id"].(string)
		run := func(driver any) string {
			t.Helper()
			must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
				"conversation_id": channel, "root_message_id": root, "status": "running", "driver_user_id": driver,
				"waiting_for_user_id": nil}))(204, "thread")
			return must(c.call("POST", "/api/internal/agent/sessions", secret,
				map[string]any{"user_id": driver, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
		}
		call := func(token, tool string, arguments map[string]any) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/call", token, map[string]any{"tool": tool,
				"arguments": arguments, "conversation_id": channel, "root_message_id": root}))(200, tool)
		}
		memberRun := run(member)
		if answer := call(memberRun, "youtube__list_my_channels", nil); answer["status"] != "ok" ||
			!strings.Contains(asJSON(answer), "member channel") {
			t.Fatalf("channels: %v", answer)
		}
		if answer := call(memberRun, "youtube__analytics_report", map[string]any{"start_date": "2026-12-01",
			"end_date": "2026-12-28", "metrics": "views", "dimensions": "day"}); answer["status"] != "ok" {
			t.Fatalf("report: %v", answer)
		}
		google.mu.Lock()
		last := google.requests[len(google.requests)-1]
		google.mu.Unlock()
		if !strings.Contains(last, "ids=channel%3D%3DMINE") || !strings.Contains(last, "startDate=2026-12-01") {
			t.Fatalf("report request: %s", last)
		}
		if answer := call(memberRun, "youtube__analytics_report", map[string]any{"metrics": "views"}); answer["status"] != "failed" {
			t.Fatalf("report without dates: %v", answer)
		}
		// The owner has no sign-in of their own: never the member's.
		if answer := call(run(owner), "youtube__list_my_channels", nil); answer["status"] != "sign_in_required" ||
			answer["scope"] != "personal" {
			t.Fatalf("owner: %v", answer)
		}

		// Edits are off until an admin turns them on; then the edit asks the driver first.
		edit := map[string]any{"video_id": "vid1", "title": "New title"}
		if answer := call(run(member), "youtube__update_video", edit); answer["status"] != "refused" {
			t.Fatalf("edit while off: %v", answer)
		}
		must(c.call("PATCH", ws+"/agent-integrations/"+ytID, ownerToken,
			map[string]any{"enabled_tools": append(slices.Clone(enabled), "update_video")}))(200, "enable edits")
		memberRun = run(member)
		asked := call(memberRun, "youtube__update_video", edit)
		if asked["status"] != "approval_required" || !strings.Contains(asked["action"].(string), "New title") {
			t.Fatalf("edit asks: %v", asked)
		}
		must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", memberToken,
			map[string]any{"body": "yes", "thread_root_id": root, "nonce": "n2"}))(200, "yes")
		// The member's sign-in has no edit scope yet: reconnect, which now asks for it.
		if answer := call(memberRun, "youtube__update_video", edit); answer["status"] != "sign_in_required" ||
			answer["reconnect"] != true {
			t.Fatalf("edit without the scope: %v", answer)
		}
		if query := connect(ytID, memberToken, "member"); !strings.Contains(query.Get("scope"), ytForceSSL) {
			t.Fatalf("reconnect scope: %v", query.Get("scope"))
		}
		memberRun = run(member)
		if answer := call(memberRun, "youtube__update_video", edit); answer["status"] == "approval_required" {
			must(c.call("POST", ws+"/chat/conversations/"+channel+"/messages", memberToken,
				map[string]any{"body": "yes", "thread_root_id": root, "nonce": "n3"}))(200, "yes again")
		}
		if answer := call(memberRun, "youtube__update_video", edit); answer["status"] != "ok" {
			t.Fatalf("edit: %v", answer)
		}
		google.mu.Lock()
		put := google.puts[len(google.puts)-1]
		google.mu.Unlock()
		snippet := put["snippet"].(map[string]any)
		if put["id"] != "vid1" || snippet["title"] != "New title" || snippet["description"] != "Keep me" ||
			snippet["categoryId"] != "22" || snippet["defaultAudioLanguage"] != "de" || snippet["channelTitle"] != nil ||
			asJSON(snippet["tags"]) != `["a"]` {
			t.Fatalf("put: %v", put)
		}

		// Google Analytics, added later: the member's YouTube grant has its scope, so Connect takes it without Google's
		// consent page (it ends on Orbit's own page); the Admin tools then work on it.
		ga := must(c.call("POST", ws+"/connectors/catalog/google_analytics", ownerToken, nil))(200, "add ga")["items"].([]any)[0].(map[string]any)
		gaID := ga["id"].(string)
		shared := must(c.call("POST", ws+"/connectors/"+gaID+"/connect", memberToken,
			map[string]any{"scope": "personal"}))(200, "connect ga")
		if shared["ok"] != true || shared["authorize_url"] != "/settings/connectors?integration="+gaID+"&connect=connected" {
			t.Fatalf("shared grant: %v", shared)
		}
		// Another person's own sign-in never comes from the member's grant.
		if own := must(c.call("POST", ws+"/connectors/"+gaID+"/connect", ownerToken,
			map[string]any{"scope": "personal"}))(200, "owner ga"); !strings.HasPrefix(own["authorize_url"].(string), googleServer.URL) {
			t.Fatalf("owner ga: %v", own)
		}
		memberRun = run(member)
		if answer := call(memberRun, "google_analytics__list_accounts_and_properties", nil); answer["status"] != "ok" ||
			!strings.Contains(asJSON(answer), "properties/42") {
			t.Fatalf("account summaries: %v", answer)
		}
		if answer := call(memberRun, "google_analytics__list_data_streams", map[string]any{"property_id": "42"}); answer["status"] != "ok" {
			t.Fatalf("data streams: %v", answer)
		}
		if answer := call(memberRun, "google_analytics__list_data_streams", map[string]any{"property_id": "../x"}); answer["status"] != "failed" {
			t.Fatalf("bad property: %v", answer)
		}
		google.mu.Lock()
		grant := google.granted["member"]
		google.mu.Unlock()
		if !slices.Contains(grant, readonlyScope) || !slices.Contains(grant, ytReadonly) {
			t.Fatalf("one grant: %v", grant)
		}

		// Search Console, added while the member has a grant; a reconnect of YouTube saves the new grant for all three.
		sc := must(c.call("POST", ws+"/connectors/catalog/google_search_console", ownerToken, nil))(200, "add sc")["items"].([]any)[0].(map[string]any)
		scID := sc["id"].(string)
		connect(ytID, memberToken, "member")
		var accounts []string
		for _, raw := range must(c.call("GET", ws+"/connectors", memberToken, nil))(200, "connectors")["items"].([]any) {
			if item := raw.(map[string]any); item["id"] == scID || item["id"] == gaID {
				accounts = append(accounts, asJSON(item))
			}
		}
		if len(accounts) != 2 || !strings.Contains(accounts[0], "member@example.com") || !strings.Contains(accounts[1], "member@example.com") {
			t.Fatalf("shared connections: %v", accounts)
		}

		// No token or secret in an answer or a log.
		var n int
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_integration_user_connections").Scan(&n); err != nil || n != 3 {
			t.Fatalf("connections: %d %v", n, err)
		}
		for _, leaked := range []string{google.secret, "rt-member", "at-member-"} {
			if strings.Contains(answers.String(), leaked) || strings.Contains(logs.String(), leaked) {
				t.Fatalf("%s leaked", leaked)
			}
		}
	})
}
