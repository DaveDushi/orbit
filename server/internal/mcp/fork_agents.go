// Fork: external agents on /mcp (mcp.rs: agent_allowed, agent_write, the agent branch of TaskTools::execute) and
// the tools whose handlers other port areas still owe.

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

// AgentTools is what /mcp needs from agent/external: the agent tokens, the agents' own tools and their limits.
type AgentTools interface {
	// Authenticate is external::authenticate_token: the principal of a live orb_agent_ token, nil when there is
	// none.
	Authenticate(ctx context.Context, token string) (*apitokens.Principal, error)
	// AllowCall counts one MCP call of the agent; false over 600 a minute.
	AllowCall(profileID id.ID) bool
	// Call runs one of the agents' own tools (external::call).
	Call(ctx context.Context, principal *apitokens.Principal, name string,
		args map[string]json.RawMessage) (json.RawMessage, *RPCError)
	// AuditWrite is external::audit_write: the audit log entry of a write the agent made through a shared tool.
	AuditWrite(ctx context.Context, principal *apitokens.Principal, tool string, detail map[string]any)
	// UploadHTTP is POST /mcp/files (external_files::upload_http) for an agent's principal.
	UploadHTTP(w http.ResponseWriter, r *http.Request, principal *apitokens.Principal)
	// DownloadHTTP is GET /mcp/files/{file_id} (external_files::download_http) for an agent's principal.
	DownloadHTTP(w http.ResponseWriter, r *http.Request, principal *apitokens.Principal, fileID string)
	// ConversationAllowed and MessageAllowed are agent_scope's card checks of chat (true for a nil card).
	ConversationAllowed(ctx context.Context, limits *apitokens.AgentLimits, conversationID id.ID) (bool, error)
	MessageAllowed(ctx context.Context, limits *apitokens.AgentLimits, messageID id.ID) (bool, error)
}

// cardChecks are the card checks of the chat tools (the agents of the server; nil without them).
var cardChecks AgentTools

// WithAgents accepts agent tokens and serves the agents' tools (McpState::with_agents).
func (s *Server) WithAgents(agents AgentTools) *Server {
	s.agents = agents
	s.tools.calls.agents = agents
	cardChecks = agents
	return s
}

// isAgentTool is external::is_agent_tool.
func isAgentTool(name string) bool {
	switch name {
	case "wait_for_messages", "send_message", "set_status", "upload_file", "get_message_file":
		return true
	}
	return false
}

// agentAllowed is agent_allowed: the shared tools of an external agent. A new tool stays off agents until it is
// named here; the card's scopes limit them further. It deletes no task, makes no project and trashes no Drive
// item.
func agentAllowed(name string) bool {
	if agentWrite(name) {
		return true
	}
	switch name {
	case "get_me", "list_projects", "list_tasks", "get_task", "list_task_statuses", "list_labels",
		"list_milestones", "list_cycles", "list_members", "list_comments", "list_time_entries", "list_docs",
		"get_doc", "search_docs", "get_database", "query_database", "drive_list", "drive_search", "drive_info",
		"drive_read", "drive_download", "list_conversations", "list_messages", "get_thread", "search_messages",
		// Fork: upstream e925d126's image reads (the card's tasks:read / docs:read and the same access checks).
		"read_task_attachment", "read_doc_file":
		return true
	}
	return false
}

// agentWrite is agent_write: the writes an external agent makes through the shared tools, for its audit log.
func agentWrite(name string) bool {
	switch name {
	case "create_task", "update_task", "create_comment", "log_time", "create_doc", "update_doc",
		"create_database_row", "update_database_row", "drive_create_folder", "drive_upload_text", "drive_move",
		"drive_rename", "drive_upload_start", "drive_upload_parts", "drive_upload_complete":
		return true
	}
	return false
}

// isDriveTool: the tools of mcp_drive.rs. Their audit detail is the IDs and the name, never an uploaded text.
func isDriveTool(name string) bool {
	switch name {
	case "drive_list", "drive_search", "drive_info", "drive_read", "drive_create_folder", "drive_upload_text",
		"drive_move", "drive_rename", "drive_trash", "drive_download", "drive_upload_start", "drive_upload_parts",
		"drive_upload_complete":
		return true
	}
	return false
}

// pendingTools are listed tools whose handler another port area still owes (S5 Drive). Until then they answer
// as Rust without a Drive service: "Resource is not available". An area that registers a handler deletes its
// names here (register panics on a name that is both).
var pendingTools = map[string]bool{}

