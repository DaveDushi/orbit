package agent

// The operations that orbit_api may call (api_call.go): the documented operations of the OpenAPI contract
// (packages/api/src/generated/openapi.json, embedded as api.OpenAPI) of one workspace, and a few of the driver's own
// account settings. Each operation has a kind:
//
//   - read: runs without a question (GET, and a few POST queries).
//   - write: asks the driver (ask_all), and offers "Always allow" for that operation (rule orbit:api:<operationId>).
//   - risky: asks also in risky_only mode; the driver may still "Always allow (risky)" it (deletes, trash, access,
//     settings, money, sending out, bulk).
//   - denied: never callable by an agent (accounts and sign-in, tokens and secrets in clear, the agent's own settings,
//     approvals, chat as the driver, the workspace's danger zone, file transfers). The reason is the answer.
//
// Undocumented routes (agent settings, approvals, internal routes) are not in the contract, so no operation names
// them. Private areas (mail, notifications, the driver's account) run only in a DM of the driver and the agent alone,
// as the mail tools: a team thread's transcript is shared. The full lists with their reasons: .ai/agent-parity.md.

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"

	api "github.com/coollabsio/orbit/packages/api"
)

// The kinds of an operation.
const (
	APIRead   = "read"
	APIWrite  = "write"
	APIRisky  = "risky"
	APIDenied = "denied"
)

// workspacePrefix starts every workspace operation's path.
const workspacePrefix = "/api/v1/workspaces/{workspace_id}"

// APIParam is one path or query parameter of an operation.
type APIParam struct {
	Name     string `json:"name"`
	Required bool   `json:"required,omitempty"`
	Type     string `json:"type,omitempty"`
	About    string `json:"description,omitempty"`
}

// APIOperation is one operation of the contract, as orbit_api sees it.
type APIOperation struct {
	ID      string
	Method  string
	Path    string
	Summary string
	Tag     string
	// PathParams are the path's parameters, without workspace_id.
	PathParams []APIParam
	Query      []APIParam
	// Body is the JSON body's schema ($refs resolved a few levels deep); nil without a JSON body.
	Body         any
	BodyRequired bool
	// Workspace: the path starts with workspacePrefix.
	Workspace bool
	Kind      string
	// Reason is why it is risky or denied.
	Reason string
	// Private: only in a DM of the driver and the agent alone.
	Private bool
	// binaryIn, binaryOut: it sends or answers something other than JSON.
	binaryIn, binaryOut bool
}

// personalOperations are the driver's own account settings that orbit_api may call (private).
var personalOperations = []string{"me", "update_me", "get_notification_preferences", "put_notification_preferences",
	"get_shortcuts", "put_shortcuts", "put_status", "list_workspaces"}

// readPosts are POST operations that only read.
var readPosts = []string{"query_tasks", "query_database", "query_database_rows", "preview_database_formula",
	"resolve_page_drive_files", "preview_personal_mailboxes", "check_mail_draft", "preview_mail_workspace_signature"}

// The reasons of a denied operation, as the agent reads them.
const (
	denyAccount   = "Accounts, sign-in, sessions, passwords, two-factor, passkeys, instance administration and public endpoints are for people only."
	denyDanger    = "The workspace's danger zone (delete, restore from a backup, transfer ownership) is for people only."
	denySecret    = "It creates or shows a token, secret or credential in clear: people do it in the app."
	denyChat      = "The agent never posts, edits, forwards, pins or clicks cards as the driver: a message or a click as the driver could approve its own action. Use post_in_channel, send_direct_message and pin_message, which act as the agent."
	denyFiles     = "File uploads and downloads do not go through orbit_api: use the Drive, Docs and chat file tools."
	denyAgent     = "The agent's own settings, tools, approvals and memory are for people only."
	denyGitHubKey = "A person's own GitHub connection and the workspace's GitHub app are for people only."
	denyVisits    = "Recent items are what the person opened in the app: the agent does not record visits."
	denyHuddle    = "A huddle is a live call between people: an agent cannot join one or act in it."
	denyDraft     = "A person's rough notes of a huddle are private to them."
	denyTips      = "A person's private tips of a huddle are for them only."
	denyDecide    = "A person accepts or rejects an agent's suggested edit in their own editor."
)

