package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// stubAgents stands for agent/external in the listing tests.
type stubAgents struct{ AgentTools }

func names(list []json.RawMessage) []string {
	out := make([]string, 0, len(list))
	for _, raw := range list {
		var head struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(raw, &head)
		out = append(out, head.Name)
	}
	return out
}

// The scope matrix: a tool is listed for a scope that allows it (write includes read), never a manage tool for
// a write scope, and get_me for all.
func TestToolsFollowTheScopeMatrix(t *testing.T) {
	tools := &Tools{calls: &calls{}}
	cases := []struct {
		scopes        []apitokens.Scope
		want, without []string
	}{
		{[]apitokens.Scope{apitokens.TasksRead}, []string{"get_me", "list_tasks", "get_task"},
			[]string{"create_task", "delete_task", "list_docs", "drive_list"}},
		{[]apitokens.Scope{apitokens.TasksWrite}, []string{"list_tasks", "create_task", "delete_task",
			"list_project_members"}, []string{"delete_project", "delete_comment", "list_docs", "purge_project",
			"empty_task_trash", "add_project_member", "remove_project_member"}},
		{[]apitokens.Scope{apitokens.TasksManage}, []string{"get_me", "delete_project", "delete_comment", "purge_project",
			"empty_task_trash", "add_project_member", "remove_project_member"}, []string{"list_tasks", "create_task"}},
		{[]apitokens.Scope{apitokens.DocsRead}, []string{"list_doc_descendants", "preview_database_formula"},
			[]string{"move_database_row", "create_database_template"}},
		{[]apitokens.Scope{apitokens.DocsWrite}, []string{"list_docs", "create_doc", "update_doc", "move_database_row",
			"create_database_template", "update_database_template"}, []string{"delete_doc", "move_doc", "list_tasks",
			"purge_doc", "empty_doc_trash", "create_teamspace", "update_teamspace", "move_teamspace", "delete_teamspace",
			"delete_database_template"}},
		{[]apitokens.Scope{apitokens.DocsManage}, []string{"delete_doc", "move_doc", "set_doc_lock", "purge_doc",
			"empty_doc_trash", "create_teamspace", "update_teamspace", "move_teamspace", "delete_teamspace",
			"delete_database_template"}, []string{"list_docs"}},
		{[]apitokens.Scope{apitokens.MailRead}, []string{"search", "list_mailboxes", "get_mail_thread", "search_mail",
			"list_mail_drafts", "check_mail_draft"}, []string{"create_mail_draft", "send_mail_draft", "list_tasks"}},
		{[]apitokens.Scope{apitokens.MailWrite}, []string{"list_mailboxes", "create_mail_draft", "send_mail_draft",
			"cancel_mail_outbound", "update_mail_threads", "set_mail_vacation"}, []string{"list_tasks", "list_docs"}},
		{[]apitokens.Scope{apitokens.ChatRead}, []string{"list_conversations", "search_messages"},
			[]string{"wait_for_messages", "send_message"}},
		{[]apitokens.Scope{apitokens.DriveRead}, []string{"drive_list", "drive_read", "drive_download"},
			[]string{"drive_trash", "drive_upload_start", "drive_upload_parts", "drive_upload_complete"}},
		{[]apitokens.Scope{apitokens.DriveWrite}, []string{"drive_create_folder", "drive_trash", "drive_upload_start",
			"drive_upload_parts", "drive_upload_complete"}, []string{"drive_list"}},
		{[]apitokens.Scope{apitokens.WebhooksManage}, []string{"get_me"}, []string{"list_tasks"}},
	}
	for _, c := range cases {
		listed := names(tools.ListTools([]*apitokens.Principal{{Scopes: c.scopes}}))
		for _, name := range c.want {
			if !slices.Contains(listed, name) {
				t.Errorf("%v: %s is not listed", c.scopes, name)
			}
		}
		for _, name := range c.without {
			if slices.Contains(listed, name) {
				t.Errorf("%v: %s is listed", c.scopes, name)
			}
		}
		mail := slices.Contains(c.scopes, apitokens.MailRead) || slices.Contains(c.scopes, apitokens.MailWrite)
		if !mail && slices.ContainsFunc(listed, func(name string) bool { return strings.Contains(name, "mail") }) {
			t.Errorf("%v: a mail tool is listed", c.scopes)
		}
	}
	all := names(tools.ListTools([]*apitokens.Principal{{Scopes: apitokens.AllScopes[:]}}))
	if len(all) != 191 {
		t.Errorf("all scopes list %d tools, want the fork's 191 (with search and upstream's mail tools)", len(all))
	}
}

