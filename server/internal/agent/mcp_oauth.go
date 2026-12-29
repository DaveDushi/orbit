package agent

// "Connect" for remote MCP servers that use OAuth: one shared sign-in per integration,
// which an owner or admin starts. Discovery (RFC 9728, then RFC 8414 / OIDC metadata with an exact issuer), the
// client: Orbit's client ID metadata document (CIMD) when the server takes one, else dynamic client registration
// (RFC 7591, deprecated in MCP 2026-07-28), authorization code with PKCE S256, the resource parameter (RFC 8707) and a state
// bound to the admin's session that works once and expires after 10 minutes. The tokens are sealed with the app
// key in agent_integrations.oauth_sealed_connection. No token ever goes to the browser, a log, a URL or an error.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// MCPCallbackPath is where the authorization server sends the admin back, below the public URL.
const MCPCallbackPath = "/api/v1/agent-integrations/oauth/callback"

// MCPClientMetadataPath is Orbit's client ID metadata document (draft-ietf-oauth-client-id-metadata-document): an
// authorization server fetches it without a sign-in, so it holds only public, fixed facts.
const MCPClientMetadataPath = "/api/v1/agent-integrations/oauth/client-metadata.json"

// ClientMetadataURL is the client ID of the metadata document: ORBIT_AGENT_MCP_CLIENT_METADATA_URL (a public host that
// serves MCPClientMetadataPath, when the public URL is behind a sign-in proxy), else the document below the public
// URL. "" when it is not an https URL with a path, as the spec needs: then Orbit uses only dynamic registration.
func ClientMetadataURL(configured, publicOrigin string) string {
	raw := strings.TrimSpace(configured)
	if raw == "" && publicOrigin != "" {
		raw = strings.TrimRight(publicOrigin, "/") + MCPClientMetadataPath
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || strings.Trim(parsed.Path, "/") == "" ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		if configured != "" {
			slog.Warn("ORBIT_AGENT_MCP_CLIENT_METADATA_URL must be an https URL with a path; Orbit uses dynamic client registration only")
		}
		return ""
	}
	return raw
}

// clientMetadata is the document at the client ID: who Orbit is and where a sign-in comes back. No secret.
func clientMetadata(clientID, publicOrigin string) map[string]any {
	return map[string]any{"client_id": clientID, "client_name": "Orbit",
		"redirect_uris": []string{strings.TrimRight(publicOrigin, "/") + MCPCallbackPath},
		"grant_types":   []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none"}
}

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("GET "+MCPClientMetadataPath, s.clientMetadataRoute)
	})
}

// clientMetadataRoute serves the document to anyone: an authorization server reads it before any sign-in.
func (s *Service) clientMetadataRoute(c *httpx.Ctx) error {
	if s.clientMetadataURL == "" || s.publicOrigin == "" {
		return notFound()
	}
	c.W.Header().Set("Cache-Control", "public, max-age=3600")
	return c.OK(clientMetadata(s.clientMetadataURL, s.publicOrigin))
}

const (
	stateLifetimeMs = 10 * 60 * 1_000
	// renewBeforeMs: an access token is renewed this long before it expires.
	renewBeforeMs = 60 * 1_000
	// maxLifetimeSeconds: longer lifetimes are not believed (ten years).
	maxLifetimeSeconds = 10 * 366 * 24 * 60 * 60
	// refreshLeaseMs: how long one server may renew a connection before another one may (oauth_refresh_until),
	// and how long the others wait for its token.
	refreshLeaseMs = 30 * 1_000
)

// refreshPauses are the waits before a refresh that failed on the way is tried again (tests make them short).
var refreshPauses = []time.Duration{time.Second, 3 * time.Second}

// refreshWaitPoll is how often a server that waits for another server's refresh reads the connection again.
var refreshWaitPoll = 250 * time.Millisecond

// discovery is the authorization server of one MCP server, from its metadata.
type discovery struct {
	Resource              string  `json:"resource"`
	Issuer                string  `json:"issuer"`
	AuthorizationEndpoint string  `json:"authorization_endpoint"`
	TokenEndpoint         string  `json:"token_endpoint"`
	RegistrationEndpoint  *string `json:"registration_endpoint"`
	Scope                 *string `json:"scope"`
	IssRequired           bool    `json:"iss_required"`
	// CIMD: the server takes a client ID metadata document URL as client_id.
	CIMD        bool     `json:"cimd,omitempty"`
	AuthMethods []string `json:"auth_methods"`
}

// registeredClient is the client Orbit registered.
type registeredClient struct {
	ClientID     string  `json:"client_id"`
	ClientSecret *string `json:"client_secret"`
	// none, client_secret_post or client_secret_basic.
	AuthMethod string `json:"auth_method"`
	// App: a client the workspace registered by hand (oauth_apps.go). A saved connection keeps no secret for it: a
	// refresh reads the workspace's current client.
	App string `json:"app,omitempty"`
}

// form adds the client's part of a token request: its ID in the form, the secret as it registered.
func (c registeredClient) form(form [][2]string) ([][2]string, *[2]string) {
	switch {
	case c.AuthMethod == "client_secret_basic" && c.ClientSecret != nil:
		return form, &[2]string{c.ClientID, *c.ClientSecret}
	case c.AuthMethod == "client_secret_post" && c.ClientSecret != nil:
		return append(form, [2]string{"client_id", c.ClientID}, [2]string{"client_secret", *c.ClientSecret}), nil
	}
	return append(form, [2]string{"client_id", c.ClientID}), nil
}

