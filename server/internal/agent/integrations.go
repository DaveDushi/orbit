package agent

// Tools outside Orbit for the team agent: remote MCP servers and HTTP APIs that
// workspace owners and admins set up. Orbit keeps the one shared credential of each (sealed with the app key) and
// makes every external call itself (outbound.go); the sidecar only names a tool and its arguments with the driver's
// agent session.
//
//   - /api/v1/workspaces/{id}/agent-integrations…: set up, test and remove (owners and admins, normal sessions only).
//   - /api/v1/workspaces/{id}/agent-tools…: the tools the driver's role and the run's agent may use, and a call
//     (agent sessions of the driver of a running thread only).
//
// A write (an MCP tool that is not read-only, an HTTP method other than GET or HEAD) runs only after the driver
// answered "yes" in the thread (approvals.go).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
	"github.com/coollabsio/orbit/server/internal/session"
)

var (
	integrationRoles   = []string{"owner", "admin", "member"}
	integrationMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}
)

const (
	// ToolSeparator separates the integration's slug from the tool in the agent's tool names.
	ToolSeparator     = "__"
	apiTool           = "api_request"
	defaultAuthHeader = "Authorization"
	maxIntegrations   = 50
	maxArgumentBytes  = 64 * 1024
	maxSchemaBytes    = 8 * 1024
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		admin := "/api/v1/workspaces/{workspace_id}/agent-integrations"
		tools := "/api/v1/workspaces/{workspace_id}/agent-tools"
		r.HandleUndocumented("GET "+admin, s.listIntegrations)
		r.HandleUndocumented("POST "+admin, s.createIntegration)
		r.HandleUndocumented("PATCH "+admin+"/{integration_id}", s.updateIntegration)
		r.HandleUndocumented("DELETE "+admin+"/{integration_id}", s.removeIntegration)
		r.HandleUndocumented("POST "+admin+"/{integration_id}/test", s.testIntegration)
		r.HandleUndocumented("POST "+admin+"/{integration_id}/oauth", s.connectStart)
		r.HandleUndocumented("DELETE "+admin+"/{integration_id}/oauth", s.disconnectIntegration)
		r.HandleUndocumented("GET "+MCPCallbackPath, s.connectCallback)
		r.HandleUndocumented("GET "+tools, s.agentTools)
		r.HandleUndocumented("POST "+tools+"/call", s.callTool)
	})
}

// ---------------------------------------------------------------------------------------------
// Storage.

// connectionView is what admins see of an MCP server's sign-in.
type connectionView struct {
	Account        *string `json:"account"`
	ConnectedAt    *int64  `json:"connected_at"`
	GrantExpiresAt *int64  `json:"grant_expires_at"`
	NeedsReconnect bool    `json:"needs_reconnect"`
	// InvalidReason is why the last refresh was refused: the server's OAuth error, never a token.
	InvalidReason *string `json:"invalid_reason"`
}

// Integration is one row of agent_integrations (the sealed tokens of a sign-in are never loaded).
type Integration struct {
	ID, Slug, Name, Kind, URL string
	authHeader                *string
	sealedSecret              []byte
	oauthTokenURL             *string
	oauthSealedClient         []byte
	testPath                  *string
	graphqlReadPath           *string
	graphqlReadsEnabled       bool
	allowedRoles              []string
	enabledTools              []string
	AllowedMethods            []string
	// tools is an MCP server's tools at the last test; nil before one.
	tools          []any
	toolsChecked   *int64
	createdAt      int64
	UpdatedAt      int64
	connection     *connectionView
	dropConnection bool
	// ConnectMode is who signs in: team, personal or either (connectors.go). CatalogID: the catalog entry it came from.
	ConnectMode string
	CatalogID   *string
	// dropPersonal: the save removes every person's own sign-in (another server, or the team's only now).
	dropPersonal bool
}

const integrationColumns = "id, slug, name, kind, url, auth_header, sealed_secret, oauth_token_url, " +
	"oauth_sealed_client, test_path, graphql_read_path, graphql_reads_enabled, allowed_roles, enabled_tools, " +
	"allowed_methods, tools, tools_checked_at, created_at, updated_at, " +
	"CASE WHEN oauth_sealed_connection IS NOT NULL THEN 1 ELSE 0 END AS oauth_connected, " +
	"oauth_account, oauth_connected_at, oauth_grant_expires_at, oauth_invalid_at, oauth_invalid_reason, connect_mode, catalog_id"

func stringList(text string) []string {
	var list []string
	if json.Unmarshal([]byte(text), &list) != nil || list == nil {
		return []string{}
	}
	return list
}

func scanIntegration(row interface{ Scan(...any) error }) (*Integration, error) {
	var (
		i                                        Integration
		authHeader, tokenURL, testPath, gqlPath  sql.NullString
		roles, enabled, methods                  string
		tools, account, invalidReason, catalogID sql.NullString
		checked, connectedAt, grantAt, invalidAt sql.NullInt64
		gqlEnabled, connected                    db.Flag
	)
	if err := row.Scan(&i.ID, &i.Slug, &i.Name, &i.Kind, &i.URL, &authHeader, &i.sealedSecret, &tokenURL,
		&i.oauthSealedClient, &testPath, &gqlPath, &gqlEnabled, &roles, &enabled, &methods, &tools, &checked,
		&i.createdAt, &i.UpdatedAt, &connected, &account, &connectedAt, &grantAt, &invalidAt,
		&invalidReason, &i.ConnectMode, &catalogID); err != nil {
		return nil, err
	}
	i.authHeader, i.oauthTokenURL, i.testPath, i.graphqlReadPath = nullString(authHeader), nullString(tokenURL),
		nullString(testPath), nullString(gqlPath)
	i.graphqlReadsEnabled = bool(gqlEnabled)
	i.allowedRoles, i.enabledTools, i.AllowedMethods = stringList(roles), stringList(enabled), stringList(methods)
	if tools.Valid {
		var list []any
		if jsonx.Decode([]byte(tools.String), &list) == nil {
			i.tools = list
			if i.tools == nil {
				i.tools = []any{}
			}
		}
	}
	i.toolsChecked = nullInt(checked)
	i.CatalogID = nullString(catalogID)
	if connected {
		i.connection = &connectionView{Account: nullString(account), ConnectedAt: nullInt(connectedAt),
			GrantExpiresAt: nullInt(grantAt), NeedsReconnect: invalidAt.Valid}
		if invalidAt.Valid {
			i.connection.InvalidReason = nullString(invalidReason)
		}
	}
	return &i, nil
}

// Allows: the driver's role may use the integration.
func (i *Integration) Allows(role string) bool { return slices.Contains(i.allowedRoles, role) }

func toolName(tool any) (string, bool) {
	object, _ := tool.(map[string]any)
	name, ok := object["name"].(string)
	return name, ok
}

func (i *Integration) mcpTool(name string) map[string]any {
	for _, tool := range i.tools {
		if found, ok := toolName(tool); ok && found == name {
			return tool.(map[string]any)
		}
	}
	return nil
}

func readOnlyTool(tool map[string]any) bool {
	annotations, _ := tool["annotations"].(map[string]any)
	hint, _ := annotations["readOnlyHint"].(bool)
	return hint
}

// credential is the open credential, only for the call that needs it.
func (i *Integration) credential(key *[32]byte) (*Credential, error) {
	if i.authHeader == nil || i.sealedSecret == nil {
		return nil, nil
	}
	if key == nil {
		return nil, errors.New("The server has no ORBIT_APP_KEY to open the credential.")
	}
	value, err := secretbox.DecryptSecret(key, i.sealedSecret)
	if err != nil {
		return nil, errors.New("The saved credential cannot be opened. Enter it again.")
	}
	return &Credential{Name: *i.authHeader, Value: value}, nil
}

func (i *Integration) usesOAuth() bool { return i.oauthTokenURL != nil && i.oauthSealedClient != nil }

type oauthTarget struct {
	tokenURL *url.URL
	client   OAuthClient
}

// oauth is the token URL and the open client, only for the call that needs them.
func (i *Integration) oauth(key *[32]byte) (*oauthTarget, error) {
	if i.oauthTokenURL == nil || i.oauthSealedClient == nil {
		return nil, nil
	}
	if key == nil {
		return nil, errors.New("The server has no ORBIT_APP_KEY to open the credential.")
	}
	cannotOpen := errors.New("The saved client cannot be opened. Enter it again.")
	text, err := secretbox.DecryptSecret(key, i.oauthSealedClient)
	if err != nil {
		return nil, cannotOpen
	}
	var client OAuthClient
	if json.Unmarshal([]byte(text), &client) != nil {
		return nil, cannotOpen
	}
	tokenURL, err := parseURL(*i.oauthTokenURL)
	if err != nil {
		return nil, errors.New("The token URL is not valid.")
	}
	return &oauthTarget{tokenURL, client}, nil
}

func (i *Integration) tokenCredential(token string) *Credential {
	header := defaultAuthHeader
	if i.authHeader != nil {
		header = *i.authHeader
	}
	return TokenCredential(token, header)
}