func init() {
	for name := range pendingTools {
		register(name, func(context.Context, *tokenapi.Authorized, map[string]json.RawMessage) (any, error) {
			return nil, refusal("Resource is not available")
		})
	}
}

// auditDetail is what the audit entry of an agent's write keeps: {"id": the result's id} (null without one), or
// for a Drive tool the arguments node_id, parent_id and name.
func auditDetail(name string, args map[string]json.RawMessage, result json.RawMessage) map[string]any {
	detail := map[string]any{}
	if isDriveTool(name) {
		for _, key := range []string{"node_id", "parent_id", "name", "upload_id"} {
			if raw, ok := args[key]; ok {
				detail[key] = raw
			}
		}
		return detail
	}
	var envelope struct {
		StructuredContent map[string]json.RawMessage `json:"structuredContent"`
	}
	_ = json.Unmarshal(result, &envelope)
	if raw, ok := envelope.StructuredContent["id"]; ok {
		detail["id"] = raw
	} else {
		detail["id"] = nil
	}
	return detail
}

// agentTokenPrefix is external::TOKEN_PREFIX.
const agentTokenPrefix = "orb_agent_"

// The result and error forms of the tools, for agent/external.

// Structured is CallToolResult::structured.
func Structured(value any) (json.RawMessage, *RPCError) { return result(value, nil) }

// ToolRefusal is CallToolResult::error with one text block.
func ToolRefusal(message string) json.RawMessage { return toolRefusal(message) }

// InvalidParams is ErrorData::invalid_params without data.
func InvalidParams(message string) *RPCError { return invalidParams(message) }

// InternalError is ErrorData::internal_error without data.
func InternalError(message string) *RPCError { return internalError(message) }

// ParseID is parse_id: "Invalid identifier" for a bad id.
func ParseID(raw string) (id.ID, *RPCError) { return parseID(raw) }

// Arguments is arguments: decode the tool's arguments, refusing unknown fields.
func Arguments(raw map[string]json.RawMessage, dst any) *RPCError { return arguments(raw, dst) }

// Success is CallToolResult::success: the content blocks (already JSON) without structured content.
func Success(blocks ...json.RawMessage) json.RawMessage {
	out := []byte(`{"content":[`)
	for i, block := range blocks {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, block...)
	}
	return append(out, `],"isError":false}`...)
}

// RegisterAgentFiles mounts /mcp/files for external agents (mcp::router with agents): POST uploads a file for
// send_message, GET reads a file of a message on the card. Undocumented, as in the Rust fork's contract.
func RegisterAgentFiles(r *httpx.Router, s *Server) {
	r.HandleHTTP("POST /mcp/files", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if principal := s.agentOf(w, req); principal != nil {
			s.agents.UploadHTTP(w, req, principal)
		}
	}), true)
	r.HandleHTTP("GET /mcp/files/{file_id}", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if principal := s.agentOf(w, req); principal != nil {
			s.agents.DownloadHTTP(w, req, principal, req.PathValue("file_id"))
		}
	}), true)
}

// agentOf is agent_of: the external agent of a /mcp/files request, its credential checked as for /mcp. A
// person's credential gets 403. nil when the answer is written.
func (s *Server) agentOf(w http.ResponseWriter, r *http.Request) *apitokens.Principal {
	principals, status := s.authenticate(r)
	switch {
	case status == http.StatusUnauthorized:
		w.Header().Set("WWW-Authenticate", s.challengeFor(r))
		w.WriteHeader(status)
		return nil
	case status != http.StatusOK:
		w.WriteHeader(status)
		return nil
	case s.agents == nil:
		w.WriteHeader(http.StatusNotFound)
		return nil
	case len(principals) != 1 || principals[0].Agent == nil:
		w.WriteHeader(http.StatusForbidden)
		return nil
	}
	return principals[0]
}

// smallBodyBytes is SMALL_BODY_BYTES: the largest body of most MCP requests.
const smallBodyBytes = 64 * 1024

// largeRequests (LARGE_REQUESTS) are the requests over smallBodyBytes that this server reads at the same time:
// each holds its body several times.
var largeRequests = make(chan struct{}, 4)

