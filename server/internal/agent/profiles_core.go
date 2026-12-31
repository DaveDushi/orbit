package agent

// The custom agents' rules that the rest of the agent needs: the tool catalog,
// which workspace routes each tool needs, and who may use which agent.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// MaxAgents is how many agents one workspace may have (deleted ones do not count).
const MaxAgents = 20

// MaxProfileInstructionsChars is the longest custom agent instructions.
const MaxProfileInstructionsChars = 8_000

// MaxChannels is how many channels one agent may list.
const MaxChannels = 100

// MaxAgentUsers is the most people one agent's list may hold.
const MaxAgentUsers = 200

// ToolEntry is one tool of the catalog: its name as the sidecar names it, its group, and whether it writes.
type ToolEntry struct {
	Name   string
	Group  string
	Writes bool
}

// ToolCatalog is the default agent's tools, by group (apps/agent/src/tools.ts, media.ts, agent-sandbox.ts;
// apps/agent/test/profiles.test.ts keeps both lists the same).
var ToolCatalog = []ToolEntry{
	{"list_projects", "Tasks", false},
	{"search_tasks", "Tasks", false},
	{"get_task", "Tasks", false},
	{"create_task", "Tasks", true},
	{"update_task", "Tasks", true},
	{"comment_on_task", "Tasks", true},
	{"follow_task", "Tasks", true},
	{"link_doc_to_task", "Tasks", true},
	{"unlink_doc_from_task", "Tasks", true},
	{"list_task_drive_items", "Tasks", false},
	{"link_drive_item_to_task", "Tasks", true},
	{"unlink_drive_item_from_task", "Tasks", true},
	{"list_label_rules", "Tasks", false},
	{"create_label_rule", "Tasks", true},
	{"list_milestones_cycles", "Tasks", false},
	{"list_members", "People", false},
	{"ask_teammate", "People", true},
	{"send_direct_message", "People", true},
	{"post_in_channel", "People", true},
	{"list_pages", "Docs", false},
	{"search_pages", "Docs", false},
	{"read_page", "Docs", false},
	{"read_file", "Docs", false},
	{"create_page", "Docs", true},
	{"update_page", "Docs", true},
	{"write_file", "Docs", true},
	{"list_page_drive_files", "Docs", false},
	{"find_drive_file_pages", "Docs", false},
	{"insert_drive_file", "Docs", true},
	{"replace_drive_file", "Docs", true},
	{"remove_drive_file", "Docs", true},
	{"read_database", "Docs", false},
	{"add_database_row", "Docs", true},
	{"update_database_row", "Docs", true},
	{"move_to_trash", "Trash", true},
	// The driver's Orbit Mail, in a DM of two only (mail_tools.go).
	{"mail_list", "Mail", false},
	{"mail_search", "Mail", false},
	{"mail_read", "Mail", false},
	{"mail_draft", "Mail", true},
	{"mail_attach", "Mail", true},
	{"mail_send", "Mail", true},
	{"read_messages", "Chat", false},
	{"search_messages", "Chat", false},
	{"read_huddle_notes", "Chat", false},
	{"read_chat_file", "Chat", false},
	{"send_chat_files", "Chat", true},
	{"list_pins", "Chat", false},
	{"pin_message", "Chat", true},
	{"unpin_message", "Chat", true},
	{"move_to_thread", "Chat", true},
	{"drive_list", "Drive", false},
	{"drive_search", "Drive", false},
	{"drive_info", "Drive", false},
	{"drive_read", "Drive", false},
	{"drive_create_folder", "Drive", true},
	{"drive_save_text", "Drive", true},
	{"drive_move", "Drive", true},
	{"drive_rename", "Drive", true},
	{"drive_trash", "Drive", true},
	{"drive_share", "Drive", true},
	{"memory_recall", "Memory", false},
	{"memory_zoom", "Memory", false},
	{"memory_note", "Memory", true},
	{"memory_summarize", "Memory", true},
	{"list_routines", "Routines and reminders", false},
	{"schedule_routine", "Routines and reminders", true},
	{"remind_me", "Routines and reminders", true},
	{"send_later", "Routines and reminders", true},
	{"list_scripts", "Routines and reminders", false},
	{"save_script", "Routines and reminders", true},
	{"test_routine", "Routines and reminders", true},
	{"approve_routine_script", "Routines and reminders", true},
	{"set_routine_script", "Routines and reminders", true},
	{"update_routine", "Routines and reminders", true},
	{"repair_routine_script", "Routines and reminders", true},
	// Event triggers of routines (scheduled/triggers.go): a webhook URL that starts a run.
	{"list_routine_triggers", "Routines and reminders", false},
	{"create_routine_trigger", "Routines and reminders", true},
	{"update_routine_trigger", "Routines and reminders", true},
	// Follow-ups the agent sets for itself and the driver's heartbeat with it (scheduled/proactive.go).
	{"set_followup", "Routines and reminders", true},
	{"list_followups", "Routines and reminders", false},
	{"update_followup", "Routines and reminders", true},
	{"set_heartbeat", "Routines and reminders", true},
	// Passes a job to the other PA (the default agent ↔ the workspace's Team PA) as its follow-up.
	{"handover", "Routines and reminders", true},
	{"use_integration", "Connected services", true},
	{"drive_image_to_shopify", "Connected services", true},
	{"connect_card", "Connected services", false},
	{"media_shell", "Media", true},
	{"work_from_drive", "Media", false},
	{"work_from_mail", "Media", false},
	{"view_image", "Media", false},
	{"work_to_drive", "Media", true},
	// Runs code in the agent's own gVisor sandbox: a custom agent with the tool ticked, the default agent with its
	// Code sandbox switch on.
	{"sandbox_shell", "Sandbox", true},
	// The driver's Orbit desktop browser (browser.go): the driver allows each run and each new site there.
	{"browser_open", "Browser", true},
	{"browser_navigate", "Browser", true},
	{"browser_snapshot", "Browser", false},
	{"browser_click", "Browser", true},
	{"browser_type", "Browser", true},
	{"browser_select", "Browser", true},
	{"browser_scroll", "Browser", false},
	{"browser_screenshot", "Browser", false},
	{"browser_extract", "Browser", false},
	{"browser_back", "Browser", true},
	{"browser_close", "Browser", true},
	{"browser_wait_for", "Browser", false},
	{"browser_tabs", "Browser", true},
	{"browser_dialog", "Browser", true},
	{"browser_hover", "Browser", true},
	{"browser_double_click", "Browser", true},
	{"browser_press", "Browser", true},
	{"browser_drag", "Browser", true},
	{"browser_click_at", "Browser", true},
	{"browser_upload", "Browser", true},
	{"browser_downloads", "Browser", false},
	{"browser_console", "Browser", false},
	{"browser_inspect", "Browser", false},
	{"browser_performance", "Browser", false},
	{"browser_extract_table", "Browser", false},
	{"browser_network_requests", "Browser", false},
	{"browser_network_response", "Browser", false},
	{"browser_eval", "Browser", true},
	{"browser_steps", "Browser", true},
	{"browser_save_oauth_client", "Browser", true},
	// A project's code workspace (code_tools.go): a coding agent on the project's own VM, a pull request on a new branch.
	{"code_task", "Code", true},
	{"code_task_status", "Code", false},
	{"code_task_cancel", "Code", true},
	{"repo_read_file", "Code", false},
	{"repo_search", "Code", false},
	// Every documented Orbit operation as the driver, with the driver's yes for writes (api_call.go): the apps show
	// the group as the card's "Full app access" switch.
	{"orbit_api_search", "Full app access", false},
	{"orbit_api", "Full app access", true},
}