// JobScope is why a job may not write with tool of this integration, if it may not.
func (i *Integration) JobScope(tool string, method, path *string, mutations []string) error {
	if i.Kind == "mcp" {
		found := i.mcpTool(tool)
		if found == nil || !slices.Contains(i.enabledTools, tool) {
			return errors.New("This tool is not turned on for the agent.")
		}
		if readOnlyTool(found) {
			return errors.New("This tool only reads: it needs no job.")
		}
		if method != nil || path != nil || len(mutations) > 0 {
			return errors.New("A job of an MCP tool has no method, path or mutations.")
		}
		return nil
	}
	if tool != apiTool {
		return errors.New("This API has one tool: api_request.")
	}
	if method == nil {
		return errors.New("Give the job's method.")
	}
	upper := strings.ToUpper(*method)
	if !slices.Contains(i.AllowedMethods, upper) {
		return errors.New("This method is not allowed for this API.")
	}
	if upper == "GET" || upper == "HEAD" {
		return errors.New("Reads need no approval, so they need no job.")
	}
	if path == nil {
		return errors.New("Give the job's path, starting with /.")
	}
	base, err := parseURL(i.URL)
	if err != nil {
		return errors.New("The API's base URL is not valid.")
	}
	if _, err := JoinAPIURL(base, *path, nil); err != nil {
		return errors.New("The path must stay below the API's base URL.")
	}
	if i.graphqlReadPath != nil && *i.graphqlReadPath == *path && len(mutations) == 0 {
		return errors.New("Name the GraphQL mutations the job runs (mutations).")
	}
	return nil
}

func loadIntegrations(ctx context.Context, q db.Querier, workspaceID id.ID) ([]*Integration, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+integrationColumns+" FROM agent_integrations WHERE workspace_id = $1 "+
		"ORDER BY lower(name), id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*Integration
	for rows.Next() {
		integration, err := scanIntegration(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, integration)
	}
	return list, rows.Err()
}

// LoadIntegration is the integration whose column ("id" or "slug", never input) is value; nil when none.
func LoadIntegration(ctx context.Context, q db.Querier, workspaceID id.ID, column, value string) (*Integration, error) {
	integration, err := scanIntegration(q.QueryRowContext(ctx, "SELECT "+integrationColumns+
		" FROM agent_integrations WHERE workspace_id = $1 AND "+column+" = $2", workspaceID, value))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return integration, err
}

// recordIntegration writes an audit row in its own transaction; a failure is only logged.
func (s *Service) recordIntegration(ctx context.Context, workspaceID, actor id.ID, action string, outcome audit.Outcome,
	integrationID, requestID string, metadata any) {
	if requestID == "" {
		requestID = "agent-integration"
	}
	err := func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var resource *id.ID
		if parsed, err := id.Parse(integrationID); err == nil {
			resource = &parsed
		}
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actor, Action: action, Outcome: outcome,
			ResourceType: "agent_integration", ResourceID: resource, RequestID: requestID, Metadata: metadata,
			Now: timestamp.Now()}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("agent integration audit", "error", err.Error(), "action", action)
	}
}

// ---------------------------------------------------------------------------------------------
// What the admin sees. The secret never leaves Orbit: only whether one is set.

type integrationToolView struct {
	Name        string  `json:"name"`
	Title       *string `json:"title"`
	Description string  `json:"description"`
	ReadOnly    bool    `json:"read_only"`
	Enabled     bool    `json:"enabled"`
	// App: the tool shows an MCP App in chat. AppOnly: only its app may call it; the agent never sees it.
	App     bool `json:"app"`
	AppOnly bool `json:"app_only"`
}

type integrationView struct {
	ID                  string                `json:"id"`
	Slug                string                `json:"slug"`
	Name                string                `json:"name"`
	Kind                string                `json:"kind"`
	URL                 string                `json:"url"`
	AuthHeader          *string               `json:"auth_header"`
	AuthType            string                `json:"auth_type"`
	Connection          *connectionView       `json:"connection"`
	OAuthTokenURL       *string               `json:"oauth_token_url"`
	TestPath            *string               `json:"test_path"`
	GraphqlReadPath     *string               `json:"graphql_read_path"`
	GraphqlReadsEnabled bool                  `json:"graphql_reads_enabled"`
	SecretSet           bool                  `json:"secret_set"`
	AllowedRoles        []string              `json:"allowed_roles"`
	AllowedMethods      []string              `json:"allowed_methods"`
	Tools               []integrationToolView `json:"tools"`
	ToolsCheckedAt      *int64                `json:"tools_checked_at"`
	ConnectMode         string                `json:"connect_mode"`
	CatalogID           *string               `json:"catalog_id"`
	CreatedAt           int64                 `json:"created_at"`
	UpdatedAt           int64                 `json:"updated_at"`
}

func viewOf(i *Integration) integrationView {
	view := integrationView{ID: i.ID, Slug: i.Slug, Name: i.Name, Kind: i.Kind, URL: i.URL, AuthHeader: i.authHeader,
		Connection: i.connection, OAuthTokenURL: i.oauthTokenURL, TestPath: i.testPath,
		GraphqlReadPath: i.graphqlReadPath, GraphqlReadsEnabled: i.graphqlReadsEnabled,
		SecretSet: i.sealedSecret != nil || i.usesOAuth(), AllowedRoles: i.allowedRoles,
		AllowedMethods: i.AllowedMethods, ToolsCheckedAt: i.toolsChecked, ConnectMode: i.ConnectMode,
		CatalogID: i.CatalogID, CreatedAt: i.createdAt, UpdatedAt: i.UpdatedAt}
	switch {
	case i.connection != nil:
		view.AuthType = "connect"
	case i.usesOAuth():
		view.AuthType = "oauth"
	case i.sealedSecret != nil:
		view.AuthType = "header"
	default:
		view.AuthType = "none"
	}
	if i.tools != nil {
		view.Tools = []integrationToolView{}
		for _, tool := range i.tools {
			name, ok := toolName(tool)
			if !ok {
				continue
			}
			object := tool.(map[string]any)
			entry := integrationToolView{Name: name, Enabled: slices.Contains(i.enabledTools, name),
				ReadOnly: readOnlyTool(object), App: resourceURI(object) != "", AppOnly: !visibleTo(object, "model")}
			if title, ok := object["title"].(string); ok {
				entry.Title = &title
			}
			entry.Description, _ = object["description"].(string)
			view.Tools = append(view.Tools, entry)
		}
	}
	return view
}

// ---------------------------------------------------------------------------------------------
// Admin routes.

func integrationProblem(status int, code, detail string) error { return apiError(status, code, detail) }

// isAgentSession: sessionID belongs to an agent (of workspaceID, when given).
func isAgentSession(ctx context.Context, q db.Querier, sessionID id.ID, workspaceID *id.ID) (bool, error) {
	var found string
	err := q.QueryRowContext(ctx, "SELECT workspace_id FROM agent_sessions WHERE session_id = $1", sessionID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return workspaceID == nil || found == workspaceID.String(), nil
}

// integrationManager is the caller as an owner or admin of the workspace, with a normal (not an agent) session.
func (s *Service) integrationManager(c *httpx.Ctx) (*session.Session, id.ID, error) {
	current, err := s.auth.Require(c)
	if err != nil {
		return nil, id.ID{}, err
	}
	ctx := c.Context()
	agentSession, err := isAgentSession(ctx, s.db.Pool(), current.ID, nil)
	if err != nil {
		return nil, id.ID{}, unavailable(err)
	}
	if agentSession {
		return nil, id.ID{}, integrationProblem(http.StatusForbidden, "agent_scope", "The agent cannot use this route.")
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return nil, id.ID{}, err
	}
	actor, err := access.Actor(ctx, s.db.Pool(), workspaceID, current.User.ID)
	if err != nil {
		return nil, id.ID{}, unavailable(err)
	}
	if actor == nil {
		return nil, id.ID{}, notFound()
	}
	if !actor.Can(policy.AgentsManage) {
		return nil, id.ID{}, integrationProblem(http.StatusForbidden, "forbidden",
			"Only workspace owners and admins can set up agent tools.")
	}
	return current, workspaceID, nil
}

type integrationInput struct {
	Name                *string   `json:"name"`
	Slug                *string   `json:"slug"`
	Kind                *string   `json:"kind"`
	URL                 *string   `json:"url"`
	AuthHeader          *string   `json:"auth_header"`
	Secret              *string   `json:"secret"`
	OAuthTokenURL       *string   `json:"oauth_token_url"`
	OAuthClientID       *string   `json:"oauth_client_id"`
	OAuthClientSecret   *string   `json:"oauth_client_secret"`
	TestPath            *string   `json:"test_path"`
	GraphqlReadPath     *string   `json:"graphql_read_path"`
	GraphqlReadsEnabled *bool     `json:"graphql_reads_enabled"`
	AllowedRoles        *[]string `json:"allowed_roles"`
	EnabledTools        *[]string `json:"enabled_tools"`
	AllowedMethods      *[]string `json:"allowed_methods"`
	// ConnectMode: team, personal or either (MCP servers only; connectors.go).
	ConnectMode *string `json:"connect_mode"`
}

// SlugFrom is the tool prefix that name gives: lowercase ASCII letters and digits, other characters as one `_`.
func SlugFrom(name string) string {
	var slug strings.Builder
	for _, r := range name {
		if r < 128 {
			r = unicode.ToLower(r)
		}
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			slug.WriteRune(r)
		} else if slug.Len() > 0 && !strings.HasSuffix(slug.String(), "_") {
			slug.WriteByte('_')
		}
	}
	text := strings.TrimRight(slug.String(), "_")
	if len(text) > 32 {
		text = text[:32]
	}
	return strings.TrimRight(text, "_")
}

