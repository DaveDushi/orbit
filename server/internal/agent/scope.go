package agent

// Agent sessions act as one person, but only on the work of one workspace. A request that
// carries an agent token (`Authorization: Bearer orbit-agent.…`) passes this layer only for routes of that workspace
// that are not about accounts, access or administration. Everything after the layer is the normal session path, so
// every permission rule of the person still applies.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/session"
)

// denied is the workspace route segments an agent session never reaches. mcp-apps: only people use an app in chat
// (mcp_apps.go).
var denied = []string{"agent", "agent-integrations", "agent-skills", "agents", "api-tokens", "apps", "audit", "bots",
	"connectors", "drive", "exports", "github", "imports", "invitations", "live", "mail", "mcp-apps", "project-grants", "restore", "roles", "storage",
	"transfer-ownership", "workspace-apps"}

// The mail routes are denied too: the agent reads the driver's mail only through /agent-tools/mail, in a DM of two.

// Allows: an agent session of workspaceID may make this request.
func Allows(workspaceID, method, path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/v1/workspaces/")
	if !ok {
		return false
	}
	if rest, ok = strings.CutPrefix(rest, workspaceID); !ok {
		return false
	}
	rest = strings.TrimRight(rest, "/")
	if rest == "" {
		// The workspace itself: read it, never rename or delete it.
		return method == http.MethodGet
	}
	if rest, ok = strings.CutPrefix(rest, "/"); !ok {
		// Another workspace whose id starts with this one.
		return false
	}
	parts := strings.Split(rest, "/")
	segment := parts[0]
	if slices.Contains(denied, segment) {
		return false
	}
	// GitHub anywhere: those routes act with a person's own GitHub token.
	if slices.Contains(parts, "github") {
		return false
	}
	switch segment {
	case "members", "routines", "scheduled-messages", "scripts", "agent-followups", "agent-heartbeats", "agent-heartbeat-defaults", "agent-team-pa", "agent-work-days":
		return method == http.MethodGet
	}
	n := len(parts)
	switch method {
	case http.MethodDelete:
		if n == 2 && (segment == "pages" || segment == "tasks" || segment == "projects") ||
			n == 3 && parts[2] == "permanent" || segment == "databases" {
			return false
		}
	case http.MethodPost:
		if n == 3 && parts[1] == "trash" && parts[2] == "empty" ||
			n == 4 && segment == "databases" && parts[2] == "rows" && parts[3] == "trash" {
			return false
		}
	}
	if (method == http.MethodPut || method == http.MethodDelete) && n == 3 && segment == "projects" && parts[2] == "icon" {
		return false
	}
	// The agent posts as itself (the internal route), never as its driver: a chat message, an edit or a forward by an
	// agent session (or code in its sandbox) would be a "yes" that approves its own write (Approve).
	if segment == "chat" && (method == http.MethodPost && n == 4 && parts[1] == "conversations" && parts[3] == "messages" ||
		method == http.MethodPost && n == 4 && parts[1] == "messages" && parts[3] == "forward" ||
		(method == http.MethodPatch || method == http.MethodPut) && n == 3 && parts[1] == "messages") {
		return false
	}
	// Huddles are live calls between people (and a join answers with TURN credentials): an agent session only
	// reads who is in one.
	if segment == "chat" && method != http.MethodGet && (n >= 2 && parts[1] == "huddles" ||
		n == 4 && parts[1] == "conversations" && parts[3] == "huddle") {
		return false
	}
	// A person's rough notes of a huddle are theirs alone (.ai/huddle-notes.md): a shared thread's transcript keeps
	// what a run reads.
	if segment == "chat" && n == 4 && parts[1] == "huddle-notes" && parts[3] == "draft" {
		return false
	}
	// Pins too: the agent pins as itself, after the driver's yes (pin_message, /agent-tools/pin).
	if segment == "chat" && method == http.MethodPut && n == 4 && parts[1] == "messages" && parts[3] == "pin" {
		return false
	}
	// A suggested edit of a doc comment is decided by a person in their editor (page_runs.go), never by an agent.
	if segment == "pages" && n == 7 && parts[2] == "threads" && parts[4] == "suggestions" {
		return false
	}
	// The agent notes and reads memory; only people delete it.
	if segment == "agent-memory" {
		return method != http.MethodDelete
	}
	// Chat files: the agent reads their content and downloads images; it never uploads them.
	if file, ok := strings.CutPrefix(rest, "chat/files"); ok {
		file, ok = strings.CutPrefix(file, "/")
		if !ok {
			return false
		}
		fileID := strings.TrimSuffix(file, "/content")
		return method == http.MethodGet && fileID != "" && !strings.Contains(fileID, "/")
	}
	return true
}

