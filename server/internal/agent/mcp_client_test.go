package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/orbit/server/internal/httpx"
)

// eraServer is an MCP server of one era: modern versions (stateless, version in every request), the legacy
// initialize handshake, or both. It records every request.
type eraServer struct {
	mu sync.Mutex
	// modern are the modern versions it speaks; legacy: it answers initialize (2025-06-18).
	modern []string
	legacy bool
	// listsLegacy: a legacy-only server that answers an unknown version with UnsupportedProtocolVersionError.
	listsLegacy bool
	// token: without "Bearer <token>", 401 and a challenge.
	token string
	seen  []eraRequest
}

type eraRequest struct {
	method, version, mcpMethod, mcpName string
	header                              http.Header
	params                              map[string]any
}

func (f *eraServer) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var methods []string
	for _, request := range f.seen {
		methods = append(methods, request.method)
	}
	return methods
}

func (f *eraServer) last(method string) eraRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	for index := len(f.seen) - 1; index >= 0; index-- {
		if f.seen[index].method == method {
			return f.seen[index]
		}
	}
	return eraRequest{}
}

func (f *eraServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		return
	}
	var message map[string]any
	_ = json.NewDecoder(r.Body).Decode(&message)
	method, _ := message["method"].(string)
	params, _ := message["params"].(map[string]any)
	version := r.Header.Get("Mcp-Protocol-Version")
	f.mu.Lock()
	f.seen = append(f.seen, eraRequest{method: method, version: version, mcpMethod: r.Header.Get("Mcp-Method"),
		mcpName: r.Header.Get("Mcp-Name"), header: r.Header.Clone(), params: params})
	f.mu.Unlock()
	answer := func(status int, value map[string]any) {
		value["jsonrpc"], value["id"] = "2.0", message["id"]
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	failure := func(status, code int, data any) {
		answer(status, map[string]any{"error": map[string]any{"code": code, "message": "refused", "data": data}})
	}
	if f.token != "" && r.Header.Get("Authorization") != "Bearer "+f.token {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="https://x.example/.well-known/oauth-protected-resource"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	modern := slices.Contains(f.modern, version)
	switch {
	case method == "initialize" && f.legacy:
		answer(200, map[string]any{"result": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}}})
		return
	case method == "initialize":
		// Shop: a modern-only server refuses the handshake with the modern error.
		failure(200, -32022, map[string]any{"supported": f.modern, "requested": "2025-06-18"})
		return
	case method == "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return
	case modern:
		meta, _ := params["_meta"].(map[string]any)
		if meta["io.modelcontextprotocol/protocolVersion"] != version || r.Header.Get("Mcp-Method") != method ||
			meta["io.modelcontextprotocol/clientInfo"] == nil {
			failure(400, -32020, nil)
			return
		}
	case f.legacy && version == "2025-06-18":
	case len(f.modern) > 0:
		supported := slices.Clone(f.modern)
		if f.legacy {
			supported = append(supported, "2025-06-18")
		}
		failure(400, -32022, map[string]any{"supported": supported, "requested": version})
		return
	case f.listsLegacy:
		failure(400, -32022, map[string]any{"supported": []string{"2025-06-18"}, "requested": version})
		return
	default:
		// The TypeScript SDK of a legacy server.
		failure(400, -32000, nil)
		return
	}
	result := map[string]any{}
	switch method {
	case "server/discover":
		if !modern {
			failure(200, -32601, nil)
			return
		}
		result["supportedVersions"] = f.modern
	case "tools/list":
		result["tools"] = []any{map[string]any{"name": "search_catalog", "inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": true}}}
	case "tools/call":
		result["content"] = []any{map[string]any{"type": "text", "text": "ran " + params["name"].(string)}}
	default:
		failure(200, -32601, nil)
		return
	}
	if modern {
		result["resultType"], result["ttlMs"], result["cacheScope"] = "complete", 60000, "public"
	}
	answer(200, map[string]any{"result": result})
}

func eraFixture(t *testing.T, server *eraServer) (*Outbound, *url.URL) {
	t.Helper()
	listener := httptest.NewServer(server)
	t.Cleanup(listener.Close)
	target, _ := url.Parse(listener.URL + "/mcp")
	return NewOutbound(TestHosts{"127.0.0.1"}), target
}