// ValidSlug is [a-z][a-z0-9_]{0,31} without `__`, which separates the slug from the tool name.
func ValidSlug(slug string) bool {
	if len(slug) < 1 || len(slug) > 32 || slug[0] < 'a' || slug[0] > 'z' || strings.Contains(slug, ToolSeparator) ||
		strings.HasSuffix(slug, "_") {
		return false
	}
	for _, r := range slug {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '_' {
			return false
		}
	}
	return true
}

// validAuthHeader: a header name that would not change how the request is sent, only who sends it.
func validAuthHeader(name string) bool {
	lower := strings.ToLower(name)
	return validHeaderName(name) && !strings.HasPrefix(lower, "mcp-param-") && !slices.Contains([]string{"host",
		"content-length", "content-type", "transfer-encoding", "connection", "accept", "mcp-session-id",
		"mcp-protocol-version", "mcp-method", "mcp-name"}, lower)
}

func subset(values []string, allowed []string) ([]string, bool) {
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		index := slices.IndexFunc(allowed, func(candidate string) bool { return strings.EqualFold(candidate, value) })
		if index < 0 {
			return nil, false
		}
		if !slices.Contains(result, allowed[index]) {
			result = append(result, allowed[index])
		}
	}
	return result, true
}

func appKeyMissing() error {
	return integrationProblem(http.StatusConflict, "app_key_missing",
		"The server has no ORBIT_APP_KEY, so it cannot keep a secret.")
}

func (s *Service) checkedOutboundURL(raw, invalidText, tooLong string) (string, error) {
	checked, err := CheckURL(raw, s.outbound.testHosts)
	if err != nil {
		var out *OutboundError
		if errors.As(err, &out) && out.kind == outRefused {
			return "", invalid(out.text)
		}
		return "", invalid(invalidText)
	}
	if len(raw) > 2_048 {
		return "", invalid(tooLong)
	}
	return urlString(checked), nil
}

// applyOAuth is the OAuth part of applyInput, after the base URL. An admin cannot read the client, so a change of
// where it (or a token) goes needs a new client.
func (s *Service) applyOAuth(current, next *Integration, input *integrationInput, headerGiven bool) error {
	tokenURL, clientID, clientSecret := input.OAuthTokenURL, input.OAuthClientID, input.OAuthClientSecret
	if tokenURL != nil && *tokenURL == "" {
		if clientID != nil || clientSecret != nil {
			return invalid("An OAuth client needs a token URL.")
		}
		next.oauthTokenURL, next.oauthSealedClient = nil, nil
		return nil
	}
	given := (tokenURL != nil && *tokenURL != "") || clientID != nil || clientSecret != nil
	if given && next.Kind != "http" {
		return invalid("Only HTTP APIs have OAuth client credentials.")
	}
	if tokenURL != nil {
		checked, err := s.checkedOutboundURL(*tokenURL, "The token URL is not valid.", "The token URL is too long.")
		if err != nil {
			return err
		}
		next.oauthTokenURL = &checked
	}
	var newClient *OAuthClient
	switch {
	case clientID == nil && clientSecret == nil:
	case clientID != nil && clientSecret != nil && strings.TrimSpace(*clientID) != "" && strings.TrimSpace(*clientSecret) != "":
		newClient = &OAuthClient{ClientID: strings.TrimSpace(*clientID), ClientSecret: strings.TrimSpace(*clientSecret)}
	default:
		return invalid("Enter both the client ID and the client secret.")
	}
	wasOAuth := current != nil && current.usesOAuth()
	if newClient != nil {
		if next.oauthTokenURL == nil {
			return invalid("Enter the token URL.")
		}
		if len(newClient.ClientID)+len(newClient.ClientSecret) > 8_192 {
			return invalid("The client ID and secret must be at most 8 KiB.")
		}
		if s.appKey == nil {
			return appKeyMissing()
		}
		text, _ := json.Marshal(newClient)
		sealed, err := secretbox.EncryptSecret(s.appKey, string(text))
		if err != nil {
			return invalid("The client cannot be sealed.")
		}
		next.oauthSealedClient, next.sealedSecret = sealed, nil
		if !wasOAuth && !headerGiven {
			next.authHeader = nil
		}
	} else if next.oauthTokenURL != nil {
		moved := current != nil && (current.URL != next.URL || !sameString(current.oauthTokenURL, next.oauthTokenURL))
		if moved || next.oauthSealedClient == nil {
			return invalid("A new base URL or token URL needs the client ID and secret again.")
		}
	}
	return nil
}

func sameString(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// testURL is what Test does a GET of: the test path below the base URL, else the base URL.
func testURL(i *Integration) (*url.URL, error) {
	base, err := parseURL(i.URL)
	if err != nil {
		return nil, refusedOut("The URL is not valid.")
	}
	if i.testPath != nil {
		return JoinAPIURL(base, "/"+*i.testPath, nil)
	}
	return base, nil
}

// applyInput is the integration after input, checked. current is nil on create.
func (s *Service) applyInput(current *Integration, input *integrationInput) (*Integration, error) {
	now := int64(timestamp.Now())
	var next Integration
	if current != nil {
		next = *current
		next.allowedRoles = slices.Clone(current.allowedRoles)
		next.enabledTools = slices.Clone(current.enabledTools)
		next.AllowedMethods = slices.Clone(current.AllowedMethods)
		// Strictly newer, also in the same millisecond: it is part of the token cache's key.
		next.UpdatedAt = max(now, current.UpdatedAt+1)
	} else {
		next = Integration{ID: id.New().String(), allowedRoles: slices.Clone(integrationRoles), enabledTools: []string{},
			AllowedMethods: []string{"GET"}, createdAt: now, UpdatedAt: now, ConnectMode: "team"}
	}
	if current == nil {
		kind := deref(input.Kind)
		if kind != "mcp" && kind != "http" {
			return nil, invalid("Choose the kind: mcp or http.")
		}
		next.Kind = kind
	} else if input.Kind != nil && *input.Kind != next.Kind {
		return nil, invalid("The kind of an integration cannot change.")
	}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" || utf8.RuneCountInString(name) > 80 {
			return nil, invalid("The name needs 1 to 80 characters.")
		}
		next.Name = name
	}
	if next.Name == "" {
		return nil, invalid("Enter a name.")
	}
	if input.Slug != nil {
		next.Slug = strings.TrimSpace(*input.Slug)
	} else if current == nil {
		next.Slug = SlugFrom(next.Name)
	}
	if !ValidSlug(next.Slug) {
		return nil, invalid("The tool prefix needs 1 to 32 characters: a lowercase letter first, then lowercase " +
			"letters, digits or single underscores.")
	}
	if input.URL != nil {
		checked, err := s.checkedOutboundURL(*input.URL, "The URL is not valid.", "The URL is too long.")
		if err != nil {
			return nil, err
		}
		if current != nil && current.URL != checked && next.Kind == "mcp" {
			// Another server: its tools are unknown until the next test, and the sign-in was for the old one.
			next.tools, next.toolsChecked, next.enabledTools, next.connection = nil, nil, []string{}, nil
			next.dropPersonal = true
		}
		next.URL = checked
	}
	if next.URL == "" {
		return nil, invalid("Enter the URL.")
	}
	headerGiven := input.AuthHeader != nil
	if input.AuthHeader != nil {
		header := strings.TrimSpace(*input.AuthHeader)
		switch {
		case header == "":
			next.authHeader, next.sealedSecret = nil, nil
		case validAuthHeader(header):
			next.authHeader = &header
		default:
			return nil, invalid("The credential header name is not valid.")
		}
	}
	currentUsesOAuth := current != nil && current.usesOAuth()
	oauthGiven := (input.OAuthTokenURL != nil && *input.OAuthTokenURL != "") || input.OAuthClientID != nil ||
		input.OAuthClientSecret != nil
	if input.Secret != nil && *input.Secret != "" && oauthGiven {
		return nil, invalid("Choose a fixed credential or OAuth client credentials, not both.")
	}
	if input.Secret != nil {
		if *input.Secret == "" {
			next.sealedSecret = nil
		} else {
			secret := *input.Secret
			if len(secret) > 8_192 || !validHeaderValue(secret) {
				return nil, invalid("The secret must be one line of at most 8 KiB.")
			}
			if s.appKey == nil {
				return nil, appKeyMissing()
			}
			sealed, err := secretbox.EncryptSecret(s.appKey, secret)
			if err != nil {
				return nil, invalid("The secret cannot be sealed.")
			}
			next.sealedSecret = sealed
			// A fixed credential replaces the sign-in.
			next.connection = nil
			if next.authHeader == nil || (currentUsesOAuth && !headerGiven) {
				header := defaultAuthHeader
				next.authHeader = &header
			}
			next.oauthTokenURL, next.oauthSealedClient = nil, nil
		}
	}
	if err := s.applyOAuth(current, &next, input, headerGiven); err != nil {
		return nil, err
	}
	if next.usesOAuth() {
		if next.authHeader == nil {
			header := defaultAuthHeader
			next.authHeader = &header
		}
	} else if next.sealedSecret == nil {
		next.authHeader = nil
	}
	if input.TestPath != nil {
		if next.Kind != "http" {
			return nil, invalid("Only HTTP APIs have a test path.")
		}
		path := strings.TrimPrefix(strings.TrimSpace(*input.TestPath), "/")
		if strings.TrimSpace(*input.TestPath) == "" {
			next.testPath = nil
		} else {
			next.testPath = &path
		}
	}
	if next.testPath != nil {
		if _, err := testURL(&next); err != nil {
			return nil, invalid("The test path must stay below the base URL.")
		}
	}
	if (input.GraphqlReadPath != nil || input.GraphqlReadsEnabled != nil) && next.Kind != "http" {
		return nil, invalid("Only HTTP APIs have GraphQL reads.")
	}
	if input.GraphqlReadPath != nil {
		path := strings.TrimSpace(*input.GraphqlReadPath)
		if path == "" {
			next.graphqlReadPath = nil
		} else {
			path = "/" + strings.TrimPrefix(path, "/")
			next.graphqlReadPath = &path
		}
	}
	if input.GraphqlReadsEnabled != nil {
		next.graphqlReadsEnabled = *input.GraphqlReadsEnabled
	}
	if next.graphqlReadsEnabled && next.graphqlReadPath == nil {
		return nil, invalid("Enter the GraphQL path before you turn on reads without approval.")
	}
	if next.graphqlReadPath != nil {
		base, err := parseURL(next.URL)
		below := err == nil
		if below {
			_, joinErr := JoinAPIURL(base, *next.graphqlReadPath, nil)
			below = joinErr == nil
		}
		if !below {
			return nil, invalid("The GraphQL path must stay below the base URL.")
		}
	}
	if input.AllowedRoles != nil {
		roles, ok := subset(*input.AllowedRoles, integrationRoles)
		if !ok {
			return nil, invalid("Roles are owner, admin and member.")
		}
		next.allowedRoles = roles
	}
	if input.AllowedMethods != nil {
		if next.Kind != "http" {
			return nil, invalid("Only HTTP APIs have methods.")
		}
		methods, ok := subset(*input.AllowedMethods, integrationMethods)
		if !ok {
			return nil, invalid("Methods are GET, HEAD, POST, PUT, PATCH and DELETE.")
		}
		if len(methods) == 0 {
			return nil, invalid("Allow at least one method.")
		}
		next.AllowedMethods = methods
	}
	if input.EnabledTools != nil {
		if next.Kind != "mcp" {
			return nil, invalid("Only MCP servers have tools.")
		}
		for _, name := range *input.EnabledTools {
			if next.mcpTool(name) == nil {
				return nil, invalid("Turn on only tools the server listed at the last test.")
			}
		}
		// Only consecutive repeats go; the order stays.
		next.enabledTools = slices.Compact(slices.Clone(*input.EnabledTools))
	}
	if input.ConnectMode != nil && *input.ConnectMode != next.ConnectMode {
		mode := *input.ConnectMode
		if !slices.Contains(connectModes, mode) {
			return nil, invalid("The connect mode is team, personal or either.")
		}
		if mode != "team" && next.Kind != "mcp" {
			return nil, invalid("Only MCP servers can have a sign-in per person.")
		}
		switch mode {
		case "team":
			// The people's own sign-ins are no longer used: they go.
			next.dropPersonal = true
		case "personal":
			// The team's sign-in is no longer used: it goes.
			next.connection = nil
		}
		next.ConnectMode = mode
	}
	next.dropConnection = current != nil && current.connection != nil && next.connection == nil
	return &next, nil
}

