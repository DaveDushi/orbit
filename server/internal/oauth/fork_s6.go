package oauth

// Fork (S6): the second face of the OAuth server on the MCP public origin (ORBIT_PUBLIC_MCP_URL), the hand-over
// of workspace app clients ("Sign in with Orbit", package apps) and the hooks of connections "as agent" (S8).

import (
	"context"
	"database/sql"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// appClientPrefix starts the client id of every workspace app; /oauth/register only makes orbit-client-….
const appClientPrefix = "orbit-app-"

type mcpFace struct {
	origin string
	// authority is host[:port] in lower case, as the gateway sends it in Host.
	authority string
	resource  string
}

// AppClients serves /oauth/authorize and /oauth/token for the clients of workspace apps.
type AppClients interface {
	Authorize(c *httpx.Ctx, rawQuery string) error
	Token(c *httpx.Ctx, body []byte) error
}

// WithMCPOrigin serves the OAuth endpoints also as their own issuer and resource on origin, for requests whose
// Host is that origin's authority. "" changes nothing.
func (s *State) WithMCPOrigin(origin string) *State {
	origin = strings.TrimRight(origin, "/")
	if origin == "" {
		s.mcp = nil
		return s
	}
	authority := origin
	if _, rest, ok := strings.Cut(origin, "://"); ok {
		authority = rest
	}
	s.mcp = &mcpFace{origin: origin, authority: strings.ToLower(authority), resource: origin + "/mcp"}
	return s
}

// WithApps hands the workspace app clients to apps.
func (s *State) WithApps(apps AppClients) *State {
	s.apps = apps
	return s
}

// MCPOrigins are the origins /mcp answers on: the public origin, then the MCP public origin.
func (s *State) MCPOrigins() []string {
	origins := []string{s.origin}
	if s.mcp != nil {
		origins = append(origins, s.mcp.origin)
	}
	return origins
}

// OnMCPOrigin reports whether r came in on the MCP public origin.
func (s *State) OnMCPOrigin(r *http.Request) bool {
	return s.mcp != nil && strings.EqualFold(r.Host, s.mcp.authority)
}

// face is the issuer and resource of the origin r came in on.
func (s *State) face(r *http.Request) (string, string) {
	if s.OnMCPOrigin(r) {
		return s.mcp.origin, s.mcp.resource
	}
	return s.origin, s.resource
}

// issuerOf is the issuer of a resource this server serves.
func (s *State) issuerOf(resource string) (string, bool) {
	if resource == s.resource {
		return s.origin, true
	}
	if s.mcp != nil && s.mcp.resource == resource {
		return s.mcp.origin, true
	}
	return "", false
}

// IsAppClient reports whether a query string or form body names a client of a workspace app.
func IsAppClient(encoded string) bool {
	for _, pair := range parsePairs(encoded) {
		if pair[0] == "client_id" && strings.HasPrefix(pair[1], appClientPrefix) {
			return true
		}
	}
	return false
}

// UsesBasicAuth: an Authorization header with the Basic scheme (client_secret_basic).
func UsesBasicAuth(r *http.Request) bool {
	value := r.Header.Get("Authorization")
	return len(value) > 6 && strings.EqualFold(value[:6], "basic ")
}

func managesWithoutWrite(list []string) bool {
	return contains(list, "tasks:manage") && !contains(list, "tasks:write") ||
		contains(list, "docs:manage") && !contains(list, "docs:write")
}

func allKnown(list []string) bool {
	for _, s := range list {
		if !contains(scopes, s) {
			return false
		}
	}
	return true
}

// AgentPrincipalFunc is the principal of a connection "as agent" (agent_profile_id) from the agent's card; nil
// when the card gives nothing.
type AgentPrincipalFunc func(ctx context.Context, database *db.Database, agentProfileID string, grantID id.ID) (*apitokens.Principal, error)

// ConsentAgentsFunc is the external agents an owner or admin may connect a client as, for the consent page.
type ConsentAgentsFunc func(ctx context.Context, tx *sql.Tx, userID id.ID) ([]any, error)

var (
	agentPrincipalHook AgentPrincipalFunc
	consentAgentsHook  ConsentAgentsFunc
)

// SetAgentHooks is how S8 (agent/external) plugs in connections "as agent". Without it such grants authenticate
// nobody and the consent page lists no agents.
func SetAgentHooks(principal AgentPrincipalFunc, consent ConsentAgentsFunc) {
	agentPrincipalHook, consentAgentsHook = principal, consent
}

func agentPrincipal(ctx context.Context, database *db.Database, agent string, grant id.ID) (*apitokens.Principal, error) {
	if agentPrincipalHook == nil {
		return nil, nil
	}
	return agentPrincipalHook(ctx, database, agent, grant)
}

func consentAgents(ctx context.Context, tx *sql.Tx, user id.ID) ([]any, error) {
	if consentAgentsHook == nil {
		return []any{}, nil
	}
	return consentAgentsHook(ctx, tx, user)
}