// pending is a started Connect, sealed in agent_integration_oauth_states.
type pending struct {
	Verifier    string           `json:"verifier"`
	Discovery   discovery        `json:"discovery"`
	Client      registeredClient `json:"client"`
	MCPURL      string           `json:"mcp_url"`
	RedirectURI string           `json:"redirect_uri"`
	// Thread is the agent's sign-in card it started from (signin.go); nil from Settings.
	Thread *signInThread `json:"thread,omitempty"`
	// Personal: the person's own sign-in (connectors.go); else the team's.
	Personal bool `json:"personal,omitempty"`
	// From: "connectors" when it started on the Connectors page; else the Advanced card of the Connectors page.
	From string `json:"from,omitempty"`
	// RequiredScope: the catalog entry's only scopes, separated by spaces; a sign-in that did not grant each fails
	// (Google lets a person untick a scope on its consent page).
	RequiredScope string `json:"required_scope,omitempty"`
}

// connection is the sealed connection of an integration.
type connection struct {
	Issuer          string           `json:"issuer"`
	TokenEndpoint   string           `json:"token_endpoint"`
	Resource        string           `json:"resource"`
	Client          registeredClient `json:"client"`
	AccessToken     string           `json:"access_token"`
	AccessExpiresAt *int64           `json:"access_expires_at"`
	RefreshToken    *string          `json:"refresh_token"`
	// Scope: what the sign-in granted, when the token answer named it (one grant serves its app's other connectors,
	// app_grants.go).
	Scope string `json:"scope,omitempty"`
}

func (c connection) fresh(now int64) bool {
	return c.AccessExpiresAt == nil || *c.AccessExpiresAt-renewBeforeMs > now
}

// oauthTokens is a token answer, checked.
type oauthTokens struct {
	accessToken      string
	accessExpiresAt  *int64
	refreshToken     *string
	refreshExpiresAt *int64
	account          *string
	// scope is the granted scope when the answer names it.
	scope *string
}

// grantExpiresAt is when the admin must connect again; nil when the server does not tell.
func (t oauthTokens) grantExpiresAt() *int64 {
	if t.refreshExpiresAt != nil {
		return t.refreshExpiresAt
	}
	if t.refreshToken == nil {
		return t.accessExpiresAt
	}
	return nil
}

func sealJSON(key *[32]byte, value any) ([]byte, error) {
	data, err := jsonx.Marshal(value)
	if err != nil {
		return nil, err
	}
	var canonical any
	if err := jsonx.Decode(data, &canonical); err != nil {
		return nil, err
	}
	// serde_json::Value keeps keys sorted.
	return secretbox.EncryptSecret(key, Canonical(canonical))
}

func openJSON(key *[32]byte, sealed []byte, into any) error {
	text, err := secretbox.DecryptSecret(key, sealed)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(text), into)
}

// ChallengeParams is resource_metadata and scope of a `WWW-Authenticate: Bearer …` challenge.
func ChallengeParams(header string) (resourceMetadata, scope *string) {
	rest := strings.TrimSpace(header)
	if len(rest) >= 6 && strings.EqualFold(rest[:6], "bearer") {
		rest = rest[6:]
	}
	for {
		rest = strings.TrimLeft(rest, " ,\t")
		equals := strings.IndexByte(rest, '=')
		if equals < 0 {
			break
		}
		name := strings.ToLower(strings.TrimSpace(rest[:equals]))
		rest = strings.TrimLeftFunc(rest[equals+1:], unicode.IsSpace)
		var value string
		if quoted, ok := strings.CutPrefix(rest, `"`); ok {
			var text strings.Builder
			end := len(quoted)
			runes := []rune(quoted)
			offset := 0
			for index := 0; index < len(runes); index++ {
				character := runes[index]
				size := len(string(character))
				if character == '\\' {
					if index+1 < len(runes) {
						index++
						text.WriteRune(runes[index])
						offset += size + len(string(runes[index]))
						continue
					}
				} else if character == '"' {
					end = offset + 1
					break
				} else {
					text.WriteRune(character)
				}
				offset += size
			}
			value = text.String()
			rest = quoted[min(end, len(quoted)):]
		} else {
			end := strings.IndexAny(rest, ", ")
			if end < 0 {
				end = len(rest)
			}
			value = rest[:end]
			rest = rest[end:]
		}
		switch name {
		case "resource_metadata":
			copied := value
			resourceMetadata = &copied
		case "scope":
			if strings.TrimSpace(value) != "" {
				copied := value
				scope = &copied
			} else {
				scope = nil
			}
		}
	}
	return resourceMetadata, scope
}

func withPath(base *url.URL, path string) *url.URL {
	copied := *base
	copied.RawQuery, copied.Fragment, copied.RawFragment, copied.RawPath = "", "", "", ""
	copied.Path = path
	return &copied
}

// ProtectedResourceURLs is the protected resource metadata URLs of an MCP server without a challenge:
// path-inserted, then the root.
func ProtectedResourceURLs(mcpURL *url.URL) []*url.URL {
	path := strings.TrimRight(mcpURL.Path, "/")
	var urls []*url.URL
	if path != "" {
		urls = append(urls, withPath(mcpURL, "/.well-known/oauth-protected-resource"+path))
	}
	return append(urls, withPath(mcpURL, "/.well-known/oauth-protected-resource"))
}

// AuthorizationServerURLs is the metadata URLs of an authorization server: the spec's order, with the
// path-appended RFC 8414 URL second.
func AuthorizationServerURLs(issuer *url.URL) []*url.URL {
	path := strings.TrimRight(issuer.Path, "/")
	if path == "" {
		return []*url.URL{withPath(issuer, "/.well-known/oauth-authorization-server"),
			withPath(issuer, "/.well-known/openid-configuration")}
	}
	return []*url.URL{withPath(issuer, "/.well-known/oauth-authorization-server"+path),
		withPath(issuer, path+"/.well-known/oauth-authorization-server"),
		withPath(issuer, "/.well-known/openid-configuration"+path),
		withPath(issuer, path+"/.well-known/openid-configuration")}
}

func defaultPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}

