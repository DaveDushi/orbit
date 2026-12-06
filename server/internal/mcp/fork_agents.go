// Fork: external agents on /mcp (mcp.rs: agent_allowed, agent_write, the agent branch of TaskTools::execute) and
// the tools whose handlers other port areas still owe.

package mcp

import (
	"context"
	"encoding/json"

	"github.com/coollabsio/orbit/server/internal/apitokens"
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
}

// WithAgents accepts agent tokens and serves the agents' tools (McpState::with_agents).
func (s *Server) WithAgents(agents AgentTools) *Server {
	s.agents = agents
	s.tools.calls.agents = agents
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
		"drive_read", "list_conversations", "list_messages", "get_thread", "search_messages":
		return true
	}
	return false
}

// agentWrite is agent_write: the writes an external agent makes through the shared tools, for its audit log.
func agentWrite(name string) bool {
	switch name {
	case "create_task", "update_task", "create_comment", "log_time", "create_doc", "update_doc",
		"create_database_row", "update_database_row", "drive_create_folder", "drive_upload_text", "drive_move",
		"drive_rename":
		return true
	}
	return false
}

// isDriveTool: the tools of mcp_drive.rs. Their audit detail is the IDs and the name, never an uploaded text.
func isDriveTool(name string) bool {
	switch name {
	case "drive_list", "drive_search", "drive_info", "drive_read", "drive_create_folder", "drive_upload_text",
		"drive_move", "drive_rename", "drive_trash":
		return true
	}
	return false
}

// pendingTools are listed tools whose handler another port area still owes (S5 Drive). Until then they answer
// as Rust without a Drive service: "Resource is not available". An area that registers a handler deletes its
// names here (register panics on a name that is both).
var pendingTools = map[string]bool{
	"drive_list": true, "drive_search": true, "drive_info": true, "drive_read": true, "drive_create_folder": true,
	"drive_upload_text": true, "drive_move": true, "drive_rename": true, "drive_trash": true,
}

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
		for _, key := range []string{"node_id", "parent_id", "name"} {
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