const dropConnectionSQL = "UPDATE agent_integrations SET oauth_sealed_connection = NULL, oauth_account = NULL, " +
	"oauth_connected_at = NULL, oauth_grant_expires_at = NULL, oauth_invalid_at = NULL, oauth_expiry_notice_at = NULL, " +
	"oauth_invalid_reason = NULL, oauth_refresh_until = NULL " +
	"WHERE id = $1"

func (s *Service) saveIntegration(ctx context.Context, workspaceID, user id.ID, i *Integration, create bool) (bool, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if create {
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_integrations WHERE workspace_id = $1",
			workspaceID).Scan(&count); err != nil {
			return false, err
		}
		if count >= maxIntegrations {
			return false, nil
		}
	}
	var taken string
	err = tx.QueryRowContext(ctx, "SELECT id FROM agent_integrations WHERE workspace_id = $1 AND slug = $2 AND id <> $3",
		workspaceID, i.Slug, i.ID).Scan(&taken)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	list := func(values []string) string {
		data, err := json.Marshal(values)
		if err != nil {
			return "[]"
		}
		return string(data)
	}
	var tools *string
	if i.tools != nil {
		text := Canonical(i.tools)
		tools = &text
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_integrations (id, workspace_id, slug, name, kind, url, auth_header, "+
		"sealed_secret, allowed_roles, enabled_tools, allowed_methods, tools, tools_checked_at, created_by, created_at, "+
		"updated_at, oauth_token_url, oauth_sealed_client, test_path, graphql_read_path, graphql_reads_enabled, connect_mode, "+
		"catalog_id) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, "+
		"$22, $23) "+
		"ON CONFLICT (id) DO UPDATE SET slug = excluded.slug, name = excluded.name, url = excluded.url, "+
		"auth_header = excluded.auth_header, sealed_secret = excluded.sealed_secret, "+
		"allowed_roles = excluded.allowed_roles, enabled_tools = excluded.enabled_tools, "+
		"allowed_methods = excluded.allowed_methods, tools = excluded.tools, tools_checked_at = excluded.tools_checked_at, "+
		"updated_at = excluded.updated_at, oauth_token_url = excluded.oauth_token_url, "+
		"oauth_sealed_client = excluded.oauth_sealed_client, test_path = excluded.test_path, "+
		"graphql_read_path = excluded.graphql_read_path, graphql_reads_enabled = excluded.graphql_reads_enabled, "+
		"connect_mode = excluded.connect_mode",
		i.ID, workspaceID, i.Slug, i.Name, i.Kind, i.URL, i.authHeader, i.sealedSecret, list(i.allowedRoles),
		list(i.enabledTools), list(i.AllowedMethods), tools, i.toolsChecked, user, i.createdAt, i.UpdatedAt,
		i.oauthTokenURL, i.oauthSealedClient, i.testPath, i.graphqlReadPath, boolFlag(i.graphqlReadsEnabled),
		i.ConnectMode, i.CatalogID); err != nil {
		return false, err
	}
	// Only a removal: a new connection is saved by the sign-in, so this save cannot undo it.
	if i.dropConnection {
		if _, err := tx.ExecContext(ctx, dropConnectionSQL, i.ID); err != nil {
			return false, err
		}
	}
	if i.dropPersonal {
		if _, err := tx.ExecContext(ctx, "DELETE FROM agent_integration_user_connections WHERE integration_id = $1",
			i.ID); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

func integrationConflict() error {
	return integrationProblem(http.StatusConflict, "agent_integration_conflict",
		"Another integration uses this tool prefix, or the workspace has 50 integrations.")
}

func (s *Service) listIntegrations(c *httpx.Ctx) error {
	_, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	all, err := loadIntegrations(c.Context(), s.db.Pool(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	items := []integrationView{}
	for _, integration := range all {
		items = append(items, viewOf(integration))
	}
	return c.OK(map[string]any{"items": items, "can_keep_secrets": s.appKey != nil})
}

func (s *Service) createIntegration(c *httpx.Ctx) error {
	var input integrationInput
	if !axumJSON(c, &input) {
		return nil
	}
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	integration, err := s.applyInput(nil, &input)
	if err != nil {
		return err
	}
	ctx := c.Context()
	saved, err := s.saveIntegration(ctx, workspaceID, current.User.ID, integration, true)
	if err != nil {
		return unavailable(err)
	}
	if !saved {
		return integrationConflict()
	}
	s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_integration.create", audit.Success, integration.ID,
		c.RequestID(), map[string]any{"slug": integration.Slug, "kind": integration.Kind})
	return c.Created(viewOf(integration))
}

func (s *Service) updateIntegration(c *httpx.Ctx) error {
	var input integrationInput
	if !axumJSON(c, &input) {
		return nil
	}
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	existing, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", c.Path("integration_id"))
	if err != nil {
		return unavailable(err)
	}
	if existing == nil {
		return notFound()
	}
	secretChanged := input.Secret != nil || input.OAuthClientSecret != nil
	integration, err := s.applyInput(existing, &input)
	if err != nil {
		return err
	}
	saved, err := s.saveIntegration(ctx, workspaceID, current.User.ID, integration, false)
	if err != nil {
		return unavailable(err)
	}
	if !saved {
		return integrationConflict()
	}
	s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_integration.update", audit.Success, integration.ID,
		c.RequestID(), map[string]any{"slug": integration.Slug, "secret_changed": secretChanged})
	return c.OK(viewOf(integration))
}

func (s *Service) removeIntegration(c *httpx.Ctx) error {
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	integrationID := c.Path("integration_id")
	result, err := s.db.Pool().ExecContext(ctx, "DELETE FROM agent_integrations WHERE id = $1 AND workspace_id = $2",
		integrationID, workspaceID)
	if err != nil {
		return unavailable(err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return notFound()
	}
	s.tokens.Forget(integrationID)
	s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_integration.delete", audit.Success, integrationID,
		c.RequestID(), map[string]any{})
	return c.NoContent()
}

func truncateRunes(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max])
}