var (
	taskTools = []string{"list_projects", "search_tasks", "get_task", "create_task", "update_task",
		"comment_on_task", "follow_task", "link_doc_to_task", "unlink_doc_from_task", "list_task_drive_items",
		"link_drive_item_to_task", "unlink_drive_item_from_task", "list_label_rules", "create_label_rule",
		"list_milestones_cycles"}
	pageTools = []string{"list_pages", "search_pages", "read_page", "read_file", "create_page", "update_page",
		"write_file", "list_page_drive_files", "find_drive_file_pages", "insert_drive_file"}
	memoryTools     = []string{"memory_recall", "memory_zoom", "memory_note", "memory_summarize"}
	driveRouteTools = []string{"drive_list", "drive_search", "drive_info", "drive_read", "drive_create_folder",
		"drive_save_text", "drive_move", "drive_rename", "drive_trash", "drive_share", "work_from_drive",
		"view_image", "work_to_drive", "send_chat_files"}
	conversationListTools = []string{"read_messages", "list_pins", "schedule_routine", "list_routines", "send_later",
		"update_routine"}
	scheduledRouteTools = []string{"schedule_routine", "remind_me", "send_later", "save_script", "test_routine",
		"approve_routine_script", "set_routine_script", "update_routine", "repair_routine_script", "set_followup",
		"list_followups", "update_followup", "set_heartbeat", "handover", "list_routine_triggers", "create_routine_trigger",
		"update_routine_trigger"}
)