// deniedOperations are workspace operations no agent may call, with their reason.
var deniedOperations = map[string]string{
	"delete_workspace": denyDanger, "restore_workspace": denyDanger, "transfer_ownership": denyDanger,
	"list_api_tokens": denySecret, "create_api_token": denySecret, "revoke_api_token": denySecret,
	"create_chat_webhook": denySecret, "rotate_chat_webhook": denySecret, "get_chat_webhook_signing_secret": denySecret,
	"rotate_chat_webhook_signing_secret": denySecret, "create_webhook": denySecret, "rotate_webhook_secret": denySecret,
	"get_support_mailbox": denySecret, "create_support_mailbox": denySecret, "update_support_mailbox": denySecret,
	"rotate_support_mailbox": denySecret, "test_support_mailbox": denySecret, "delete_support_mailbox": denySecret,
	"create_mail_view_url": denySecret,
	"send_chat_message":    denyChat, "edit_chat_message": denyChat, "forward_chat_message": denyChat,
	"pin_chat_message": denyChat, "click_chat_action": denyChat,
	"create_drive_downloads": denyFiles, "start_drive_upload": denyFiles, "sign_drive_upload_parts": denyFiles,
	"complete_drive_upload": denyFiles, "cancel_drive_upload": denyFiles, "begin_drive_media": denyFiles,
	"complete_drive_media": denyFiles, "get_drive_download": denyFiles,
	"github_workspace_settings": denyGitHubKey, "save_github_app_client": denyGitHubKey,
	"start_github_manifest": denyGitHubKey, "github_connection": denyGitHubKey, "start_github_connection": denyGitHubKey,
	"delete_github_connection": denyGitHubKey, "finish_github_connection": denyGitHubKey,
	"record_visit":     denyVisits,
	"join_chat_huddle": denyHuddle, "publish_chat_huddle_tracks": denyHuddle, "unpublish_chat_huddle_tracks": denyHuddle,
	"subscribe_chat_huddle_tracks": denyHuddle, "renegotiate_chat_huddle": denyHuddle, "restart_chat_huddle": denyHuddle,
	"unsubscribe_chat_huddle_tracks": denyHuddle, "set_chat_huddle_state": denyHuddle, "heartbeat_chat_huddle": denyHuddle,
	"leave_chat_huddle": denyHuddle, "join_chat_huddle_by_id": denyHuddle, "invite_to_chat_huddle": denyHuddle,
	"decline_chat_huddle": denyHuddle, "ring_chat_huddle": denyHuddle, "start_chat_huddle_notes": denyHuddle, "stop_chat_huddle_notes": denyHuddle,
	"add_chat_huddle_notes_audio": denyHuddle, "add_chat_huddle_notes_segments": denyHuddle,
	"start_chat_huddle_voice": denyHuddle, "stop_chat_huddle_voice": denyHuddle, "set_chat_huddle_voice_quiet": denyHuddle, "list_chat_huddle_voice_tips": denyTips,
	"get_chat_huddle_notes_draft": denyDraft, "save_chat_huddle_notes_draft": denyDraft,
	"accept_page_thread_suggestion": denyDecide, "reject_page_thread_suggestion": denyDecide,
}

// deniedSegments are first path segments (after the workspace) that no agent reaches.
var deniedSegments = []string{"agent", "agents", "agent-integrations", "agent-skills", "agent-memory", "agent-tools",
	"agent-followups", "agent-heartbeats", "agent-heartbeat-defaults", "agent-team-pa", "agent-work-days", "bots",
	"api-tokens", "apps", "workspace-apps", "mcp-apps", "live", "connectors"}

// privateSegments are first path segments of the driver's private areas.
var privateSegments = []string{"mail", "notifications"}

// privateOperations are other operations whose answer can show a private area: the search over everything and
// the recent items list the driver's mail.
var privateOperations = []string{"list_search_results", "list_recent_items"}

// riskyBySegment: a write under these first path segments is risky, for this reason.
var riskyBySegment = map[string]string{
	"members": RiskAccess, "invitations": RiskAccess, "roles": RiskAccess, "project-grants": RiskAccess,
	"billing": RiskMoney, "exports": RiskSends, "imports": RiskBulk, "webhooks": RiskSends, "storage": RiskAccess,
	"logo": RiskAccess, "github": RiskSends,
}

// riskyOperations are other risky writes.
var riskyOperations = map[string]string{
	"rename_workspace": RiskAccess, "set_task_properties": RiskAccess, "save_huddle_notes_settings": RiskDeletes, "save_huddle_voice_settings": RiskAccess, "add_chat_members": RiskAccess,
	"remove_chat_member": RiskAccess, "add_project_member": RiskAccess, "remove_project_member": RiskAccess,
	"create_drive_share": RiskSends, "set_mailbox_status": RiskAccess, "add_mailbox_member": RiskAccess,
	"save_github_project_connection": RiskAccess, "update_chat_webhook": RiskSends,
	"set_chat_webhook_interactivity": RiskSends, "set_chat_webhook_read": RiskSends,
	"send_mail_draft": RiskSends, "create_support_reply": RiskSends, "retry_support_message": RiskSends,
	"retry_mail_recipient": RiskSends, "retry_mail_receipt": RiskSends, "test_workspace_mail_send_route": RiskSends,
	"add_mail_my_address": RiskSends, "verify_mail_my_address": RiskSends, "put_mailbox_vacation": RiskSends,
	"bulk_tasks": RiskBulk, "update_mail_threads": RiskBulk, "create_personal_mailboxes": RiskBulk,
	"import_database_csv": RiskBulk, "create_database_from_csv": RiskBulk, "move_unfinished_cycle_tasks": RiskBulk,
	"create_mailbox": RiskAccess, "update_mailbox": RiskAccess, "add_mailbox_alias": RiskAccess,
	"update_mailbox_address": RiskAccess, "set_mail_sender_pref": RiskAccess, "set_mail_trusted_sender": RiskAccess,
	"add_mail_suppression": RiskSends, "set_member_suspension": RiskAccess, "update_teamspace": RiskAccess,
	"move_teamspace": RiskAccess, "create_teamspace": RiskAccess, "press_database_button": RiskSends,
}