// keepTool is the parts of an MCP tool Orbit keeps.
func keepTool(tool any) (map[string]any, bool) {
	object, _ := tool.(map[string]any)
	name, ok := object["name"].(string)
	if !ok || name == "" || len(name) > 128 {
		return nil, false
	}
	if !ValidMCPHeaderSchema(object["inputSchema"]) {
		slog.Warn("agent integration: a tool with an invalid x-mcp-header is left out", "tool", truncateRunes(name, 128))
		return nil, false
	}
	description, _ := object["description"].(string)
	kept := map[string]any{"name": name, "description": truncateRunes(description, 2_000),
		"inputSchema": keptSchema(object["inputSchema"])}
	if title, ok := object["title"].(string); ok {
		kept["title"] = truncateRunes(title, 200)
	}
	if annotations, ok := object["annotations"]; ok && len(Canonical(annotations)) <= 1_024 {
		kept["annotations"] = annotations
	}
	if ui := keptUI(object); ui != nil {
		kept["ui"] = ui
	}
	return kept, true
}

// keptSchema is a tool's arguments schema, made smaller when it is too long: its top-level arguments with their
// type, values and a short description, else any object.
func keptSchema(schema any) any {
	object, ok := schema.(map[string]any)
	if !ok {
		return map[string]any{"type": "object"}
	}
	if len(Canonical(object)) <= maxSchemaBytes {
		return object
	}
	properties := map[string]any{}
	if list, ok := object["properties"].(map[string]any); ok {
		for name, property := range list {
			short := map[string]any{}
			propertyObject, _ := property.(map[string]any)
			for _, key := range []string{"type", "enum", "format", "x-mcp-header"} {
				if value, ok := propertyObject[key]; ok {
					short[key] = value
				}
			}
			if description, ok := propertyObject["description"].(string); ok {
				short["description"] = truncateRunes(description, 200)
			}
			properties[name] = short
		}
	}
	short := map[string]any{"type": "object", "properties": properties}
	if required, ok := object["required"].([]any); ok {
		short["required"] = required
	}
	if len(Canonical(short)) <= maxSchemaBytes {
		return short
	}
	return map[string]any{"type": "object"}
}

// Capitalized is text with an upper-case first letter and one final period.
func Capitalized(text string) string {
	if text == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(text)
	return strings.ToUpper(string(first)) + strings.TrimRight(text[size:], ".") + "."
}

// testIntegration: MCP reads the tools and keeps them (the first time, read-only tools are turned on); HTTP a GET
// of the test path, or else of the base URL; OAuth always a new token, and a GET only of a test path.
func (s *Service) testIntegration(c *httpx.Ctx) error {
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	user := current.User.ID
	integration, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", c.Path("integration_id"))
	if err != nil {
		return unavailable(err)
	}
	if integration == nil {
		return notFound()
	}
	credential, err := integration.credential(s.appKey)
	var oauth *oauthTarget
	if err == nil {
		oauth, err = integration.oauth(s.appKey)
	}
	if err != nil {
		return c.OK(map[string]any{"ok": false, "detail": err.Error(), "integration": viewOf(integration)})
	}
	base, err := parseURL(integration.URL)
	if err != nil {
		return invalid("The URL is not valid.")
	}
	var detail string
	var outcome error
	ref, err := s.connectionFor(ctx, integration, &user)
	if err != nil {
		return unavailable(err)
	}
	switch {
	case integration.Kind == "mcp" && needsOwnSignIn(integration, ref):
		outcome = refusedOut("Each person signs in to this server: connect your own account first")
	case integration.Kind == "mcp":
		detail, outcome = s.readTools(ctx, workspaceID, user, integration, ref, base, credential)
	case oauth != nil:
		detail, outcome = s.testOAuth(ctx, integration, oauth)
	default:
		target := "the base URL"
		if integration.testPath != nil {
			target = *integration.testPath
		}
		var test *url.URL
		if test, outcome = testURL(integration); outcome == nil {
			var answer *APIAnswer
			if answer, outcome = s.outbound.APIRequest(ctx, test, http.MethodGet, nil, credential); outcome == nil {
				if answer.Status < 400 {
					detail = "Connected. GET of " + target + " answered HTTP " + itoa(answer.Status) + "."
				} else {
					outcome = statusOut(answer.Status)
				}
			}
		}
	}
	ok := outcome == nil
	result := audit.Success
	if !ok {
		result = audit.Failure
	}
	s.recordIntegration(ctx, workspaceID, user, "agent_integration.test", result, integration.ID, c.RequestID(),
		map[string]any{"slug": integration.Slug})
	if outcome != nil {
		if isStatus(outcome, 401) && integration.Kind == "mcp" && ref == nil {
			detail = "The server needs a sign-in: click Connect."
		} else {
			detail = Capitalized(outcome.Error())
		}
	}
	return c.OK(map[string]any{"ok": ok, "detail": detail, "integration": viewOf(integration)})
}

// testOAuth: a new token (not from the cache, which it does not change), then the test path if there is one.
func (s *Service) testOAuth(ctx context.Context, i *Integration, oauth *oauthTarget) (string, error) {
	token, _, err := s.outbound.ClientCredentials(ctx, oauth.tokenURL, oauth.client)
	if err != nil {
		return "", err
	}
	if i.testPath == nil {
		return "The token request worked. The API was not called: set a test path to check it.", nil
	}
	test, err := testURL(i)
	if err != nil {
		return "", err
	}
	answer, err := s.outbound.APIRequest(ctx, test, http.MethodGet, nil, i.tokenCredential(token))
	if err != nil {
		return "", err
	}
	if answer.Status < 400 {
		return "The token request worked. GET of " + *i.testPath + " answered HTTP " + itoa(answer.Status) + ".", nil
	}
	return "", &OutboundError{kind: outTokenWorkedAPIRefused, status: answer.Status}
}

// readTools reads an MCP server's tools and keeps them (the first time, read-only tools are turned on). With a
// sign-in, it uses the connection's token.
func (s *Service) readTools(ctx context.Context, workspaceID, user id.ID, i *Integration, ref *connRef, target *url.URL,
	credential *Credential) (string, error) {
	tools := []any{}
	if !nativeOnly(i) {
		listed, err := s.mcp(ctx, ref, target, credential, func(credential *Credential) (any, error) {
			return s.outbound.MCPTools(ctx, target, credential)
		})
		if err != nil {
			return "", err
		}
		all, _ := listed.([]any)
		for _, tool := range all {
			if kept, ok := keepTool(tool); ok {
				tools = append(tools, kept)
			}
		}
	}
	tools = withNativeTools(i, tools)
	// A read-only Google tool that is new since the last read is turned on too (a tool set grew after a deploy);
	// one with an extra scope stays off (it widens the sign-in).
	for _, tool := range nativeToolsOf(i) {
		if i.tools != nil && tool.readOnly && tool.scope == "" && i.mcpTool(tool.name) == nil {
			i.enabledTools = append(i.enabledTools, tool.name)
		}
	}
	if i.tools == nil {
		i.enabledTools = []string{}
		for _, tool := range tools {
			name, _ := toolName(tool)
			if native := nativeToolOf(i, name); readOnlyTool(tool.(map[string]any)) && (native == nil || native.scope == "") {
				i.enabledTools = append(i.enabledTools, name)
			}
		}
	} else {
		i.enabledTools = slices.DeleteFunc(i.enabledTools, func(name string) bool {
			return !slices.ContainsFunc(tools, func(tool any) bool { found, _ := toolName(tool); return found == name })
		})
	}
	i.tools = tools
	checked := int64(timestamp.Now())
	i.toolsChecked = &checked
	if _, err := s.saveIntegration(ctx, workspaceID, user, i, false); err != nil {
		slog.Warn("agent integrations", "error", err.Error())
		return "", refusedOut("Try again in a moment.")
	}
	return "Connected. The server has " + itoa(len(tools)) + " tools.", nil
}

// mcp is an MCP operation with the integration's credential. With a sign-in (ref: the team's or the caller's own,
// connectionFor), its token: renewed when it is due, and once more after a 401.
func (s *Service) mcp(ctx context.Context, ref *connRef, target *url.URL, credential *Credential,
	run func(*Credential) (any, error)) (any, error) {
	if ref == nil {
		return run(credential)
	}
	token, err := s.connectionAccess(ctx, *ref, nil)
	if err != nil {
		return nil, err
	}
	answer, err := run(TokenCredential(token, defaultAuthHeader))
	if !isStatus(err, 401) {
		return answer, err
	}
	token, err = s.connectionAccess(ctx, *ref, &token)
	if err != nil {
		return nil, err
	}
	return run(TokenCredential(token, defaultAuthHeader))
}