func TestAModernServerGetsNoHandshakeAndTheRequestHeaders(t *testing.T) {
	server := &eraServer{modern: []string{"2026-07-28"}}
	outbound, target := eraFixture(t, server)
	ctx := context.Background()
	tools, err := outbound.MCPTools(ctx, target, nil)
	if err != nil || len(tools) != 1 {
		t.Fatal(tools, err)
	}
	if methods := server.methods(); !slices.Equal(methods, []string{"tools/list"}) {
		t.Fatal(methods)
	}
	listed := server.last("tools/list")
	meta := listed.params["_meta"].(map[string]any)
	capabilities := meta["io.modelcontextprotocol/clientCapabilities"].(map[string]any)
	if listed.version != "2026-07-28" || listed.mcpMethod != "tools/list" || listed.header.Get("Mcp-Session-Id") != "" ||
		capabilities["extensions"] == nil || meta["io.modelcontextprotocol/clientInfo"].(map[string]any)["name"] != "orbit-agent" {
		t.Fatalf("%+v", listed)
	}
	// The era is known now: a call goes straight, once, with Mcp-Name and the x-mcp-header arguments.
	schema := map[string]any{"type": "object", "properties": map[string]any{
		"region": map[string]any{"type": "string", "x-mcp-header": "Region"},
		"query":  map[string]any{"type": "string"}}}
	result, err := outbound.MCPCall(ctx, target, nil, "météo", map[string]any{"region": "us-west1", "query": "x"}, schema)
	if err != nil || !strings.Contains(string(Canonical(result)), "ran météo") {
		t.Fatal(result, err)
	}
	if methods := server.methods(); !slices.Equal(methods, []string{"tools/list", "tools/call"}) {
		t.Fatal(methods)
	}
	called := server.last("tools/call")
	if called.mcpName != "=?base64?bcOpdMOpbw==?=" || called.header.Get("Mcp-Param-Region") != "us-west1" {
		t.Fatalf("%+v", called.header)
	}
}

func TestAnUnsupportedVersionIsRetriedWithOneTheServerLists(t *testing.T) {
	saved := mcpModernVersions
	mcpModernVersions = []string{"2027-01-01", "2026-07-28"}
	t.Cleanup(func() { mcpModernVersions = saved })
	server := &eraServer{modern: []string{"2026-07-28"}}
	outbound, target := eraFixture(t, server)
	if _, err := outbound.MCPTools(context.Background(), target, nil); err != nil {
		t.Fatal(err)
	}
	var versions []string
	for _, request := range server.seen {
		versions = append(versions, request.version)
	}
	if !slices.Equal(versions, []string{"2027-01-01", "2026-07-28"}) {
		t.Fatal(versions)
	}
	// The next operation starts with the version that worked.
	if _, err := outbound.MCPTools(context.Background(), target, nil); err != nil || server.last("tools/list").version != "2026-07-28" ||
		len(server.methods()) != 3 {
		t.Fatal(server.methods(), err)
	}
}

func TestAServerOfOnlyUnknownVersionsIsAClearError(t *testing.T) {
	outbound, target := eraFixture(t, &eraServer{modern: []string{"2099-01-01"}})
	_, err := outbound.MCPTools(context.Background(), target, nil)
	if err == nil || !strings.Contains(err.Error(), "2099-01-01") {
		t.Fatal(err)
	}
}

func TestALegacyServerGetsTheHandshake(t *testing.T) {
	for name, server := range map[string]*eraServer{"typescript sdk": {legacy: true},
		"lists versions": {legacy: true, listsLegacy: true}} {
		t.Run(name, func(t *testing.T) {
			outbound, target := eraFixture(t, server)
			ctx := context.Background()
			if tools, err := outbound.MCPTools(ctx, target, nil); err != nil || len(tools) != 1 {
				t.Fatal(tools, err)
			}
			want := []string{"tools/list", "initialize", "notifications/initialized", "tools/list"}
			if methods := server.methods(); !slices.Equal(methods, want) {
				t.Fatal(methods)
			}
			// Known now: the next operation starts with initialize.
			if _, err := outbound.MCPTools(ctx, target, nil); err != nil {
				t.Fatal(err)
			}
			if methods := server.methods(); !slices.Equal(methods[4:], want[1:]) {
				t.Fatal(methods)
			}
			if last := server.last("tools/list"); last.version != "2025-06-18" || last.mcpMethod != "" {
				t.Fatalf("%+v", last)
			}
		})
	}
}

func TestACallOnAServerOfUnknownEraRunsOnce(t *testing.T) {
	for name, test := range map[string]struct {
		server *eraServer
		want   []string
	}{
		"legacy": {&eraServer{legacy: true},
			[]string{"server/discover", "initialize", "notifications/initialized", "tools/call"}},
		"modern": {&eraServer{modern: []string{"2026-07-28"}}, []string{"server/discover", "tools/call"}},
		"dual era": {&eraServer{modern: []string{"2026-07-28"}, legacy: true},
			[]string{"server/discover", "tools/call"}},
	} {
		t.Run(name, func(t *testing.T) {
			outbound, target := eraFixture(t, test.server)
			if _, err := outbound.MCPCall(context.Background(), target, nil, "search_catalog", map[string]any{}, nil); err != nil {
				t.Fatal(err)
			}
			if methods := test.server.methods(); !slices.Equal(methods, test.want) {
				t.Fatal(methods)
			}
		})
	}
}