// routeNeed is what a workspace route needs from a custom agent's tools: always (nil, true), one of the tools
// (list, true), or never (nil, false). rest is the path after /api/v1/workspaces/{id}/, without a trailing slash.
func routeNeed(method, rest string) ([]string, bool) {
	parts := strings.Split(rest, "/")
	n := len(parts)
	get := method == http.MethodGet
	is := func(i int, s string) bool { return i < n && parts[i] == s }
	switch {
	case n == 1 && parts[0] == "" && get, n == 1 && is(0, "members") && get:
		return nil, true
	case is(0, "projects") && get, is(0, "tasks") && get:
		return taskTools, true
	case n == 1 && is(0, "tasks") && method == http.MethodPost:
		return []string{"create_task"}, true
	case n == 3 && is(0, "projects") && is(2, "label-rules") && method == http.MethodPost:
		return []string{"create_label_rule"}, true
	case n == 2 && is(0, "tasks") && method == http.MethodPatch:
		return []string{"update_task"}, true
	case n == 3 && is(0, "tasks") && is(2, "comments") && method == http.MethodPost:
		return []string{"comment_on_task"}, true
	case n == 4 && is(0, "tasks") && is(2, "followers") && is(3, "me") &&
		(method == http.MethodPut || method == http.MethodDelete):
		return []string{"follow_task"}, true
	case n == 3 && is(0, "tasks") && is(2, "linked-docs") && method == http.MethodPost:
		return []string{"link_doc_to_task"}, true
	case n == 4 && is(0, "tasks") && is(2, "linked-docs") && method == http.MethodDelete:
		return []string{"unlink_doc_from_task"}, true
	case n == 3 && is(0, "tasks") && is(2, "drive-links") && method == http.MethodPost:
		return []string{"link_drive_item_to_task"}, true
	case n == 4 && is(0, "tasks") && is(2, "drive-links") && method == http.MethodDelete:
		return []string{"unlink_drive_item_from_task"}, true
	case is(0, "pages") && get:
		return pageTools, true
	case n == 1 && is(0, "pages") && method == http.MethodPost:
		return []string{"create_page"}, true
	case n == 2 && is(0, "pages") && method == http.MethodPatch:
		return []string{"create_page", "update_page"}, true
	case n == 3 && is(0, "pages") && is(2, "drive-files") && method == http.MethodPost:
		return []string{"insert_drive_file"}, true
	case n == 4 && is(0, "pages") && is(2, "drive-files") && method == http.MethodPut && parts[3] != "resolve":
		return []string{"replace_drive_file"}, true
	case n == 4 && is(0, "pages") && is(2, "drive-files") && method == http.MethodDelete && parts[3] != "resolve":
		return []string{"remove_drive_file"}, true
	case n == 5 && is(0, "pages") && is(2, "files") && is(4, "content") && method == http.MethodPut:
		return []string{"write_file"}, true
	case n == 3 && is(0, "databases") && is(2, "schema") && get:
		return []string{"read_database"}, true
	case n == 3 && is(0, "databases") && (is(2, "agent-query") || is(2, "query")) && method == http.MethodPost:
		return []string{"read_database"}, true
	case n == 3 && is(0, "databases") && is(2, "agent-rows") && method == http.MethodPost:
		return []string{"add_database_row"}, true
	case n == 4 && is(0, "databases") && is(2, "agent-rows") && method == http.MethodPatch:
		return []string{"update_database_row"}, true
	case n == 2 && is(0, "chat") && is(1, "conversations") && get:
		return conversationListTools, true
	case n == 4 && is(0, "chat") && is(1, "conversations") && is(3, "messages") && get:
		return []string{"read_messages"}, true
	case n == 4 && is(0, "chat") && is(1, "conversations") && is(3, "pins") && get:
		return []string{"list_pins"}, true
	case n == 4 && is(0, "chat") && is(1, "conversations") && is(3, "thread-moves") && method == http.MethodPost:
		return []string{"move_to_thread"}, true
	case n == 3 && is(0, "chat") && is(1, "threads") && get:
		return []string{"read_messages"}, true
	case n == 2 && is(0, "chat") && is(1, "search") && get:
		return []string{"search_messages"}, true
	case (n == 2 || n == 3) && is(0, "chat") && is(1, "huddle-notes") && get:
		return []string{"read_huddle_notes"}, true
	case n == 4 && is(0, "chat") && is(1, "files") && is(3, "content") && get:
		return []string{"read_chat_file"}, true
	case n == 3 && is(0, "chat") && is(1, "files") && get:
		return []string{"view_image"}, true
	case is(0, "agent-memory"):
		return memoryTools, true
	case n == 1 && is(0, "agent-tools") && get:
		return []string{"use_integration"}, true
	case n == 2 && is(0, "agent-tools") && is(1, "call") && method == http.MethodPost:
		return []string{"use_integration"}, true
	case n == 2 && is(0, "agent-tools") && is(1, "drive") && method == http.MethodPost:
		return driveRouteTools, true
	case n == 2 && is(0, "agent-tools") && is(1, "mail") && method == http.MethodPost:
		return mailRouteTools, true
	case n == 2 && is(0, "agent-tools") && is(1, "trash") && method == http.MethodPost:
		return []string{"move_to_trash"}, true
	case n == 2 && is(0, "agent-tools") && is(1, "message") && method == http.MethodPost:
		return []string{"send_direct_message"}, true
	case n == 2 && is(0, "agent-tools") && is(1, "post") && method == http.MethodPost:
		return []string{"post_in_channel"}, true
	case n == 2 && is(0, "agent-tools") && is(1, "api") && get:
		return []string{"orbit_api", "orbit_api_search"}, true
	case n == 2 && is(0, "agent-tools") && is(1, "api") && method == http.MethodPost:
		return []string{"orbit_api"}, true
	case n == 2 && is(0, "agent-tools") && is(1, "browser") && method == http.MethodPost:
		return BrowserTools, true
	case n == 2 && is(0, "agent-tools") && is(1, "code") && method == http.MethodPost:
		return CodeTools, true
	case n == 2 && is(0, "agent-tools") && is(1, "pin") && method == http.MethodPost:
		return []string{"pin_message", "unpin_message"}, true
	case n >= 2 && is(0, "agent-tools") && is(1, "jobs") && method == http.MethodPost:
		return nil, true
	case n == 2 && is(0, "agent-tools") && is(1, "connect-card") && method == http.MethodPost:
		return []string{"connect_card"}, true
	case n == 2 && is(0, "agent-tools") && is(1, "shopify-image") && method == http.MethodPost:
		return []string{"drive_image_to_shopify"}, true
	case n >= 2 && is(0, "agent-tools") && is(1, "skills") && get, n == 2 && is(0, "agent-tools") && is(1, "agents") && get:
		return nil, true
	case n == 2 && is(0, "agent-tools") && is(1, "scheduled") && method == http.MethodPost:
		return scheduledRouteTools, true
	case n == 1 && is(0, "routines") && get:
		return []string{"schedule_routine", "list_routines", "test_routine", "approve_routine_script",
			"set_routine_script", "update_routine"}, true
	case n == 1 && is(0, "scripts") && get:
		return []string{"list_scripts", "save_script", "schedule_routine", "set_routine_script"}, true
	case n == 1 && is(0, "scheduled-messages") && get:
		return []string{"remind_me", "send_later"}, true
	}
	return nil, false
}