// DryAllows: a dry run's session may make this request: reads, and the agent tool routes, which answer writes with
// dry_run themselves.
func DryAllows(method, path string) bool {
	if method == http.MethodGet || method == http.MethodHead {
		return true
	}
	if method != http.MethodPost {
		return false
	}
	// A database query is a read sent as POST: the agent's by names (agent-query) or the web app's (query).
	if parts := strings.Split(path, "/"); len(parts) >= 3 && parts[len(parts)-3] == "databases" &&
		(parts[len(parts)-1] == "query" || parts[len(parts)-1] == "agent-query") {
		return true
	}
	for _, tool := range []string{"/agent-tools/call", "/agent-tools/drive", "/agent-tools/scheduled",
		"/agent-tools/shopify-image", "/agent-tools/connect-card", "/agent-tools/trash", "/agent-tools/message", "/agent-tools/post", "/agent-tools/pin", "/agent-tools/mail", "/agent-tools/api", "/agent-tools/browser", "/agent-tools/code"} {
		if strings.HasSuffix(path, tool) {
			return true
		}
	}
	return false
}

// CustomAllows: a custom agent with these tools may make this request (after Allows).
func CustomAllows(workspaceID string, tools []string, method, path string) bool {
	rest, _ := strings.CutPrefix(path, "/api/v1/workspaces/")
	rest, _ = strings.CutPrefix(rest, workspaceID)
	rest = strings.TrimRight(rest, "/")
	rest = strings.TrimPrefix(rest, "/")
	return ToolsAllow(tools, method, rest)
}

// sandboxBodyMax is the largest tool request a sandbox call's token may send.
const sandboxBodyMax = 32 * 1024 * 1024

// bodyThread is the thread a tool request names: its conversation_id and root_message_id; ok false when the body
// is not a JSON object with a conversation.
func bodyThread(body []byte) (conversation string, root *string, ok bool) {
	var value map[string]any
	if json.Unmarshal(body, &value) != nil {
		return "", nil, false
	}
	conversation, ok = value["conversation_id"].(string)
	if !ok {
		return "", nil, false
	}
	switch raw := value["root_message_id"].(type) {
	case nil:
	case string:
		root = &raw
	default:
		return "", nil, false
	}
	return conversation, root, true
}

func refuse(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	(&httpx.Ctx{W: w, R: r, Info: httpx.InfoOf(r)}).Fail(apiError(status, code, detail))
}