// ResourceMatches: the metadata's resource names this MCP server: same origin, and its path is the server's path
// or a parent of it.
func ResourceMatches(resource string, mcpURL *url.URL) bool {
	parsed, err := parseURL(resource)
	if err != nil {
		return false
	}
	path := strings.TrimRight(parsed.Path, "/")
	mcpPath := strings.TrimRight(mcpURL.Path, "/")
	return strings.EqualFold(parsed.Scheme, mcpURL.Scheme) && strings.EqualFold(parsed.Hostname(), mcpURL.Hostname()) &&
		defaultPort(parsed) == defaultPort(mcpURL) && parsed.Fragment == "" && !strings.Contains(resource, "#") &&
		parsed.RawQuery == "" && !parsed.ForceQuery &&
		(path == "" || mcpPath == path || strings.HasPrefix(mcpURL.Path, path+"/"))
}

func jsonStrings(value any) []string {
	items, _ := value.([]any)
	list := []string{}
	for _, item := range items {
		if text, ok := item.(string); ok {
			list = append(list, text)
		}
	}
	return list
}

// CheckedMetadata is the authorization server metadata, checked: the exact issuer, https endpoints (plain HTTP only
// for test hosts), PKCE with S256, and the code flow.
func CheckedMetadata(document map[string]any, issuer string, testHosts TestHosts) (*discovery, error) {
	given, _ := document["issuer"].(string)
	if !sameIssuer(given, issuer) || given == "" {
		return nil, errors.New("The authorization server's metadata names another issuer.")
	}
	endpoint := func(name string) (*string, error) {
		raw, ok := document[name].(string)
		if !ok {
			return nil, nil
		}
		checked, err := CheckURL(raw, testHosts)
		if err != nil {
			return nil, errors.New("An endpoint of the authorization server is not an https URL.")
		}
		text := urlString(checked)
		return &text, nil
	}
	authorization, err := endpoint("authorization_endpoint")
	if err != nil {
		return nil, err
	}
	if authorization == nil {
		return nil, errors.New("The authorization server has no authorization endpoint.")
	}
	token, err := endpoint("token_endpoint")
	if err != nil {
		return nil, err
	}
	if token == nil {
		return nil, errors.New("The authorization server has no token endpoint.")
	}
	if !slices.Contains(jsonStrings(document["code_challenge_methods_supported"]), "S256") {
		return nil, errors.New("The authorization server does not support PKCE with S256.")
	}
	if types := jsonStrings(document["response_types_supported"]); len(types) > 0 && !slices.Contains(types, "code") {
		return nil, errors.New("The authorization server does not offer the authorization code flow.")
	}
	registration, err := endpoint("registration_endpoint")
	if err != nil {
		return nil, err
	}
	required, _ := document["authorization_response_iss_parameter_supported"].(bool)
	cimd, _ := document["client_id_metadata_document_supported"].(bool)
	return &discovery{Issuer: given, AuthorizationEndpoint: *authorization, TokenEndpoint: *token,
		RegistrationEndpoint: registration, IssRequired: required, CIMD: cimd,
		AuthMethods: jsonStrings(document["token_endpoint_auth_methods_supported"])}, nil
}

// authMethod: as a public client when the server allows it (no secret to keep), else with the secret it registers.
func authMethod(supported []string) string {
	switch {
	case slices.Contains(supported, "none"):
		return "none"
	case slices.Contains(supported, "client_secret_post"):
		return "client_secret_post"
	}
	// RFC 8414: the default when the server names none.
	return "client_secret_basic"
}

func randomToken() string {
	var bytes [32]byte
	_, _ = rand.Read(bytes[:])
	return base64.RawURLEncoding.EncodeToString(bytes[:])
}

// CodeChallenge is RFC 7636 S256.
func CodeChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// authorizeURL is the URL the admin's browser opens.
func authorizeURL(p *pending, state string) (string, error) {
	endpoint, err := parseURL(p.Discovery.AuthorizationEndpoint)
	if err != nil {
		return "", errors.New("The authorization endpoint is not valid.")
	}
	pairs := [][2]string{{"response_type", "code"}, {"client_id", p.Client.ClientID},
		{"redirect_uri", p.RedirectURI}, {"state", state}, {"code_challenge", CodeChallenge(p.Verifier)},
		{"code_challenge_method", "S256"}}
	pairs = withResource(pairs, p.Discovery.Resource)
	app := oauthAppByID(p.Client.App)
	if scope := p.Discovery.Scope; scope != nil {
		joined := *scope
		if app != nil && app.identityScope != "" {
			joined = app.identityScope + " " + joined
		}
		pairs = append(pairs, [2]string{"scope", joined})
	}
	if app != nil {
		pairs = append(pairs, app.authorizeParams...)
	}
	query := formBody(pairs)
	if endpoint.RawQuery != "" {
		query = endpoint.RawQuery + "&" + query
	}
	endpoint.RawQuery = query
	return urlString(endpoint), nil
}

// withResource adds the RFC 8707 resource parameter, unless there is none (a Google tool set: Google's own APIs
// take none).
func withResource(pairs [][2]string, resource string) [][2]string {
	if resource == "" {
		return pairs
	}
	return append(pairs, [2]string{"resource", resource})
}

// IssOK is RFC 9207: a present iss must be the issuer, exactly; a missing one only when not promised.
func IssOK(given *string, issuer string, required bool) bool {
	if given != nil {
		return *given == issuer
	}
	return !required
}

// lifetimeSeconds is seconds as a whole number or a numeric string, within reason.
func lifetimeSeconds(value any) *int64 {
	var seconds int64
	switch typed := value.(type) {
	case json.Number:
		parsed, err := strconv.ParseInt(typed.String(), 10, 64)
		if err != nil {
			return nil
		}
		seconds = parsed
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return nil
		}
		seconds = parsed
	default:
		return nil
	}
	if seconds < 1 || seconds > maxLifetimeSeconds {
		return nil
	}
	return &seconds
}