// bodyLimit is the body part of mcp::run: only a credential that may upload files (a person's with tasks:write or
// docs:write, or an agent's with chat:write) gets the large limit, and only a few such requests run at the same
// time. It returns false after writing 413; release ends the large request.
func bodyLimit(w http.ResponseWriter, r *http.Request, principals []*apitokens.Principal) (release func(), ok bool) {
	uploads := false
	for _, p := range principals {
		if p.Agent != nil {
			uploads = uploads || p.Agent.ChatWrite
		} else {
			uploads = uploads || (p.ServiceAccount == nil && (p.Allows(apitokens.TasksWrite) || p.Allows(apitokens.DocsWrite)))
		}
	}
	// A chunked body has no length, whatever another header says.
	length := int64(-1)
	if len(r.TransferEncoding) == 0 && r.Header.Get("Transfer-Encoding") == "" {
		length = r.ContentLength
	}
	switch {
	case length >= 0 && length <= smallBodyBytes:
		return func() {}, true
	case length >= 0 && uploads && length <= MaxRequestBodyBytes:
		largeRequests <- struct{}{}
		return func() { <-largeRequests }, true
	case length >= 0:
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return nil, false
	}
	// Without a length (chunked, or a request without a body) the small limit holds.
	body, err := readAtMost(r, smallBodyBytes)
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return nil, false
	}
	r.Body = body
	r.ContentLength = -1
	return func() {}, true
}

// readAtMost reads the whole body when it has at most limit bytes.
func readAtMost(r *http.Request, limit int64) (io.ReadCloser, error) {
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("body too large")
	}
	return io.NopCloser(bytesReader(data)), nil
}

// The external agent's card in the chat tools (token_api: conversations, messages, thread, search_messages): only
// the conversations on its card; another answers like an unknown one (NotAvailable). The checks run after the
// scope check and before the read, as in Rust.

func cardConversation(ctx context.Context, api *tokenapi.Authorized, conversationID id.ID) error {
	limits := api.Principal().Agent
	if limits == nil || cardChecks == nil {
		return nil
	}
	allowed, err := cardChecks.ConversationAllowed(ctx, limits, conversationID)
	if err != nil {
		return err
	}
	if !allowed {
		return tokenapi.ErrNotAvailable
	}
	return nil
}

func cardMessage(ctx context.Context, api *tokenapi.Authorized, messageID id.ID) error {
	limits := api.Principal().Agent
	if limits == nil || cardChecks == nil {
		return nil
	}
	allowed, err := cardChecks.MessageAllowed(ctx, limits, messageID)
	if err != nil {
		return err
	}
	if !allowed {
		return tokenapi.ErrNotAvailable
	}
	return nil
}

// cardConversations keeps the conversations on the card (list_conversations_for filters in SQL; the list has
// no pages, so the result is the same).
func cardConversations(ctx context.Context, api *tokenapi.Authorized, list []chat.ConversationRecord) ([]chat.ConversationRecord, error) {
	if api.Principal().Agent == nil || cardChecks == nil {
		return list, nil
	}
	kept := list[:0:0]
	for _, conversation := range list {
		if err := cardConversation(ctx, api, conversation.ID); errors.Is(err, tokenapi.ErrNotAvailable) {
			continue
		} else if err != nil {
			return nil, err
		}
		kept = append(kept, conversation)
	}
	return kept, nil
}

// WithMCPOrigin serves /mcp on the MCP public origin too (OAuthState::mcp_origins): its host and origin pass the
// transport's checks, and it takes OAuth and agent credentials only. "" leaves it off.
func (s *Server) WithMCPOrigin(origin string) *Server {
	s.mcpOrigin = strings.TrimRight(origin, "/")
	return s
}

// onMCPOrigin is OAuthState::on_mcp_origin: the request's Host is the MCP public origin's authority.
func (s *Server) onMCPOrigin(r *http.Request) bool {
	if s.mcpOrigin == "" {
		return false
	}
	authority := s.mcpOrigin
	if _, rest, ok := strings.Cut(authority, "://"); ok {
		authority = rest
	}
	return strings.EqualFold(r.Host, authority)
}

// rebindingCheck is the transport's host and origin check with the allowed origins of the server: the public
// origin, and the MCP public origin when set.
func (s *Server) rebindingCheck(r *http.Request) *reply {
	refusal := newDNSRebindingGuard(s.origin).check(r)
	if refusal != nil && s.mcpOrigin != "" && newDNSRebindingGuard(s.mcpOrigin).check(r) == nil {
		return nil
	}
	return refusal
}

// challengeFor is OAuthState::challenge(headers): on the MCP public origin, its own resource metadata (the
// second issuer, S6); else the public origin's.
func (s *Server) challengeFor(r *http.Request) string {
	if s.oauth != nil && s.onMCPOrigin(r) {
		return `Bearer resource_metadata="` + s.mcpOrigin + `/.well-known/oauth-protected-resource/mcp", scope="tasks:read"`
	}
	return s.challenge()
}