// plainWrites are writes the segment rules would make risky that only change text people see (signatures): the
// driver may "Always allow" them.
var plainWrites = []string{"put_mailbox_signature"}

// riskyMailAdmin are mail segments (second level) whose writes are workspace mail settings.
var riskyMailAdmin = []string{"domains", "providers", "send-routes", "suppressions", "mailboxes"}

// riskyWordsInID make an operation risky when its id has one of them as a word.
var riskyWordsInID = []struct {
	reason string
	words  []string
}{
	{RiskDeletes, []string{"delete", "purge", "trash", "archive", "empty", "remove", "revoke", "cancel"}},
	{RiskAccess, []string{"role", "grant", "suspension", "lock"}},
}

// riskyBodyKeys in a write's body make it an access change (a channel or page made public, a role).
var riskyBodyKeys = []string{"role", "kind", "private", "visibility", "permissions", "custom_role_id", "is_admin"}

// classify sets the operation's kind, reason and Private flag.
func (op *APIOperation) classify() {
	op.Kind, op.Reason = APIWrite, ""
	if op.Method == "GET" || slices.Contains(readPosts, op.ID) {
		op.Kind = APIRead
	}
	if !op.Workspace {
		if !slices.Contains(personalOperations, op.ID) {
			op.Kind, op.Reason = APIDenied, denyAccount
			return
		}
		op.Private = true
		return
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(op.Path, workspacePrefix), "/")
	parts := strings.Split(rest, "/")
	segment := parts[0]
	if reason, ok := deniedOperations[op.ID]; ok {
		op.Kind, op.Reason = APIDenied, reason
		return
	}
	if slices.Contains(deniedSegments, segment) {
		op.Kind, op.Reason = APIDenied, denyAgent
		if segment == "api-tokens" {
			op.Reason = denySecret
		}
		return
	}
	if op.binary() {
		op.Kind, op.Reason = APIDenied, denyFiles
		return
	}
	op.Private = slices.Contains(privateSegments, segment) || slices.Contains(privateOperations, op.ID)
	if op.Kind == APIRead {
		return
	}
	switch {
	case slices.Contains(plainWrites, op.ID):
	case op.Method == "DELETE":
		op.Reason = RiskDeletes
	case riskyOperations[op.ID] != "":
		op.Reason = riskyOperations[op.ID]
	case riskyBySegment[segment] != "":
		op.Reason = riskyBySegment[segment]
	case segment == "mail" && len(parts) > 1 && slices.Contains(riskyMailAdmin, parts[1]):
		op.Reason = RiskAccess
	case len(parts) > 2 && parts[2] == "webhooks":
		op.Reason = RiskSends
	default:
		words := strings.Split(op.ID, "_")
		for _, group := range riskyWordsInID {
			if slices.ContainsFunc(words, func(word string) bool { return slices.Contains(group.words, word) }) {
				op.Reason = group.reason
				break
			}
		}
	}
	if op.Reason != "" {
		op.Kind = APIRisky
	}
}

// binary: the operation sends or answers something other than JSON (an upload, a download, an image).
func (op *APIOperation) binary() bool { return op.binaryIn || op.binaryOut }

// CallRisk is why one call of a write is risky: the operation's own reason, an access change in its body, or a bulk
// change; "" when it is not.
func (op *APIOperation) CallRisk(body any) string {
	if op.Kind == APIRisky {
		return op.Reason
	}
	if op.Kind != APIWrite {
		return ""
	}
	if object, ok := body.(map[string]any); ok {
		for _, key := range riskyBodyKeys {
			if _, found := object[key]; found {
				return RiskAccess
			}
		}
	}
	if body != nil && largestList(body) > BulkItems {
		return RiskBulk
	}
	return ""
}

// apiCatalog is the contract's operations by id, read once.
type apiCatalog struct {
	byID map[string]*APIOperation
	all  []*APIOperation
}