// shown is a name to show: one line, no control characters, at most 100 characters.
func shown(text string) *string {
	var clean []rune
	for _, r := range text {
		if !unicode.IsControl(r) {
			clean = append(clean, r)
			if len(clean) == 100 {
				break
			}
		}
	}
	trimmed := strings.TrimSpace(string(clean))
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// accountOf is who signed in: the ID token's name claims (only shown, so not verified), else the answer's own
// username, name or email.
func accountOf(answer map[string]any) *string {
	var claims map[string]any
	if token, ok := answer["id_token"].(string); ok {
		if parts := strings.Split(token, "."); len(parts) > 1 {
			if payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "=")); err == nil {
				_ = json.Unmarshal(payload, &claims)
			}
		}
	}
	for _, claim := range []string{"preferred_username", "name", "email"} {
		if text, ok := claims[claim].(string); ok {
			if name := shown(text); name != nil {
				return name
			}
		}
	}
	for _, field := range []string{"username", "display_name", "name", "email"} {
		if text, ok := answer[field].(string); ok {
			if name := shown(text); name != nil {
				return name
			}
		}
	}
	return nil
}

// parseTokens is a token answer: a bearer access token Orbit can send, and the lifetimes it gives.
func parseTokens(answer any, now int64) (*oauthTokens, error) {
	object, _ := answer.(map[string]any)
	if kind, ok := object["token_type"].(string); ok && !strings.EqualFold(kind, "bearer") {
		return nil, errors.New("the token is not a bearer token")
	}
	access, _ := object["access_token"].(string)
	if !usableToken(access) {
		return nil, errors.New("the answer has no usable access_token")
	}
	tokens := &oauthTokens{accessToken: access, account: accountOf(object)}
	if refresh, ok := object["refresh_token"].(string); ok && refresh != "" && len(refresh) <= 8_192 {
		tokens.refreshToken = &refresh
	}
	if seconds := lifetimeSeconds(object["expires_in"]); seconds != nil {
		at := now + *seconds*1_000
		tokens.accessExpiresAt = &at
	}
	// refresh_token_expires_in: Google's name (time-based access).
	for _, field := range []string{"refresh_expires_in", "refresh_token_expires_in"} {
		if seconds := lifetimeSeconds(object[field]); seconds != nil && tokens.refreshToken != nil {
			at := now + *seconds*1_000
			tokens.refreshExpiresAt = &at
			break
		}
	}
	if scope, ok := object["scope"].(string); ok {
		tokens.scope = &scope
	}
	return tokens, nil
}

// errScopeNotGranted: the person signed in but did not allow the access Orbit asked for.
var errScopeNotGranted = errors.New("The sign-in did not allow the access Orbit asked for. Connect again and tick " +
	"every box on the consent page.")

func said(err error) string { return Capitalized(err.Error()) }

// discover reads the server's protected resource metadata and its authorization server's metadata.
// A non-empty scope is asked for instead of the one the server names (a catalog entry's narrowest scope). A non-empty
// issuer is a Google tool set's (no MCP server, so no metadata): its authorization server only, and no resource.
func (s *Service) discover(ctx context.Context, mcpURL *url.URL, scope, issuer string) (*discovery, error) {
	testHosts := s.outbound.testHosts
	if issuer != "" {
		issuerURL, err := CheckURL(issuer, testHosts)
		if err != nil {
			return nil, errors.New(said(err))
		}
		found, err := s.authorizationServer(ctx, issuerURL, issuer)
		if err != nil {
			return nil, err
		}
		found.Scope = &scope
		return found, nil
	}
	challenge, err := s.outbound.MCPChallenge(ctx, mcpURL)
	if err != nil {
		return nil, errors.New(said(err))
	}
	var metadataURL, challengeScope *string
	if challenge != "" {
		metadataURL, challengeScope = ChallengeParams(challenge)
	}
	var candidates []*url.URL
	if metadataURL != nil {
		checked, err := CheckURL(*metadataURL, testHosts)
		if err != nil {
			return nil, errors.New(said(err))
		}
		candidates = []*url.URL{checked}
	} else {
		candidates = ProtectedResourceURLs(mcpURL)
	}
	var resourceMetadata map[string]any
	for _, candidate := range candidates {
		if status, document, err := s.outbound.GetJSON(ctx, candidate); err == nil && status == 200 {
			if object, ok := document.(map[string]any); ok {
				resourceMetadata = object
				break
			}
		}
	}
	if resourceMetadata == nil {
		return nil, errors.New("The server publishes no OAuth metadata, so it does not use a sign-in Orbit knows. " +
			"Use a fixed header credential.")
	}
	resource, ok := resourceMetadata["resource"].(string)
	if !ok || !ResourceMatches(resource, mcpURL) {
		return nil, errors.New("The server's OAuth metadata names another resource.")
	}
	servers, _ := resourceMetadata["authorization_servers"].([]any)
	if len(servers) > 0 {
		issuer, _ = servers[0].(string)
	}
	if issuer == "" {
		if len(servers) == 0 || servers[0] == nil {
			return nil, errors.New("The server's OAuth metadata names no authorization server.")
		}
		if _, isString := servers[0].(string); !isString {
			return nil, errors.New("The server's OAuth metadata names no authorization server.")
		}
	}
	issuerURL, err := CheckURL(issuer, testHosts)
	if err != nil {
		return nil, errors.New(said(err))
	}
	found, err := s.authorizationServer(ctx, issuerURL, issuer)
	if err != nil {
		return nil, err
	}
	found.Resource = resource
	found.Scope = challengeScope
	if scope != "" {
		found.Scope = &scope
	} else if found.Scope == nil {
		if supported := jsonStrings(resourceMetadata["scopes_supported"]); len(supported) > 0 {
			joined := strings.Join(supported, " ")
			found.Scope = &joined
		}
	}
	return found, nil
}