// ToolsAllow: an agent with these tools may make this request (after Allows).
func ToolsAllow(tools []string, method, rest string) bool {
	needed, ok := routeNeed(method, rest)
	if !ok {
		return false
	}
	if needed == nil {
		return true
	}
	for _, tool := range needed {
		if slices.Contains(tools, tool) {
			return true
		}
	}
	return false
}

// DriveToolAllowed: an agent with these tools may run this tool of /agent-tools/drive.
func DriveToolAllowed(tools []string, serverTool string) bool {
	var needed []string
	switch serverTool {
	case "drive_upload_text":
		needed = []string{"drive_save_text"}
	case "drive_fetch":
		needed = []string{"work_from_drive", "view_image", "send_chat_files"}
	case "drive_upload_begin", "drive_upload_complete", "drive_upload_cancel":
		needed = []string{"work_to_drive"}
	default:
		return slices.Contains(tools, serverTool)
	}
	for _, tool := range needed {
		if slices.Contains(tools, tool) {
			return true
		}
	}
	return false
}

// errInvalid is a 422 validation_failed with a fixed detail.
type errInvalid string

func (e errInvalid) Error() string { return string(e) }

// CheckedTools is the known tool names, each once, in the catalog's order. Writing memory needs its summaries.
func CheckedTools(raw []string) ([]string, error) {
	known := func(name string) bool {
		return slices.ContainsFunc(ToolCatalog, func(entry ToolEntry) bool { return entry.Name == name })
	}
	for _, name := range raw {
		if !known(name) {
			return nil, errInvalid("One of the tools is not a tool of the agent.")
		}
	}
	out := []string{}
	for _, entry := range ToolCatalog {
		if slices.Contains(raw, entry.Name) || entry.Name == "memory_summarize" && slices.Contains(raw, "memory_note") {
			out = append(out, entry.Name)
		}
	}
	return out, nil
}