// connectStart starts the sign-in of an MCP server: the browser opens authorize_url and comes back to
// connectCallback. A failure is ok: false with a detail for the admin. Fork: with a JSON body {"message_id"}, it
// starts from the agent's sign-in card in a thread (signin.go): the card must ask the caller to sign in to this
// integration, and the driver's run there goes on after it.
func (s *Service) connectStart(c *httpx.Ctx) error {
	var body struct {
		MessageID *string `json:"message_id"`
	}
	// Settings sends no body (the generated client may still name a JSON type).
	if c.R.ContentLength > 0 && !axumJSON(c, &body) {
		return nil
	}
	// From the agent's card (also the iPhone builds before Connectors): the card's driver, for their own sign-in when
	// the connector has one per person, else the team's (owners and admins).
	if body.MessageID != nil {
		current, workspaceID, actor, err := s.connectorMember(c)
		if err != nil {
			return err
		}
		integration, err := LoadIntegration(c.Context(), s.db.Pool(), workspaceID, "id", c.Path("integration_id"))
		if err != nil {
			return unavailable(err)
		}
		if integration == nil || (!integration.Allows(string(actor.Role)) && !actor.Can(policy.AgentsManage)) {
			return notFound()
		}
		return s.beginConnect(c, workspaceID, current, actor, integration, integration.ConnectMode != "team",
			body.MessageID, "")
	}
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	integration, err := LoadIntegration(c.Context(), s.db.Pool(), workspaceID, "id", c.Path("integration_id"))
	if err != nil {
		return unavailable(err)
	}
	if integration == nil {
		return notFound()
	}
	actor, err := access.Actor(c.Context(), s.db.Pool(), workspaceID, current.User.ID)
	if err != nil || actor == nil {
		return unavailable(errors.New("no actor"))
	}
	// Settings' Connect of a server with a sign-in per person is the admin's own.
	return s.beginConnect(c, workspaceID, current, actor, integration, integration.ConnectMode == "personal", nil, "")
}

// connectCallback is where the authorization server sends the admin's browser back. The state is used up first,
// whatever happens next; it must belong to this browser's session, whose user must still manage the workspace.
// The browser goes back to the admin page with one fixed outcome word, never a detail.
func (s *Service) connectCallback(c *httpx.Ctx) error {
	page := "/settings/connectors?agent_tool_connect="
	back := func(outcome string) error {
		// A 303 without a body (http.Redirect would add an HTML link).
		c.W.Header().Set("Location", page+outcome)
		return c.Status(http.StatusSeeOther)
	}
	query := c.R.URL.Query()
	stateValue := query.Get("state")
	if s.appKey == nil || !query.Has("state") {
		return back("invalid")
	}
	ctx := c.Context()
	started, err := s.takeConnect(ctx, stateValue)
	if err != nil {
		slog.Warn("agent integration connect", "error", err.Error())
		return back("failed")
	}
	if started == nil {
		return back("expired")
	}
	// Fork: a sign-in from the agent's card ends on a page that closes itself (signin.go).
	thread := started.pending.Thread
	personal := started.pending.Personal
	switch {
	case thread != nil:
		page = signInPage + "?outcome="
	case started.pending.From == "connectors":
		page = "/settings/connectors?integration=" + url.QueryEscape(started.integrationID) + "&connect="
	}
	current, err := s.auth.Require(c)
	if err != nil || current.ID.String() != started.sessionID || current.User.ID.String() != started.userID {
		return back("session")
	}
	var workspaceText string
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT workspace_id FROM agent_integrations WHERE id = $1",
		started.integrationID).Scan(&workspaceText); err != nil {
		return back("changed")
	}
	workspaceID, err := id.Parse(workspaceText)
	if err != nil {
		return back("changed")
	}
	if agentSession, err := isAgentSession(ctx, s.db.Pool(), current.ID, nil); err != nil || agentSession {
		return back("session")
	}
	actor, err := access.Actor(ctx, s.db.Pool(), workspaceID, current.User.ID)
	if err != nil || actor == nil || (!personal && !actor.Can(policy.AgentsManage)) {
		return back("session")
	}
	user := current.User.ID
	integration, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", started.integrationID)
	if err != nil || integration == nil {
		return back("changed")
	}
	// A person's own sign-in: their role must still use it, and it must still have one per person.
	if personal && (!integration.Allows(string(actor.Role)) || integration.ConnectMode == "team") {
		return back("changed")
	}
	failure := func(step string) {
		s.recordIntegration(ctx, workspaceID, user, "agent_integration.connect", audit.Failure, started.integrationID,
			c.RequestID(), map[string]any{"step": step})
	}
	if query.Has("error") {
		failure("denied")
		return back("denied")
	}
	code := query.Get("code")
	if code == "" {
		failure("no_code")
		return back("invalid")
	}
	if integration.URL != started.pending.MCPURL {
		failure("url_changed")
		return back("changed")
	}
	var iss *string
	if query.Has("iss") {
		value := query.Get("iss")
		iss = &value
	}
	conn, tokens, err := s.finishConnect(ctx, started, code, iss)
	if err != nil {
		slog.Info("agent integration connect: the code exchange failed", "detail", err.Error())
		if errors.Is(err, errScopeNotGranted) {
			failure("scope")
			return back("scope")
		}
		failure("token")
		return back("failed")
	}
	saved, err := s.saveConnection(ctx, started, conn, tokens)
	if err != nil {
		slog.Warn("agent integration connect", "error", err.Error())
		return back("failed")
	}
	if !saved {
		failure("url_changed")
		return back("changed")
	}
	connected := map[string]any{"slug": integration.Slug, "issuer": conn.Issuer, "personal": personal}
	if thread != nil {
		connected["from"] = "chat"
		connected["message_id"] = thread.MessageID
	}
	s.recordIntegration(ctx, workspaceID, user, "agent_integration.connect", audit.Success, integration.ID,
		c.RequestID(), connected)
	// The tools, with the new token. A failure here leaves the connection; Test tries again. A person's own sign-in
	// reads them only when nobody did yet: the tool list is the admins' (their Test).
	if reloaded, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", integration.ID); err == nil && reloaded != nil &&
		(!personal || reloaded.tools == nil) {
		ref := &connRef{integrationID: reloaded.ID}
		if personal {
			ref.user = &user
		}
		if target, err := parseURL(reloaded.URL); err == nil {
			if _, err := s.readTools(ctx, workspaceID, user, reloaded, ref, target, nil); err != nil {
				slog.Info("agent integration connect: the tools could not be read", "error", err.Error())
			}
		}
	}
	// Fork: the driver's run in the card's thread goes on, with the tools just read. A failure costs only that: the
	// sign-in is saved.
	if thread != nil {
		if err := s.queueSignedIn(ctx, workspaceID, user, integration, thread); err != nil {
			slog.Warn("agent integration connect: the run could not go on", "error", err.Error())
		}
	}
	return back("connected")
}

// disconnectIntegration removes an MCP server's sign-in. The server keeps its grant until it expires or the admin
// revokes it there.
func (s *Service) disconnectIntegration(c *httpx.Ctx) error {
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	integrationID := c.Path("integration_id")
	integration, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", integrationID)
	if err != nil {
		return unavailable(err)
	}
	if integration == nil {
		return notFound()
	}
	if _, err := s.db.Pool().ExecContext(ctx, dropConnectionSQL, integration.ID); err != nil {
		return unavailable(err)
	}
	s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_integration.disconnect", audit.Success, integration.ID,
		c.RequestID(), map[string]any{"slug": integration.Slug})
	integration, err = LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", integrationID)
	if err != nil {
		return unavailable(err)
	}
	if integration == nil {
		return notFound()
	}
	return c.OK(viewOf(integration))
}

// ---------------------------------------------------------------------------------------------
// The agent's routes.

// Driver is the caller of an agent tool route: the driver of a run, with an agent session of this workspace.
type Driver struct {
	UserID      id.ID
	WorkspaceID id.ID
	Role        string
	// Access is the integrations the session's agent may use (its card's ticks).
	Access IntegrationAccess
	// Agent is the session's custom agent; nil for the default agent.
	Agent *id.ID
}

// DriverOf is the caller as the driver of a run, with an agent session of this workspace.
func (s *Service) DriverOf(c *httpx.Ctx) (*Driver, error) {
	current, err := s.auth.Require(c)
	if err != nil {
		return nil, err
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return nil, err
	}
	ctx := c.Context()
	agentSession, err := isAgentSession(ctx, s.db.Pool(), current.ID, &workspaceID)
	if err != nil {
		return nil, unavailable(err)
	}
	if !agentSession {
		return nil, integrationProblem(http.StatusForbidden, "agent_session_required",
			"Only the team agent uses these tools, in a run of its driver.")
	}
	actor, err := access.Actor(ctx, s.db.Pool(), workspaceID, current.User.ID)
	if err != nil {
		return nil, unavailable(err)
	}
	if actor == nil {
		return nil, notFound()
	}
	driver := &Driver{UserID: current.User.ID, WorkspaceID: workspaceID, Role: string(actor.Role)}
	if scope := agentctx.Of(ctx); scope != nil && scope.AgentUserID != "" {
		if agent, err := id.Parse(scope.AgentUserID); err == nil {
			driver.Agent = &agent
		}
	}
	if driver.Access, err = IntegrationAccessOf(ctx, s.db.Pool(), workspaceID, driver.Agent); err != nil {
		return nil, unavailable(err)
	}
	return driver, nil
}