// An agent's card lists only the shared tools it may use, then its own tools by chat:read and chat:write.
func TestAnAgentCardListsItsTools(t *testing.T) {
	tools := &Tools{calls: &calls{agents: stubAgents{}}}
	every := []apitokens.Scope{apitokens.TasksRead, apitokens.TasksWrite, apitokens.DocsRead, apitokens.DocsWrite,
		apitokens.ChatRead, apitokens.MailRead, apitokens.MailWrite, apitokens.DriveRead, apitokens.DriveWrite}
	agent := func(scopes []apitokens.Scope, chatWrite bool) []string {
		return names(tools.ListTools([]*apitokens.Principal{{Scopes: scopes,
			Agent: &apitokens.AgentLimits{ProfileID: id.New(), UserID: id.New(), ChatWrite: chatWrite}}}))
	}
	full := agent(every, true)
	for _, name := range full {
		if !agentAllowed(name) && !isAgentTool(name) {
			t.Errorf("%s is listed for an agent", name)
		}
	}
	// No mail and none of the upstream admin tools, whatever the card's scopes.
	for _, name := range []string{"delete_task", "create_project", "drive_trash", "list_views", "list_mailboxes",
		"send_mail_draft", "purge_doc", "create_teamspace", "add_project_member", "list_doc_descendants"} {
		if slices.Contains(full, name) {
			t.Errorf("%s is listed for an agent", name)
		}
	}
	if got := full[len(full)-5:]; !slices.Equal(got, []string{"wait_for_messages", "get_message_file", "send_message",
		"upload_file", "set_status"}) {
		t.Errorf("agent tools last, in the contract's order: %v", got)
	}
	// The powers: each tool only with its scope on the card, after the agent's own tools.
	if slices.Contains(full, "mail") || slices.Contains(full, "browser") || slices.Contains(full, "routines") {
		t.Errorf("a power without its scope: %v", full)
	}
	powered := names(tools.ListTools([]*apitokens.Principal{{Scopes: every, Agent: &apitokens.AgentLimits{
		ProfileID: id.New(), UserID: id.New(), ChatWrite: true, Powers: []string{"mail:read", "browser"}}}}))
	if got := powered[len(powered)-2:]; !slices.Equal(got, []string{"mail", "browser"}) {
		t.Errorf("powers mail:read and browser: %v", got)
	}
	// Drive: a card with drive:read downloads whole files; only drive:write uploads them.
	for _, name := range []string{"drive_download", "drive_upload_start", "drive_upload_parts", "drive_upload_complete"} {
		if !slices.Contains(full, name) {
			t.Errorf("%s is not listed for an agent with Drive", name)
		}
	}
	driveReader := agent([]apitokens.Scope{apitokens.TasksRead, apitokens.DriveRead}, false)
	if !slices.Contains(driveReader, "drive_download") || slices.Contains(driveReader, "drive_upload_start") ||
		slices.Contains(driveReader, "drive_upload_complete") {
		t.Errorf("drive:read card: %v", driveReader)
	}
	reader := agent([]apitokens.Scope{apitokens.TasksRead}, false)
	if !slices.Contains(reader, "wait_for_messages") || slices.Contains(reader, "get_message_file") ||
		slices.Contains(reader, "send_message") || slices.Contains(reader, "list_conversations") {
		t.Errorf("tasks:read card: %v", reader)
	}
	// A person's credential never lists the agent tools.
	if person := names(tools.ListTools([]*apitokens.Principal{{Scopes: every}})); slices.Contains(person, "wait_for_messages") {
		t.Error("a person's token lists wait_for_messages")
	}
}

// mcp::run: 64 KiB for most credentials, 1.5 MiB for one that may upload, 413 above.
func TestBodyLimitsFollowTheCredential(t *testing.T) {
	reader := &apitokens.Principal{Scopes: []apitokens.Scope{apitokens.TasksRead}}
	writer := &apitokens.Principal{Scopes: []apitokens.Scope{apitokens.DocsWrite}}
	service := &apitokens.Principal{Scopes: []apitokens.Scope{apitokens.TasksWrite},
		ServiceAccount: &apitokens.ServiceAccount{}}
	agent := &apitokens.Principal{Scopes: []apitokens.Scope{apitokens.TasksRead},
		Agent: &apitokens.AgentLimits{ChatWrite: true}}
	cases := []struct {
		principal *apitokens.Principal
		length    int64
		ok        bool
	}{
		{reader, smallBodyBytes, true}, {reader, smallBodyBytes + 1, false}, {writer, MaxRequestBodyBytes, true},
		{writer, MaxRequestBodyBytes + 1, false}, {service, smallBodyBytes + 1, false}, {agent, smallBodyBytes + 1, true},
	}
	for i, c := range cases {
		request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/mcp",
			strings.NewReader(strings.Repeat("x", int(c.length))))
		recorder := httptest.NewRecorder()
		release, ok := bodyLimit(recorder, request, []*apitokens.Principal{c.principal})
		if ok != c.ok || (!ok && recorder.Code != http.StatusRequestEntityTooLarge) {
			t.Errorf("case %d: ok %v, status %d", i, ok, recorder.Code)
		}
		if ok {
			release()
		}
	}
}