var (
	catalogOnce  sync.Once
	catalogValue *apiCatalog
)

// APICatalog is the contract's operations that orbit_api knows (every documented one, denied ones too).
func APICatalog() *apiCatalog {
	catalogOnce.Do(func() { catalogValue = loadCatalog(api.OpenAPI) })
	return catalogValue
}

// Operation is the operation with this id; nil when the contract has none.
func (c *apiCatalog) Operation(id string) *APIOperation { return c.byID[id] }

// Operations is every operation, in path order.
func (c *apiCatalog) Operations() []*APIOperation { return c.all }

type openAPIDocument struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas map[string]any `json:"schemas"`
	} `json:"components"`
}

type openAPIOperation struct {
	OperationID string   `json:"operationId"`
	Summary     string   `json:"summary"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Parameters  []struct {
		Name        string         `json:"name"`
		In          string         `json:"in"`
		Required    bool           `json:"required"`
		Description string         `json:"description"`
		Schema      map[string]any `json:"schema"`
	} `json:"parameters"`
	RequestBody *struct {
		Required bool                      `json:"required"`
		Content  map[string]map[string]any `json:"content"`
	} `json:"requestBody"`
	Responses map[string]struct {
		Content map[string]any `json:"content"`
	} `json:"responses"`
}

func loadCatalog(document []byte) *apiCatalog {
	var doc openAPIDocument
	if err := json.Unmarshal(document, &doc); err != nil {
		panic("agent: the embedded OpenAPI contract does not parse: " + err.Error())
	}
	catalog := &apiCatalog{byID: map[string]*APIOperation{}}
	paths := make([]string, 0, len(doc.Paths))
	for path := range doc.Paths {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		for _, method := range []string{"get", "post", "put", "patch", "delete"} {
			raw, ok := doc.Paths[path][method]
			if !ok {
				continue
			}
			var source openAPIOperation
			if json.Unmarshal(raw, &source) != nil || source.OperationID == "" {
				continue
			}
			op := &APIOperation{ID: source.OperationID, Method: strings.ToUpper(method), Path: path,
				Summary:   firstLine(source.Summary, source.Description, source.OperationID),
				Workspace: path == workspacePrefix || strings.HasPrefix(path, workspacePrefix+"/")}
			if len(source.Tags) > 0 {
				op.Tag = source.Tags[0]
			}
			for _, param := range source.Parameters {
				entry := APIParam{Name: param.Name, Required: param.Required, About: param.Description}
				if kind, ok := param.Schema["type"].(string); ok {
					entry.Type = kind
				}
				switch {
				case param.In == "path" && param.Name != "workspace_id":
					op.PathParams = append(op.PathParams, entry)
				case param.In == "query":
					op.Query = append(op.Query, entry)
				}
			}
			if source.RequestBody != nil {
				for contentType, content := range source.RequestBody.Content {
					if contentType == "application/json" {
						op.Body = resolveSchema(content["schema"], doc.Components.Schemas, 0)
						op.BodyRequired = source.RequestBody.Required
					} else {
						op.binaryIn = true
					}
				}
			}
			for code, response := range source.Responses {
				if !strings.HasPrefix(code, "2") {
					continue
				}
				for contentType := range response.Content {
					if contentType != "application/json" {
						op.binaryOut = true
					}
				}
			}
			op.classify()
			catalog.byID[op.ID] = op
			catalog.all = append(catalog.all, op)
		}
	}
	return catalog
}

// firstLine is the first non-empty text's first line; an operation id becomes words ("update_task" → "Update task").
func firstLine(texts ...string) string {
	for i, text := range texts {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if i == len(texts)-1 {
			text = strings.ReplaceAll(text, "_", " ")
			return strings.ToUpper(text[:1]) + text[1:]
		}
		line, _, _ := strings.Cut(text, "\n")
		return line
	}
	return ""
}

// resolveSchema is schema with its $refs replaced by the components they name, up to 4 levels deep (deeper ones stay
// as {"$ref": name}); descriptions longer than 160 characters are cut.
func resolveSchema(schema any, components map[string]any, depth int) any {
	switch value := schema.(type) {
	case map[string]any:
		if ref, ok := value["$ref"].(string); ok {
			name := strings.TrimPrefix(ref, "#/components/schemas/")
			if depth >= 4 {
				return map[string]any{"$ref": name}
			}
			return resolveSchema(components[name], components, depth+1)
		}
		out := make(map[string]any, len(value))
		for key, item := range value {
			if key == "description" {
				if text, ok := item.(string); ok && len(text) > 160 {
					item = text[:157] + "..."
				}
			}
			out[key] = resolveSchema(item, components, depth)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = resolveSchema(item, components, depth)
		}
		return out
	}
	return schema
}