// LiveAgent is a custom agent that is not deleted.
type LiveAgent struct {
	ProfileID   id.ID
	UserID      id.ID
	AllChannels bool
}

// liveAgent is the live custom agent with this bot user in this workspace; nil when none.
func liveAgent(ctx context.Context, q db.Querier, workspaceID, userID id.ID) (*LiveAgent, error) {
	var (
		profileID   id.ID
		allChannels db.Flag
	)
	err := q.QueryRowContext(ctx, "SELECT id, all_channels FROM agent_profiles WHERE workspace_id = $1 "+
		"AND user_id = $2 AND deleted_at IS NULL", workspaceID, userID).Scan(&profileID, &allChannels)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &LiveAgent{ProfileID: profileID, UserID: userID, AllChannels: bool(allChannels)}, nil
}

// scanIDs is the ids of a one-column query; values that do not parse are skipped.
func scanIDs(ctx context.Context, q db.Querier, query string, args ...any) ([]id.ID, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []id.ID
	for rows.Next() {
		var text sql.NullString
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		if parsed, err := id.Parse(text.String); err == nil {
			out = append(out, parsed)
		}
	}
	return out, rows.Err()
}

// workspaceAgentUsers is every bot user of a custom agent of the workspace, deleted ones too.
func workspaceAgentUsers(ctx context.Context, q db.Querier, workspaceID id.ID) ([]id.ID, error) {
	return scanIDs(ctx, q, "SELECT user_id FROM agent_profiles WHERE workspace_id = $1 ORDER BY created_at", workspaceID)
}

// usableAgents is the bot users of the workspace's live custom agents that userID may use.
func usableAgents(ctx context.Context, q db.Querier, workspaceID, userID id.ID) ([]id.ID, error) {
	return scanIDs(ctx, q, "SELECT p.user_id FROM agent_profiles p WHERE p.workspace_id = $1 AND p.deleted_at IS NULL "+
		"AND (p.selected_users_only = 0 OR EXISTS (SELECT 1 FROM agent_profile_users a "+
		"WHERE a.agent_id = p.id AND a.user_id = $2)) ORDER BY p.created_at", workspaceID, userID)
}