// authorizationServer reads the metadata of the authorization server issuer.
func (s *Service) authorizationServer(ctx context.Context, issuerURL *url.URL, issuer string) (*discovery, error) {
	for _, candidate := range AuthorizationServerURLs(issuerURL) {
		if status, document, err := s.outbound.GetJSON(ctx, candidate); err == nil && status == 200 {
			if object, ok := document.(map[string]any); ok {
				return CheckedMetadata(object, issuer, s.outbound.testHosts)
			}
		}
	}
	return nil, errors.New("The authorization server publishes no metadata Orbit can read.")
}

// register is the client Orbit signs in as: the workspace's registered app when the issuer needs one
// (oauth_apps.go), else in the MCP spec's order the client ID metadata document when the server takes one (a public
// client, so the server must allow "none" at the token endpoint), else dynamic client registration (RFC 7591).
func (s *Service) register(ctx context.Context, workspaceID string, d *discovery, redirectURI string) (*registeredClient, error) {
	if app := oauthAppFor(d.Issuer); app != nil {
		client, err := s.appClient(ctx, workspaceID, app)
		if err != nil {
			slog.Warn("agent integration oauth app", "app", app.ID, "error", err.Error())
			return nil, errors.New("Try again in a moment.")
		}
		if client == nil {
			return nil, errors.New(app.Name + " sign-in needs an OAuth app first: an owner or admin sets it up in " +
				"Settings → Connectors (Set up " + app.Name + " sign-in).")
		}
		if slices.Contains(d.AuthMethods, "client_secret_basic") && !slices.Contains(d.AuthMethods, "client_secret_post") {
			client.AuthMethod = "client_secret_basic"
		}
		return client, nil
	}
	if d.CIMD && s.clientMetadataURL != "" && (len(d.AuthMethods) == 0 || slices.Contains(d.AuthMethods, "none")) {
		return &registeredClient{ClientID: s.clientMetadataURL, AuthMethod: "none"}, nil
	}
	if d.RegistrationEndpoint == nil {
		if d.CIMD {
			return nil, errors.New("The authorization server takes only a client ID metadata document, and this Orbit " +
				"server has no public one: set ORBIT_AGENT_MCP_CLIENT_METADATA_URL to a public https URL that serves " +
				MCPClientMetadataPath + ".")
		}
		return nil, errors.New("The authorization server offers neither a client ID metadata document nor dynamic " +
			"client registration, so Orbit cannot sign in to it. If the service gives you a token, use a fixed header " +
			"credential.")
	}
	endpoint, err := parseURL(*d.RegistrationEndpoint)
	if err != nil {
		return nil, errors.New("The registration endpoint is not valid.")
	}
	method := authMethod(d.AuthMethods)
	body := map[string]any{"client_name": "Orbit", "redirect_uris": []string{redirectURI},
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": method, "application_type": "web"}
	if d.Scope != nil {
		body["scope"] = *d.Scope
	}
	status, answer, err := s.outbound.PostJSON(ctx, endpoint, body)
	if err != nil {
		return nil, errors.New(said(err))
	}
	if status < 200 || status > 299 {
		return nil, errors.New("The client registration failed: " + tokenFailure(status, answer) + ".")
	}
	object, _ := answer.(map[string]any)
	clientID, _ := object["client_id"].(string)
	if clientID == "" || len(clientID) > 1_024 {
		return nil, errors.New("The client registration answered without a client ID.")
	}
	client := &registeredClient{ClientID: clientID, AuthMethod: "none"}
	if secret, ok := object["client_secret"].(string); ok && secret != "" && len(secret) <= 4_096 {
		client.ClientSecret = &secret
		client.AuthMethod = method
		if answered, ok := object["token_endpoint_auth_method"].(string); ok &&
			slices.Contains([]string{"none", "client_secret_post", "client_secret_basic"}, answered) {
			client.AuthMethod = answered
		}
	}
	return client, nil
}

// startConnect starts a Connect for the session: discovery, registration, and a single-use state. Returns the
// authorization URL for the admin's browser, or what went wrong (no secrets in it).
// scope is asked for (empty: what the server names), required must be granted.
func (s *Service) startConnect(ctx context.Context, workspaceID id.ID, integrationID, mcpURL, scope, required, issuer string,
	sessionID, userID id.ID, thread *signInThread, personal bool, from string) (string, error) {
	if s.appKey == nil {
		return "", errors.New("The server has no ORBIT_APP_KEY, so it cannot keep a sign-in.")
	}
	if s.publicOrigin == "" {
		return "", errors.New("The server has no public URL to come back to.")
	}
	parsed, err := parseURL(mcpURL)
	if err != nil {
		return "", errors.New("The URL is not valid.")
	}
	found, err := s.discover(ctx, parsed, scope, issuer)
	if err != nil {
		return "", err
	}
	redirectURI := s.publicOrigin + MCPCallbackPath
	client, err := s.register(ctx, workspaceID.String(), found, redirectURI)
	if err != nil {
		return "", err
	}
	p := &pending{Verifier: randomToken(), Discovery: *found, Client: *client, MCPURL: mcpURL, RedirectURI: redirectURI,
		Thread: thread, Personal: personal, From: from, RequiredScope: required}
	stateValue := randomToken()
	authorize, err := authorizeURL(p, stateValue)
	if err != nil {
		return "", err
	}
	sealed, err := sealJSON(s.appKey, p)
	if err != nil {
		return "", errors.New("The sign-in cannot be sealed.")
	}
	now := int64(timestamp.Now())
	pool := s.db.Pool()
	if _, err := pool.ExecContext(ctx, "DELETE FROM agent_integration_oauth_states WHERE expires_at <= $1", now); err == nil {
		_, err = pool.ExecContext(ctx, "INSERT INTO agent_integration_oauth_states (state_hash, integration_id, session_id, "+
			"user_id, sealed, created_at, expires_at, personal) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)", Hash(stateValue),
			integrationID, sessionID, userID, sealed, now, now+stateLifetimeMs, boolFlag(personal))
		if err != nil {
			slog.Warn("agent integration connect", "error", err.Error())
			return "", errors.New("Try again in a moment.")
		}
	} else {
		slog.Warn("agent integration connect", "error", err.Error())
		return "", errors.New("Try again in a moment.")
	}
	return authorize, nil
}

// startedConnect is a Connect that the callback took (and so used up).
type startedConnect struct {
	integrationID, sessionID, userID string
	pending                          pending
}

// takeConnect takes the Connect of state out of the database: it works once. nil when it is unknown, expired or
// cannot be opened.
func (s *Service) takeConnect(ctx context.Context, state string) (*startedConnect, error) {
	var (
		started   startedConnect
		sealed    []byte
		expiresAt int64
	)
	err := s.db.Pool().QueryRowContext(ctx, "DELETE FROM agent_integration_oauth_states WHERE state_hash = $1 "+
		"RETURNING integration_id, session_id, user_id, sealed, expires_at", Hash(state)).
		Scan(&started.integrationID, &started.sessionID, &started.userID, &sealed, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if expiresAt <= int64(timestamp.Now()) {
		return nil, nil
	}
	if openJSON(s.appKey, sealed, &started.pending) != nil {
		return nil, nil
	}
	return &started, nil
}

// finishConnect exchanges the code for tokens. The error is fixed text, without anything from the answer.
func (s *Service) finishConnect(ctx context.Context, started *startedConnect, code string, iss *string) (*connection,
	*oauthTokens, error) {
	p := &started.pending
	d := &p.Discovery
	if !IssOK(iss, d.Issuer, d.IssRequired) {
		return nil, nil, errors.New("The answer came from another authorization server.")
	}
	tokenURL, err := parseURL(d.TokenEndpoint)
	if err != nil {
		return nil, nil, errors.New("The token endpoint is not valid.")
	}
	form, basic := p.Client.form(withResource([][2]string{{"grant_type", "authorization_code"}, {"code", code},
		{"redirect_uri", p.RedirectURI}, {"code_verifier", p.Verifier}}, d.Resource))
	status, answer, err := s.outbound.TokenRequest(ctx, tokenURL, form, basic)
	if err != nil {
		return nil, nil, errors.New(said(err))
	}
	if status < 200 || status > 299 {
		return nil, nil, errors.New("The token request failed: " + tokenFailure(status, answer) + ".")
	}
	tokens, err := parseTokens(answer, int64(timestamp.Now()))
	if err != nil {
		return nil, nil, errors.New(Capitalized("the token request failed: " + err.Error()))
	}
	if tokens.scope != nil {
		granted := strings.Fields(*tokens.scope)
		for _, required := range strings.Fields(p.RequiredScope) {
			if !slices.Contains(granted, required) {
				return nil, nil, errScopeNotGranted
			}
		}
	}
	client := p.Client
	if client.App != "" {
		client.ClientSecret = nil
	}
	conn := &connection{Issuer: d.Issuer, TokenEndpoint: d.TokenEndpoint, Resource: d.Resource, Client: client,
		AccessToken: tokens.accessToken, AccessExpiresAt: tokens.accessExpiresAt, RefreshToken: tokens.refreshToken}
	if tokens.scope != nil {
		conn.Scope = *tokens.scope
	}
	return conn, tokens, nil
}

// saveConnection saves a new connection, unless the integration's URL (or, for a person's own, its connect mode)
// changed since the start.
func (s *Service) saveConnection(ctx context.Context, started *startedConnect, conn *connection, tokens *oauthTokens) (bool, error) {
	return s.storeConnection(ctx, started.integrationID, started.pending.MCPURL, started.pending.Personal,
		started.userID, conn, tokens.account, tokens.grantExpiresAt())
}

// storeConnection saves conn as the integration's sign-in (personal: user's own) while its URL is still mcpURL and its
// connect mode allows it. The team's replaces the header credential: the token is the credential now.
func (s *Service) storeConnection(ctx context.Context, integrationID, mcpURL string, personal bool, user string,
	conn *connection, account *string, grantExpiresAt *int64) (bool, error) {
	sealed, err := sealJSON(s.appKey, conn)
	if err != nil {
		return false, nil
	}
	now := int64(timestamp.Now())
	pool := s.db.Pool()
	if personal {
		result, err := pool.ExecContext(ctx, "INSERT INTO agent_integration_user_connections (integration_id, user_id, "+
			"oauth_sealed_connection, oauth_account, oauth_connected_at, oauth_grant_expires_at) "+
			"SELECT id, $1, $2, $3, $4, $5 FROM agent_integrations WHERE id = $6 AND url = $7 AND kind = 'mcp' "+
			"AND connect_mode <> 'team' "+
			"ON CONFLICT (integration_id, user_id) DO UPDATE SET oauth_sealed_connection = excluded.oauth_sealed_connection, "+
			"oauth_account = excluded.oauth_account, oauth_connected_at = excluded.oauth_connected_at, "+
			"oauth_grant_expires_at = excluded.oauth_grant_expires_at, oauth_invalid_at = NULL, "+
			"oauth_invalid_reason = NULL, oauth_refresh_until = NULL, oauth_expiry_notice_at = NULL",
			user, sealed, account, now, grantExpiresAt, integrationID, mcpURL)
		if err != nil {
			return false, err
		}
		n, _ := result.RowsAffected()
		return n == 1, nil
	}
	result, err := pool.ExecContext(ctx, "UPDATE agent_integrations SET oauth_sealed_connection = $1, "+
		"oauth_account = $2, oauth_connected_at = $3, oauth_grant_expires_at = $4, oauth_invalid_at = NULL, "+
		"oauth_invalid_reason = NULL, oauth_refresh_until = NULL, "+
		"oauth_expiry_notice_at = NULL, sealed_secret = NULL, auth_header = NULL, "+
		"updated_at = CASE WHEN updated_at >= $3 THEN updated_at + 1 ELSE $3 END "+
		"WHERE id = $5 AND url = $6 AND kind = 'mcp' AND connect_mode <> 'personal'", sealed, account, now,
		grantExpiresAt, integrationID, mcpURL)
	if err != nil {
		return false, err
	}
	n, _ := result.RowsAffected()
	return n == 1, nil
}

func loadConnection(ctx context.Context, q db.Querier, ref connRef) ([]byte, bool, bool, error) {
	var (
		sealed    []byte
		invalidAt sql.NullInt64
	)
	where, args := ref.where(1)
	err := q.QueryRowContext(ctx, "SELECT oauth_sealed_connection, oauth_invalid_at FROM "+ref.table()+" WHERE "+where,
		args...).Scan(&sealed, &invalidAt)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && sealed == nil) {
		return nil, false, false, nil
	}
	if err != nil {
		return nil, false, false, err
	}
	return sealed, invalidAt.Valid, true, nil
}

func connectionUnavailable(err error) error {
	slog.Warn("agent integration connection", "error", err.Error())
	return refusedOut("Try again in a moment.")
}

func (s *Service) openedConnection(sealed []byte) (*connection, error) {
	var conn connection
	if openJSON(s.appKey, sealed, &conn) != nil {
		return nil, refusedOut("The saved sign-in cannot be opened. Click Reconnect.")
	}
	return &conn, nil
}

// connectionAccess is the access token of an integration's connection: the saved one while it is fresh and not
// failed (a token the server refused), else a renewed one. One server at a time renews a connection (a rotating
// refresh token works only once): the others wait for its token.
func (s *Service) connectionAccess(ctx context.Context, ref connRef, failed *string) (string, error) {
	if s.appKey == nil {
		return "", refusedOut("The server has no ORBIT_APP_KEY to open the credential.")
	}
	usable := func(sealed []byte) (string, bool, error) {
		conn, err := s.openedConnection(sealed)
		if err != nil {
			return "", false, err
		}
		ok := conn.fresh(int64(timestamp.Now())) && (failed == nil || *failed != conn.AccessToken)
		return conn.AccessToken, ok, nil
	}
	check := func() ([]byte, string, bool, error) {
		sealed, invalid, found, err := loadConnection(ctx, s.db.Pool(), ref)
		if err != nil {
			return nil, "", false, connectionUnavailable(err)
		}
		if !found || invalid {
			return nil, "", false, &OutboundError{kind: outReconnect}
		}
		token, ok, err := usable(sealed)
		return sealed, token, ok, err
	}
	if _, token, ok, err := check(); err != nil || ok {
		return token, err
	}
	lock := s.connectLocks.of(ref.key())
	lock.Lock()
	defer lock.Unlock()
	// Another call may have renewed it while this one waited.
	sealed, token, ok, err := check()
	if err != nil || ok {
		return token, err
	}
	deadline := time.Now().Add(refreshLeaseMs * time.Millisecond)
	for {
		claimed, err := s.claimRefresh(ctx, ref, sealed)
		if err != nil {
			return "", connectionUnavailable(err)
		}
		if claimed {
			return s.refreshConnection(ctx, ref, sealed)
		}
		if time.Now().After(deadline) {
			return "", refusedOut("Another server is renewing the sign-in. Try again in a moment.")
		}
		select {
		case <-ctx.Done():
			return "", connectionUnavailable(ctx.Err())
		case <-time.After(refreshWaitPoll):
		}
		if sealed, token, ok, err = check(); err != nil || ok {
			return token, err
		}
	}
}

// claimRefresh takes the refresh lease of the sealed connection; false while another server holds it, or when the
// connection changed or was marked.
func (s *Service) claimRefresh(ctx context.Context, ref connRef, sealed []byte) (bool, error) {
	now := int64(timestamp.Now())
	where, args := ref.where(4)
	result, err := s.db.Pool().ExecContext(ctx, "UPDATE "+ref.table()+" SET oauth_refresh_until = $1 "+
		"WHERE "+where+" AND oauth_sealed_connection = $2 AND oauth_invalid_at IS NULL "+
		"AND (oauth_refresh_until IS NULL OR oauth_refresh_until < $3)", append([]any{now + refreshLeaseMs, sealed, now},
		args...)...)
	if err != nil {
		return false, err
	}
	n, _ := result.RowsAffected()
	return n == 1, nil
}

// refreshConnection renews the access token with the refresh token and saves it over sealed only, under the
// refresh lease. A network error, HTTP 429 or 5xx is tried again after a pause. Only a definite refusal
// (invalid_grant, invalid_client, unauthorized_client, or 401) marks the connection "needs reconnect", with the
// server's reason, unless another server saved a new one meanwhile.
func (s *Service) refreshConnection(ctx context.Context, ref connRef, sealed []byte) (string, error) {
	integrationID := ref.integrationID
	where, args := ref.where(2)
	defer func() {
		// Ends the lease when nothing was saved (a save ends it too).
		_, _ = s.db.Pool().ExecContext(context.WithoutCancel(ctx), "UPDATE "+ref.table()+" SET "+
			"oauth_refresh_until = NULL WHERE "+where+" AND oauth_sealed_connection = $1", append([]any{sealed}, args...)...)
	}()
	conn, err := s.openedConnection(sealed)
	if err != nil {
		return "", err
	}
	if conn.RefreshToken == nil {
		return s.markInvalid(ctx, ref, sealed, "the service gave no refresh token, so the sign-in ended with its access token")
	}
	tokenURL, err := parseURL(conn.TokenEndpoint)
	if err != nil {
		return "", refusedOut("The token endpoint is not valid.")
	}
	client, err := s.refreshClient(ctx, ref, conn)
	if err != nil {
		return "", connectionUnavailable(err)
	}
	if client == nil {
		return s.markInvalid(ctx, ref, sealed, "the OAuth app of this sign-in was removed in Orbit")
	}
	form, basic := client.form(withResource([][2]string{{"grant_type", "refresh_token"},
		{"refresh_token", *conn.RefreshToken}}, conn.Resource))
	var (
		status int
		answer any
	)
	for attempt := 0; ; attempt++ {
		status, answer, err = s.outbound.TokenRequest(ctx, tokenURL, form, basic)
		if !retryableRefresh(status, err) || attempt == len(refreshPauses) {
			break
		}
		why := oauthReason(status, answer)
		if err != nil {
			why = err.Error()
		}
		slog.Warn("agent integration token refresh failed, trying again", "integration_id", integrationID,
			"attempt", attempt+1, "reason", why)
		select {
		case <-ctx.Done():
			return "", connectionUnavailable(ctx.Err())
		case <-time.After(refreshPauses[attempt]):
		}
	}
	if err != nil {
		slog.Warn("agent integration token refresh failed", "integration_id", integrationID, "reason", err.Error())
		return "", err
	}
	if refusedRefresh(status, answer) {
		return s.markInvalid(ctx, ref, sealed, oauthReason(status, answer))
	}
	if status < 200 || status > 299 {
		slog.Warn("agent integration token refresh failed", "integration_id", integrationID,
			"reason", oauthReason(status, answer))
		return "", tokenOut(oauthReason(status, answer))
	}
	tokens, err := parseTokens(answer, int64(timestamp.Now()))
	if err != nil {
		return "", tokenOut(err.Error())
	}
	renewed := *conn
	renewed.AccessToken, renewed.AccessExpiresAt = tokens.accessToken, tokens.accessExpiresAt
	// Without a new refresh token (no rotation), the old one stays.
	if tokens.refreshToken != nil {
		renewed.RefreshToken = tokens.refreshToken
	}
	sealedNew, err := sealJSON(s.appKey, &renewed)
	if err != nil {
		return "", refusedOut("The sign-in cannot be sealed.")
	}
	// The renewed grant is good, also when a server of an older version marked it meanwhile.
	saveWhere, saveArgs := ref.where(4)
	if _, err := s.db.Pool().ExecContext(ctx, "UPDATE "+ref.table()+" SET oauth_sealed_connection = $1, "+
		"oauth_grant_expires_at = COALESCE($2, oauth_grant_expires_at), oauth_refresh_until = NULL, "+
		"oauth_invalid_at = NULL, oauth_invalid_reason = NULL WHERE "+saveWhere+" AND oauth_sealed_connection = $3",
		append([]any{sealedNew, tokens.refreshExpiresAt, sealed}, saveArgs...)...); err != nil {
		return "", connectionUnavailable(err)
	}
	return renewed.AccessToken, nil
}

// retryableRefresh: the refresh failed on the way (network), or the server is busy or broken for now.
func retryableRefresh(status int, err error) bool {
	if err != nil {
		var out *OutboundError
		return errors.As(err, &out) && (out.kind == outToken || out.kind == outNetwork)
	}
	return status == 429 || status >= 500
}

// refusedRefresh: the server refused the refresh token or the client for good; only a new sign-in helps.
func refusedRefresh(status int, answer any) bool {
	object, _ := answer.(map[string]any)
	code, _ := object["error"].(string)
	switch {
	case status != 400 && status != 401:
		return false
	case code == "invalid_grant" || code == "invalid_client" || code == "unauthorized_client":
		return true
	}
	return status == 401 && code == ""
}

// oauthReason is a token error to show and log: its OAuth error code and description (RFC 6749 5.2), and the
// status. Never the body; the description keeps only letters, digits and plain punctuation, at most 200.
func oauthReason(status int, answer any) string {
	object, _ := answer.(map[string]any)
	code, _ := object["error"].(string)
	description, _ := object["error_description"].(string)
	var clean []rune
	for _, r := range description {
		if len(clean) == 200 {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune(" .,:;'_-", r):
			clean = append(clean, r)
		default:
			clean = append(clean, ' ')
		}
	}
	shownDescription := strings.Join(strings.Fields(string(clean)), " ")
	reason := fmt.Sprintf("HTTP %d", status)
	if oauthErrorCode(code) {
		reason = code + ", " + reason
	}
	if shownDescription != "" {
		reason = shownDescription + " (" + reason + ")"
	}
	return reason
}

// markInvalid marks the connection "needs reconnect" with the server's reason when it is still sealed. When
// another server saved a new one meanwhile, its token is used instead.
func (s *Service) markInvalid(ctx context.Context, ref connRef, sealed []byte, reason string) (string, error) {
	integrationID := ref.integrationID
	where, args := ref.where(4)
	result, err := s.db.Pool().ExecContext(ctx, "UPDATE "+ref.table()+" SET oauth_invalid_at = $1, "+
		"oauth_invalid_reason = $2, oauth_refresh_until = NULL "+
		"WHERE "+where+" AND oauth_sealed_connection = $3 AND oauth_invalid_at IS NULL",
		append([]any{timestamp.Now(), reason, sealed}, args...)...)
	if err != nil {
		return "", connectionUnavailable(err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		current, invalid, found, err := loadConnection(ctx, s.db.Pool(), ref)
		if err != nil {
			return "", connectionUnavailable(err)
		}
		if found && !invalid && !bytes.Equal(current, sealed) {
			conn, err := s.openedConnection(current)
			if err != nil {
				return "", err
			}
			slog.Info("agent integration refresh refused, another server renewed it", "integration_id", integrationID)
			return conn.AccessToken, nil
		}
	}
	slog.Warn("agent integration sign-in needs a reconnect", "integration_id", integrationID, "reason", reason)
	return "", &OutboundError{kind: outReconnect}
}
