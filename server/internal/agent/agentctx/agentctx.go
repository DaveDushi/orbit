// Package agentctx holds what the agent scope layer (package agent) puts on a request that carries an agent
// session token: the agent, its tools, and whether the session is a dry run. A leaf package, so chat, tasks and the
// other packages read it without importing the agent package (Rust request extensions SessionAgent, AgentTools,
// DryRun).
package agentctx

import (
	"context"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/httpx"
)

// TokenPrefix starts every agent session token. Normal session tokens are base64url and never contain a `.`.
const TokenPrefix = "orbit-agent."

// Session is an agent session's scope on a request.
type Session struct {
	// AgentUserID is the custom agent's bot user; "" for the default agent.
	AgentUserID string
	// Tools is a custom agent's tools; nil for the default agent.
	Tools []string
	// DryRun: a routine's test run (or a changed script): the agent tool routes answer a write with what it would do.
	DryRun bool
}

type key struct{}

// With returns r with s on its context.
func With(r *http.Request, s *Session) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), key{}, s))
}

// Of is the agent session of the request's context; nil for a person's request.
func Of(ctx context.Context) *Session {
	s, _ := ctx.Value(key{}).(*Session)
	return s
}

// IsAgentToken: the request's bearer token is an agent session's (Rust token.starts_with(TOKEN_PREFIX)).
func IsAgentToken(header http.Header) bool {
	token, ok := httpx.BearerToken(header)
	return ok && strings.HasPrefix(token, TokenPrefix)
}

// APICall is one request that orbit_api dispatches in the server's own process (package agent, api_call.go) after
// it checked the operation against the contract and its own deny list. The scope layer then skips its route lists
// for exactly this method and path. Only Go code puts it on a context: no HTTP request can carry it.
type APICall struct {
	Method string
	Path   string
	// Read: the operation only reads, so a dry run may make it.
	Read bool
}

type apiCallKey struct{}

// WithAPICall returns ctx with call on it.
func WithAPICall(ctx context.Context, call *APICall) context.Context {
	return context.WithValue(ctx, apiCallKey{}, call)
}

// APICallOf is the in-process orbit_api call of the context; nil for every other request.
func APICallOf(ctx context.Context) *APICall {
	call, _ := ctx.Value(apiCallKey{}).(*APICall)
	return call
}