// RequireRunning refuses unless user drives the current run of this thread: tools act only there.
func RequireRunning(ctx context.Context, q db.Querier, workspaceID, user id.ID, conversationID string, root *string) error {
	var key string
	err := q.QueryRowContext(ctx, "SELECT thread_key FROM agent_threads WHERE workspace_id = $1 AND conversation_id = $2 "+
		"AND root_message_id IS NOT DISTINCT FROM $3 AND driver_user_id = $4 AND status = 'running'", workspaceID,
		conversationID, root, user).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return integrationProblem(http.StatusForbidden, "agent_run_required",
			"Tools run only in a thread whose current run the caller drives.")
	}
	if err != nil {
		return unavailable(err)
	}
	return nil
}

type agentTool struct {
	Name        string `json:"name"`
	Integration string `json:"integration"`
	Description string `json:"description"`
	InputSchema any    `json:"input_schema"`
	Approval    string `json:"approval"`
}

func agentToolsOf(i *Integration) []agentTool {
	if i.Kind == "http" {
		writes := slices.ContainsFunc(i.AllowedMethods, func(method string) bool { return method != "GET" && method != "HEAD" })
		description := "Send one request to the " + i.Name + " HTTP API. The path is below its base URL " + i.URL + "."
		if i.graphqlReadPath != nil && i.graphqlReadsEnabled {
			description += " A POST to " + *i.graphqlReadPath + " with one GraphQL query (no mutation) needs no approval."
		}
		approval := "never"
		if writes {
			approval = "writes"
		}
		return []agentTool{{Name: i.Slug + ToolSeparator + apiTool, Integration: i.Name, Description: description,
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{
				"method": map[string]any{"type": "string", "enum": i.AllowedMethods},
				"path":   map[string]any{"type": "string", "description": "Starts with /, below the base URL"},
				"query": map[string]any{"type": "object", "additionalProperties": map[string]any{
					"type": []string{"string", "number", "boolean"}}},
				"body": map[string]any{"description": "JSON body"}},
				"required": []string{"method", "path"}},
			Approval: approval}}
	}
	tools := []agentTool{}
	for _, tool := range i.tools {
		name, ok := toolName(tool)
		if !ok || !slices.Contains(i.enabledTools, name) || !visibleTo(tool.(map[string]any), "model") {
			continue
		}
		object := tool.(map[string]any)
		description, _ := object["description"].(string)
		approval := "always"
		if readOnlyTool(object) {
			approval = "never"
		}
		tools = append(tools, agentTool{Name: i.Slug + ToolSeparator + name, Integration: i.Name,
			Description: description, InputSchema: object["inputSchema"], Approval: approval})
	}
	return tools
}

func (s *Service) agentTools(c *httpx.Ctx) error {
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	all, err := loadIntegrations(c.Context(), s.db.Pool(), driver.WorkspaceID)
	if err != nil {
		return unavailable(err)
	}
	// The role rule of each integration and the agent's ticks, both.
	tools := []agentTool{}
	for _, integration := range all {
		if integration.Allows(driver.Role) && driver.Access.Allows(integration.ID) {
			tools = append(tools, agentToolsOf(integration)...)
		}
	}
	return c.OK(map[string]any{"tools": tools})
}

// JobRef is what a write of a job's script sends with its call: the job, and the hash of the code that runs.
type JobRef struct {
	ID         string `json:"id"`
	ScriptHash string `json:"script_hash"`
}

type callBody struct {
	Tool           string          `json:"tool"`
	Arguments      json.RawMessage `json:"arguments" default:""`
	ConversationID string          `json:"conversation_id"`
	RootMessageID  *string         `json:"root_message_id"`
	Job            *JobRef         `json:"job"`
}

// toolAction is what one call will do, checked against the integration's settings.
type toolAction struct {
	mcp       bool
	tool      string
	arguments any
	write     bool
	method    string
	url       *url.URL
	path      string
	body      any
}

// policy is the approval policy of this write: its rule is the MCP tool, or the method and the path without ids
// and, for one GraphQL mutation, its root fields (one endpoint serves every mutation, so each set of mutations is
// its own rule). It is risky by IntegrationRisk, on the path and the mutation names.
func (a *toolAction) policy(workspaceID id.ID, integration *Integration) *Policy {
	if a.mcp {
		return IntegrationPolicy(workspaceID, integration, a.tool, IntegrationRisk("", a.tool, false, nil))
	}
	path := OperationPath(a.path)
	operation := a.method + " " + path
	// Fail closed: a GraphQL body that names a mutation anywhere and is not exactly one mutation is risky.
	var fields []string
	unread := false
	if a.body != nil {
		fields = MutationFields(a.body)
		if object, ok := a.body.(map[string]any); ok && fields == nil {
			if query, ok := object["query"].(string); ok && strings.Contains(strings.ToLower(query), "mutation") {
				unread = true
			}
		}
	}
	risky := IntegrationRisk(a.method, path, unread, a.body)
	if fields != nil {
		names := slices.Clone(fields)
		slices.Sort(names)
		names = slices.Compact(names)
		operation += " mutation " + strings.Join(names, ", ")
		if risky == "" {
			risky = IntegrationRisk("", strings.Join(names, " "), false, nil)
		}
		if risky == "" && len(fields) > BulkItems {
			risky = RiskBulk
		}
	}
	return IntegrationPolicy(workspaceID, integration, operation, risky)
}

// actionOf is what one call does. by is who calls: "model" (the agent) or "app" (an MCP App in chat, mcp_apps.go);
// a tool whose _meta.ui.visibility leaves the caller out is not there for it.
func actionOf(i *Integration, tool string, arguments any, by string) (*toolAction, error) {
	if i.Kind == "mcp" {
		found := i.mcpTool(tool)
		if found == nil || !slices.Contains(i.enabledTools, tool) {
			return nil, errors.New("This tool is not turned on for the agent.")
		}
		if !visibleTo(found, by) {
			if by == "app" {
				return nil, errors.New("This tool is not for apps.")
			}
			return nil, errors.New("This tool is only for its app.")
		}
		if arguments == nil {
			arguments = map[string]any{}
		}
		if _, ok := arguments.(map[string]any); !ok {
			return nil, errors.New("The arguments must be a JSON object.")
		}
		return &toolAction{mcp: true, tool: tool, arguments: arguments, write: !readOnlyTool(found)}, nil
	}
	if tool != apiTool {
		return nil, errors.New("This API has one tool: api_request.")
	}
	object, _ := arguments.(map[string]any)
	method, ok := object["method"].(string)
	if !ok {
		return nil, errors.New("Give the method.")
	}
	method = strings.ToUpper(method)
	if !slices.Contains(i.AllowedMethods, method) {
		return nil, errors.New("This method is not allowed for this API.")
	}
	path, ok := object["path"].(string)
	if !ok {
		return nil, errors.New("Give the path, starting with /.")
	}
	var query [][2]string
	switch pairs := object["query"].(type) {
	case nil:
	case map[string]any:
		keys := make([]string, 0, len(pairs))
		for key := range pairs {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			switch value := pairs[key].(type) {
			case string:
				query = append(query, [2]string{key, value})
			case json.Number, bool:
				query = append(query, [2]string{key, Canonical(value)})
			default:
				return nil, errors.New("Query values must be strings, numbers or booleans.")
			}
		}
	default:
		return nil, errors.New("The query must be an object.")
	}
	base, err := parseURL(i.URL)
	if err != nil {
		return nil, errors.New("The API's base URL is not valid.")
	}
	target, err := JoinAPIURL(base, path, query)
	if err != nil {
		return nil, errors.New("The path must stay below the API's base URL.")
	}
	body := object["body"]
	if body != nil && (method == "GET" || method == "HEAD") {
		return nil, errors.New("GET and HEAD requests have no body.")
	}
	return &toolAction{method: method, url: target, path: path, body: body,
		write: method != "GET" && method != "HEAD"}, nil
}

// graphqlRead is a POST to the integration's exact GraphQL path, with the setting on, whose body is one query.
func (a *toolAction) graphqlRead(i *Integration) bool {
	return !a.mcp && i.graphqlReadsEnabled && i.graphqlReadPath != nil && *i.graphqlReadPath == a.path &&
		a.method == "POST" && a.url.RawQuery == "" && a.body != nil && IsReadOnlyGraphQL(a.body)
}