// MayUse: userID may use the agent with the bot user agent (DM it, mention it, assign it a task, start it).
// Everyone may, unless its card lists only selected people. True for the default agent and for a person.
func MayUse(ctx context.Context, q db.Querier, agent, userID id.ID) (bool, error) {
	// A bot user that opens a DM for its driver (send_direct_message) may what the driver may.
	userID = Viewer(ctx, userID)
	var refused db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_profiles p WHERE p.user_id = $1 "+
		"AND p.selected_users_only = 1 AND NOT EXISTS (SELECT 1 FROM agent_profile_users a "+
		"WHERE a.agent_id = p.id AND a.user_id = $2))", agent, userID).Scan(&refused)
	return !bool(refused), err
}

// UnusableAgentSQL is the SQL condition that the user in userColumn is the bot user of an agent that viewer may
// not use. viewer is a parsed UUID, so it is safe as a literal.
func UnusableAgentSQL(userColumn string, viewer id.ID) string {
	return "EXISTS (SELECT 1 FROM agent_profiles uap WHERE uap.user_id = " + userColumn +
		" AND uap.selected_users_only = 1 AND NOT EXISTS (SELECT 1 FROM agent_profile_users uau " +
		"WHERE uau.agent_id = uap.id AND uau.user_id = '" + viewer.String() + "'))"
}

// allowedIn: the agent may be used in this conversation: a DM it is in, every channel, or a channel of its list.
func allowedIn(ctx context.Context, q db.Querier, agent *LiveAgent, conversationID id.ID) (bool, error) {
	var kind string
	err := q.QueryRowContext(ctx, "SELECT kind FROM chat_conversations WHERE id = $1", conversationID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if kind == "dm" || agent.AllChannels {
		return true, nil
	}
	var listed db.Flag
	err = q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_profile_channels WHERE agent_id = $1 "+
		"AND conversation_id = $2)", agent.ProfileID, conversationID).Scan(&listed)
	return bool(listed), err
}

// channelNames is the names of the channels where the agent works, for its refusal message.
func channelNames(ctx context.Context, q db.Querier, agent *LiveAgent) ([]string, error) {
	rows, err := q.QueryContext(ctx, "SELECT c.name FROM agent_profile_channels a JOIN chat_conversations c "+
		"ON c.id = a.conversation_id WHERE a.agent_id = $1 AND c.archived_at IS NULL ORDER BY c.name", agent.ProfileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name sql.NullString
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name.String)
	}
	return names, rows.Err()
}

// externalDmsAllowed is an external agent's "DMs allowed" switch; nil when the agent is not external.
func externalDmsAllowed(ctx context.Context, q db.Querier, agent id.ID) (*bool, error) {
	var allowed db.Flag
	err := q.QueryRowContext(ctx, "SELECT allow_dms FROM agent_profiles WHERE user_id = $1 AND kind = 'external'",
		agent).Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	value := bool(allowed)
	return &value, nil
}

// decodeTools reads a stored tools list (JSON); nil when it does not parse.
func decodeTools(raw sql.NullString) []string {
	var tools []string
	if !raw.Valid || json.Unmarshal([]byte(raw.String), &tools) != nil {
		return nil
	}
	return tools
}

// CardOwner tells whether authorID is an agent's bot user in the workspace: the default agent (custom nil) or a live
// custom agent (custom set). Chat asks it for a click on a card (chat.AgentCardOwner).
func CardOwner(ctx context.Context, q db.Querier, workspaceID, authorID id.ID) (bool, *id.ID, error) {
	donna, err := BotUserID(ctx, q)
	if err != nil {
		return false, nil, err
	}
	if donna != nil && *donna == authorID {
		return true, nil, nil
	}
	live, err := liveAgent(ctx, q, workspaceID, authorID)
	if err != nil || live == nil {
		return false, nil, err
	}
	return true, &live.UserID, nil
}

// LiveAgentOf is the live custom agent with this bot user in this workspace; nil when none.
func LiveAgentOf(ctx context.Context, q db.Querier, workspaceID, userID id.ID) (*LiveAgent, error) {
	return liveAgent(ctx, q, workspaceID, userID)
}

// AllowedIn reports whether the agent may be used in this conversation.
func AllowedIn(ctx context.Context, q db.Querier, agent *LiveAgent, conversationID id.ID) (bool, error) {
	return allowedIn(ctx, q, agent, conversationID)
}