func TestASignInIsAskedOnlyWhenTheServerAnswers401(t *testing.T) {
	server := &eraServer{modern: []string{"2026-07-28"}, token: "secret"}
	outbound, target := eraFixture(t, server)
	ctx := context.Background()
	_, err := outbound.MCPTools(ctx, target, nil)
	integration := &Integration{Kind: "mcp"}
	if !isStatus(err, 401) || !needsSignIn(integration, nil, err) {
		t.Fatal(err)
	}
	// No fallback to the handshake on a 401.
	if methods := server.methods(); !slices.Equal(methods, []string{"tools/list"}) {
		t.Fatal(methods)
	}
	if challenge, err := outbound.MCPChallenge(ctx, target); err != nil || !strings.Contains(challenge, "resource_metadata") {
		t.Fatal(challenge, err)
	}
	if _, err := outbound.MCPTools(ctx, target, &Credential{Name: "Authorization", Value: "Bearer secret"}); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyCompleteModernResultsAreUsed(t *testing.T) {
	if _, err := modernResult(map[string]any{"resultType": "input_required"}); err == nil {
		t.Fatal("input_required")
	}
	for _, result := range []any{map[string]any{"resultType": "complete"}, map[string]any{"tools": []any{}}} {
		if _, err := modernResult(result); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMCPHeaderValuesAndParams(t *testing.T) {
	// The spec's table (Streamable HTTP, Value Encoding).
	for value, want := range map[string]string{"us-west1": "us-west1", "Hello, 世界": "=?base64?SGVsbG8sIOS4lueVjA==?=",
		" padded ": "=?base64?IHBhZGRlZCA=?=", "line1\nline2": "=?base64?bGluZTEKbGluZTI=?=",
		"=?base64?literal?=": "=?base64?PT9iYXNlNjQ/bGl0ZXJhbD89?="} {
		if got := MCPHeaderValue(value); got != want {
			t.Errorf("%q: %s", value, got)
		}
	}
	property := func(kind, header string) map[string]any {
		return map[string]any{"type": kind, "x-mcp-header": header}
	}
	object := func(properties map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": properties}
	}
	nested := object(map[string]any{"options": object(map[string]any{"debug": property("boolean", "Debug")}),
		"count": property("integer", "Count"), "region": property("string", "Region")})
	if !ValidMCPHeaderSchema(nested) || !ValidMCPHeaderSchema(map[string]any{"type": "object"}) || !ValidMCPHeaderSchema(nil) {
		t.Fatal("valid")
	}
	headers := MCPParamHeaders(nested, map[string]any{"options": map[string]any{"debug": true},
		"count": json.Number("42"), "region": nil})
	if want := [][2]string{{"Mcp-Param-Count", "42"}, {"Mcp-Param-Debug", "true"}}; !slices.Equal(headers, want) {
		t.Fatal(headers)
	}
	for name, schema := range map[string]any{
		"number":    object(map[string]any{"n": property("number", "N")}),
		"duplicate": object(map[string]any{"a": property("string", "Region"), "b": property("string", "region")}),
		"bad name":  object(map[string]any{"a": property("string", "Re gion")}),
		"in items": object(map[string]any{"list": map[string]any{"type": "array",
			"items": object(map[string]any{"a": property("string", "A")})}}),
		"in anyOf": map[string]any{"anyOf": []any{object(map[string]any{"a": property("string", "A")})}},
	} {
		if ValidMCPHeaderSchema(schema) {
			t.Errorf("invalid: %s", name)
		}
	}
	if _, kept := keepTool(map[string]any{"name": "bad", "inputSchema": object(map[string]any{"n": property("number", "N")})}); kept {
		t.Fatal("a tool with an invalid x-mcp-header is left out")
	}
}

func TestTheClientIsTheMetadataDocumentThenDynamicRegistration(t *testing.T) {
	registrations := 0
	registrar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		registrations++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"client_id":"dcr-client"}`))
	}))
	t.Cleanup(registrar.Close)
	endpoint := registrar.URL + "/register"
	const metadataURL = "https://orbit-app.example.com" + MCPClientMetadataPath
	service := &Service{outbound: NewOutbound(TestHosts{"127.0.0.1"}), clientMetadataURL: metadataURL}
	ctx := context.Background()
	for name, test := range map[string]struct {
		discovery discovery
		metadata  string
		client    string
		failure   string
	}{
		"cimd first":             {discovery{CIMD: true, AuthMethods: []string{"none"}, RegistrationEndpoint: &endpoint}, metadataURL, metadataURL, ""},
		"cimd, methods unnamed":  {discovery{CIMD: true}, metadataURL, metadataURL, ""},
		"cimd needs none":        {discovery{CIMD: true, AuthMethods: []string{"client_secret_basic"}, RegistrationEndpoint: &endpoint}, metadataURL, "dcr-client", ""},
		"no document configured": {discovery{CIMD: true, RegistrationEndpoint: &endpoint}, "", "dcr-client", ""},
		"dcr only":               {discovery{RegistrationEndpoint: &endpoint}, metadataURL, "dcr-client", ""},
		"cimd without document":  {discovery{CIMD: true}, "", "", "ORBIT_AGENT_MCP_CLIENT_METADATA_URL"},
		"neither":                {discovery{}, metadataURL, "", "neither a client ID metadata document nor dynamic"},
	} {
		t.Run(name, func(t *testing.T) {
			service.clientMetadataURL = test.metadata
			before := registrations
			client, err := service.register(ctx, "", &test.discovery, "https://orbit.example.com"+MCPCallbackPath)
			if test.failure != "" {
				if err == nil || !strings.Contains(err.Error(), test.failure) {
					t.Fatal(client, err)
				}
				return
			}
			if err != nil || client.ClientID != test.client || client.AuthMethod != "none" || client.ClientSecret != nil {
				t.Fatal(client, err)
			}
			if registered := registrations - before; (test.client == "dcr-client") != (registered == 1) {
				t.Fatal("registrations", registered)
			}
		})
	}
	// The metadata flag comes from the server's metadata; the authorize URL names the document as client_id.
	document := map[string]any{"issuer": "https://accounts.shop.example", "authorization_endpoint": "https://accounts.shop.example/authorize",
		"token_endpoint": "https://accounts.shop.example/token", "code_challenge_methods_supported": []any{"S256"},
		"client_id_metadata_document_supported": true, "token_endpoint_auth_methods_supported": []any{"none"}}
	found, err := CheckedMetadata(document, "https://accounts.shop.example", nil)
	if err != nil || !found.CIMD || found.RegistrationEndpoint != nil {
		t.Fatal(found, err)
	}
	found.Resource = "https://mcp.shop.example"
	authorize, err := authorizeURL(&pending{Verifier: "v", Discovery: *found, Client: registeredClient{ClientID: metadataURL,
		AuthMethod: "none"}, RedirectURI: "https://orbit.example.com" + MCPCallbackPath}, "state")
	parsed, _ := url.Parse(authorize)
	if err != nil || parsed.Query().Get("client_id") != metadataURL || parsed.Query().Get("code_challenge_method") != "S256" ||
		parsed.Query().Get("code_challenge") != CodeChallenge("v") {
		t.Fatal(authorize, err)
	}
}

func TestTheClientMetadataURLAndDocument(t *testing.T) {
	for configured, want := range map[string]string{
		"":                                       "https://orbit.example.com" + MCPClientMetadataPath,
		"https://public.example.com/client.json": "https://public.example.com/client.json",
		"http://public.example.com/client.json":  "",
		"https://public.example.com/":            "",
		"https://public.example.com/c.json?x=1":  "",
	} {
		if got := ClientMetadataURL(configured, "https://orbit.example.com/"); got != want {
			t.Errorf("%q: %q", configured, got)
		}
	}
	if ClientMetadataURL("", "") != "" || ClientMetadataURL("", "http://127.0.0.1:8080") != "" {
		t.Fatal("no https public URL: no document")
	}
	router := httpx.NewRouter()
	service := &Service{publicOrigin: "https://orbit.example.com", clientMetadataURL: "https://public.example.com/client.json"}
	Register(router, service)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	response, err := http.Get(server.URL + MCPClientMetadataPath)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var document map[string]any
	_ = json.NewDecoder(response.Body).Decode(&document)
	want := map[string]any{"client_id": "https://public.example.com/client.json", "client_name": "Orbit",
		"redirect_uris": []any{"https://orbit.example.com" + MCPCallbackPath}, "grant_types": []any{"authorization_code", "refresh_token"},
		"response_types": []any{"code"}, "token_endpoint_auth_method": "none"}
	if response.StatusCode != 200 || !strings.HasPrefix(response.Header.Get("Content-Type"), "application/json") ||
		string(Canonical(document)) != string(Canonical(want)) {
		t.Fatal(response.StatusCode, response.Header, document)
	}
	service.clientMetadataURL = ""
	if response, err := http.Get(server.URL + MCPClientMetadataPath); err != nil || response.StatusCode != 404 {
		t.Fatal(response, err)
	}
}