// describe is the exact action, as the driver approves it.
func (a *toolAction) describe(i *Integration) string {
	var text string
	if a.mcp {
		text = i.Name + " → " + a.tool + " with arguments\n" + Readable(a.arguments)
	} else {
		mutations := ""
		if fields := MutationFields(a.body); a.body != nil && fields != nil {
			type counted struct {
				name  string
				count int
			}
			var list []counted
			for _, field := range fields {
				index := slices.IndexFunc(list, func(entry counted) bool { return entry.name == field })
				if index >= 0 {
					list[index].count++
				} else {
					list = append(list, counted{field, 1})
				}
			}
			names := make([]string, 0, len(list))
			for _, entry := range list {
				if entry.count > 1 {
					names = append(names, entry.name+" ×"+itoa(entry.count))
				} else {
					names = append(names, entry.name)
				}
			}
			mutations = " (GraphQL mutation: " + strings.Join(names, ", ") + ")"
		}
		body := ""
		if a.body != nil {
			body = " with body\n" + Readable(a.body)
		}
		text = i.Name + ": " + a.method + " " + urlString(a.url) + mutations + body
	}
	if utf8.RuneCountInString(text) > 3_000 {
		return string([]rune(text)[:3_000]) + "…"
	}
	return text
}

// apiWithToken is one API call with the OAuth token. On a 401: one new token and one retry, within the same
// approval. A 403 or a failed token request is not retried.
func (s *Service) apiWithToken(ctx context.Context, i *Integration, oauth *oauthTarget, target *url.URL, method string,
	body any) (*APIAnswer, error) {
	token, err := s.tokens.Get(ctx, s.outbound, i.ID, i.UpdatedAt, oauth.tokenURL, oauth.client, nil)
	if err != nil {
		return nil, err
	}
	answer, err := s.outbound.APIRequest(ctx, target, method, body, i.tokenCredential(token))
	if err != nil || answer.Status != 401 {
		return answer, err
	}
	if token, err = s.tokens.Get(ctx, s.outbound, i.ID, i.UpdatedAt, oauth.tokenURL, oauth.client, &token); err != nil {
		return nil, err
	}
	return s.outbound.APIRequest(ctx, target, method, body, i.tokenCredential(token))
}

// APISend is one API call with the integration's credential (fixed, or an OAuth token).
func (s *Service) APISend(ctx context.Context, i *Integration, target *url.URL, method string, body any) (*APIAnswer, error) {
	oauth, err := i.oauth(s.appKey)
	if err != nil {
		return nil, refusedOut(err.Error())
	}
	if oauth != nil {
		return s.apiWithToken(ctx, i, oauth, target, method, body)
	}
	credential, err := i.credential(s.appKey)
	if err != nil {
		return nil, refusedOut(err.Error())
	}
	return s.outbound.APIRequest(ctx, target, method, body, credential)
}

func (s *Service) callTool(c *httpx.Ctx) error {
	var body callBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	if err := RequireRunning(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID, body.ConversationID,
		body.RootMessageID); err != nil {
		return err
	}
	slug, tool, found := strings.Cut(body.Tool, ToolSeparator)
	if !found {
		return notFound()
	}
	integration, err := LoadIntegration(ctx, s.db.Pool(), driver.WorkspaceID, "slug", slug)
	if err != nil {
		return unavailable(err)
	}
	if integration == nil {
		return notFound()
	}
	if !integration.Allows(driver.Role) {
		return integrationProblem(http.StatusForbidden, "agent_integration_role",
			"The driver's role may not use this integration.")
	}
	if !driver.Access.Allows(integration.ID) {
		return integrationProblem(http.StatusForbidden, "agent_integration_agent",
			"This agent may not use this integration: it is not ticked on the agent's card.")
	}
	var arguments any
	if len(body.Arguments) > 0 {
		if err := jsonx.Decode(body.Arguments, &arguments); err != nil {
			return invalidBodyErr()
		}
	}
	if len(Canonical(arguments)) > maxArgumentBytes {
		return invalid("The arguments are larger than 64 KiB.")
	}
	action, err := actionOf(integration, tool, arguments, "model")
	if err != nil {
		return c.OK(map[string]any{"status": "refused", "detail": err.Error()})
	}
	describe := action.describe(integration)
	graphqlRead := action.graphqlRead(integration)
	needsApproval := action.write && !graphqlRead
	// A test run reads, and only says which writes it would make.
	if scope := agentctx.Of(ctx); needsApproval && scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": describe})
	}
	// The sign-in of this call: the driver's own or the team's, by the connect mode. One that is missing (a sign-in per
	// person) or ended asks the driver to sign in (a refresh is tried first), before any approval.
	ref, err := s.connectionFor(ctx, integration, &driver.UserID)
	if err != nil {
		return unavailable(err)
	}
	if action.mcp && needsOwnSignIn(integration, ref) {
		return s.signInRequired(c, driver, integration, nil)
	}
	if action.mcp && ref != nil {
		if _, err := s.connectionAccess(ctx, *ref, nil); needsSignIn(integration, ref, err) {
			return s.signInRequired(c, driver, integration, ref)
		}
	}
	var jobID *string
	if needsApproval {
		call := JobCall{Tool: tool}
		if action.mcp {
			call.Tool = action.tool
		} else {
			call.Method, call.Path, call.Query, call.Body = &action.method, &action.path, action.url.RawQuery != "", action.body
		}
		policy := action.policy(driver.WorkspaceID, integration)
		approval, refused, err := s.ApproveInJob(ctx, body.Job, approvesIntegration(integration.ID), driver.UserID,
			body.ConversationID, body.RootMessageID, call, Hash(Canonical(arguments)), policy)
		if err != nil {
			return unavailable(err)
		}
		if refused != "" {
			return c.OK(map[string]any{"status": "refused", "detail": refused})
		}
		if !approval.Granted {
			return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
				"action": describe, "expires_at": approval.ExpiresAt}))
		}
		if job, ok := strings.CutPrefix(approval.ID, "job:"); ok {
			jobID = &job
		}
	}
	credential, err := integration.credential(s.appKey)
	var oauth *oauthTarget
	if err == nil {
		oauth, err = integration.oauth(s.appKey)
	}
	if err != nil {
		return integrationProblem(http.StatusConflict, "agent_integration_credential", err.Error())
	}
	var (
		outcome  map[string]any
		failure  error
		metadata map[string]any
	)
	native := nativeToolOf(integration, action.tool)
	if action.mcp {
		target, err := parseURL(integration.URL)
		if err != nil {
			return notFound()
		}
		result, err := s.mcp(ctx, ref, target, credential, func(credential *Credential) (any, error) {
			if native != nil {
				return s.runNative(ctx, native, credential, action.arguments)
			}
			return s.outbound.MCPCall(ctx, target, credential, action.tool, action.arguments,
				integration.mcpTool(action.tool)["inputSchema"])
		})
		failure = err
		outcome = map[string]any{"status": "ok", "result": result}
		metadata = map[string]any{"tool": action.tool}
	} else {
		var answer *APIAnswer
		if oauth != nil {
			answer, failure = s.apiWithToken(ctx, integration, oauth, action.url, action.method, action.body)
		} else {
			answer, failure = s.outbound.APIRequest(ctx, action.url, action.method, action.body, credential)
		}
		var status any
		if failure == nil {
			status = answer.Status
		}
		outcome = map[string]any{"status": "ok", "response": answer}
		metadata = map[string]any{"method": action.method, "path": action.path, "status": status}
	}
	metadata["integration"] = integration.Slug
	metadata["approved"] = needsApproval
	if jobID != nil {
		metadata["job_id"] = *jobID
	}
	if graphqlRead {
		metadata["graphql_read_without_approval"] = true
	}
	result := audit.Success
	if failure != nil {
		metadata["error"] = truncateRunes(failure.Error(), 200)
		result = audit.Failure
	}
	s.recordIntegration(ctx, driver.WorkspaceID, driver.UserID, "agent_integration.call", result, integration.ID,
		c.RequestID(), metadata)
	if failure != nil {
		if action.mcp && needsSignIn(integration, ref, failure) {
			return s.signInRequired(c, driver, integration, ref)
		}
		return c.OK(map[string]any{"status": "failed", "detail": Capitalized(failure.Error())})
	}
	// A tool with an MCP App: the app shows in the thread, under the run. Not for each call of a job's script; a
	// failure only costs the app, never the result.
	if action.mcp && native == nil && body.Job == nil {
		s.showApp(context.WithoutCancel(ctx), integration, shownCall{workspaceID: driver.WorkspaceID,
			driver: driver.UserID, agent: driver.Agent, conversationID: body.ConversationID, root: body.RootMessageID,
			tool: action.tool, arguments: action.arguments, result: outcome["result"]})
	}
	return c.OK(outcome)
}

// ErrNoClientSecret: the integration is not an HTTP integration with an OAuth client, or its client cannot be opened.
var ErrNoClientSecret = errors.New("this integration has no OAuth client secret")

// IntegrationClientSecret is the OAuth client secret of a workspace's HTTP integration (client credentials): the key
// Shopify signs an app's webhooks with. Only for checking signatures inside Orbit; it never leaves the server.
func IntegrationClientSecret(ctx context.Context, q db.Querier, key *[32]byte, workspaceID, integrationID id.ID) (string, error) {
	integration, err := LoadIntegration(ctx, q, workspaceID, "id", integrationID.String())
	if err != nil {
		return "", err
	}
	if integration == nil || integration.Kind != "http" || !integration.usesOAuth() || key == nil {
		return "", ErrNoClientSecret
	}
	target, err := integration.oauth(key)
	if err != nil || target == nil || target.client.ClientSecret == "" {
		return "", ErrNoClientSecret
	}
	return target.client.ClientSecret, nil
}