// ScopeLayer checks agent tokens and leaves every other request alone. A custom agent's session also passes only for
// the routes of its tools; the scope goes on the request (agentctx).
func ScopeLayer(database *db.Database) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The session path reads a cookie before the bearer, so an agent token sent as a cookie would act as the
			// person with none of the checks below.
			for _, cookie := range r.Header.Values("Cookie") {
				if strings.Contains(cookie, agentctx.TokenPrefix) {
					refuse(w, r, http.StatusUnauthorized, "authentication_required",
						"An agent session is sent as a bearer token only.")
					return
				}
			}
			token, ok := httpx.BearerToken(r.Header)
			if !ok || !strings.HasPrefix(token, agentctx.TokenPrefix) {
				next.ServeHTTP(w, r)
				return
			}
			var (
				workspaceID                                  string
				agentUserID, tools, callID, callConversation sql.NullString
				callRoot, kind, scopes                       sql.NullString
				deletedAt                                    sql.NullInt64
				dry                                          db.Flag
			)
			err := database.Pool().QueryRowContext(r.Context(), "SELECT agent_sessions.workspace_id, "+
				"agent_sessions.agent_user_id, agent_sessions.dry_run, p.tools, p.deleted_at, "+
				"agent_sessions.sandbox_call_id, t.conversation_id AS call_conversation, t.root_message_id AS call_root, "+
				"p.kind, p.scopes "+
				"FROM sessions JOIN agent_sessions ON agent_sessions.session_id = sessions.id "+
				"LEFT JOIN agent_profiles p ON p.user_id = agent_sessions.agent_user_id "+
				"LEFT JOIN agent_sandbox_calls c ON c.id = agent_sessions.sandbox_call_id "+
				"LEFT JOIN agent_threads t ON t.thread_key = c.thread_key "+
				"WHERE sessions.token_hash = $1 AND sessions.revoked_at IS NULL", session.TokenHash(token)).
				Scan(&workspaceID, &agentUserID, &dry, &tools, &deletedAt, &callID, &callConversation, &callRoot, &kind,
					&scopes)
			if errors.Is(err, sql.ErrNoRows) {
				refuse(w, r, http.StatusUnauthorized, "authentication_required", "The agent session is not valid.")
				return
			}
			if err != nil {
				slog.Warn("agent session scope", "error", err.Error())
				refuse(w, r, http.StatusServiceUnavailable, "unavailable", "Try again in a moment.")
				return
			}
			scope := &agentctx.Session{AgentUserID: agentUserID.String, DryRun: bool(dry)}
			if agentUserID.Valid {
				// A custom agent: its tools, or none at all once it is deleted.
				scope.Tools = []string{}
				switch {
				case deletedAt.Valid:
				case kind.String == "external":
					// An external agent's session (external_powers.go): only the tools of its card's powers.
					scope.Tools = ExternalPowerTools(scopes.String)
				default:
					if decoded := decodeTools(tools); decoded != nil {
						scope.Tools = decoded
					}
				}
			}
			path, method := r.URL.Path, r.Method
			// orbit_api's own request (api_call.go): its operation passed the contract and the deny list there.
			call := agentctx.APICallOf(r.Context())
			dispatched := call != nil && call.Method == method && call.Path == path && dispatchedIn(workspaceID, path)
			allowed := dispatched || Allows(workspaceID, method, path) &&
				(scope.Tools == nil || CustomAllows(workspaceID, scope.Tools, method, path))
			if !allowed {
				detail := "The agent cannot use this route."
				if scope.Tools != nil {
					detail = "This agent's tools do not include this."
				}
				refuse(w, r, http.StatusForbidden, "agent_scope", detail)
				return
			}
			if scope.DryRun && !DryAllows(method, path) && !(dispatched && call.Read) {
				refuse(w, r, http.StatusConflict, "agent_dry_run", "Test run: Orbit did not do this write.")
				return
			}
			// A sandbox call's token acts only in the call's own thread.
			if callID.Valid && method == http.MethodPost && strings.Contains(path, "/agent-tools/") {
				body, err := io.ReadAll(io.LimitReader(r.Body, sandboxBodyMax+1))
				if err != nil || len(body) > sandboxBodyMax {
					refuse(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "The request body is too large.")
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				conversation, root, ok := bodyThread(body)
				same := ok && callConversation.Valid && conversation == callConversation.String &&
					(root == nil) == !callRoot.Valid && (root == nil || *root == callRoot.String)
				if !same {
					refuse(w, r, http.StatusForbidden, "agent_scope", "A sandbox command acts only in its own thread.")
					return
				}
			}
			next.ServeHTTP(w, agentctx.With(r, scope))
		})
	}
}

// dispatchedIn: an orbit_api request's path is in the session's workspace, or is not a workspace's path at all (the
// driver's own settings).
func dispatchedIn(workspaceID, path string) bool {
	base := "/api/v1/workspaces/" + workspaceID
	return path == base || strings.HasPrefix(path, base+"/") || !strings.HasPrefix(path, "/api/v1/workspaces/")
}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
