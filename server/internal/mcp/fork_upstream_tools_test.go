package mcp_test

// Fork: upstream's MCP tools that the fork lists since 2026-12-20: mail (mail:read, mail:write; the token's
// creator's mailboxes as in the web app), and the admin tools under the fork's manage scopes (purges, the trash,
// teamspaces, project members), which keep the app's own role checks.

import (
	"context"
	"slices"
	"testing"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mailintake"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/mcp"
	"github.com/coollabsio/orbit/server/internal/oauth"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/search"
	"github.com/coollabsio/orbit/server/internal/testdb"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

// addMember adds a workspace member and returns a token of theirs (the owner makes it, then hands it over).
func (f *fixture) addMember(email string, scopes ...apitokens.Scope) (id.ID, string) {
	f.t.Helper()
	userID := testdb.User(f.t, f.database, email)
	testdb.Member(f.t, f.database, f.workspaceID, userID, "member")
	return userID, f.memberToken(userID, scopes...)
}

func (f *fixture) memberToken(userID id.ID, scopes ...apitokens.Scope) string {
	f.t.Helper()
	issued := f.mustToken(apitokens.Projects{All: true}, scopes...)
	if _, err := f.database.Pool().ExecContext(context.Background(),
		"UPDATE api_tokens SET created_by = $1 WHERE id = $2", userID.String(), issued.ID.String()); err != nil {
		f.t.Fatal(err)
	}
	return issued.Token
}

// withMail seeds the dev mail (dev@ for the owner, member@ for memberID, the shared support@) and mounts /mcp
// with the mail store, as the server does.
func (f *fixture) withMail(memberID id.ID) {
	f.t.Helper()
	ctx := context.Background()
	if _, err := f.database.Pool().ExecContext(ctx, "UPDATE users SET installation_admin = 1 WHERE id = $1",
		f.ownerID.String()); err != nil {
		f.t.Fatal(err)
	}
	uploads := files.NewUploadService(f.database, files.NewLocalBlobStore(f.t.TempDir()),
		files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
	store := mailstore.NewStore(f.database, uploads, [32]byte{9, 9, 9})
	if err := mailintake.SeedMail(ctx, f.database, store, f.workspaceID, f.ownerID, memberID); err != nil {
		f.t.Fatal(err)
	}
	f.router = httpx.NewRouter()
	mcp.Register(f.router, mcp.NewServer(f.tokens, oauth.New(f.database, origin),
		mcp.NewTools(mcp.NewCalls(tokenapi.New(f.database, origin).WithUploads(uploads).WithMail(store).
			WithSearch(search.NewService(f.database, chat.NewStore(f.database), store)))), origin, "test"))
}

func itemList(t *testing.T, result map[string]any) []map[string]any {
	t.Helper()
	list, ok := result["items"].([]any)
	if !ok {
		t.Fatalf("no items: %v", result)
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, item.(map[string]any))
	}
	return out
}

func TestMailToolsFollowTheScopesAndTheMailboxRules(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		memberID, member := f.addMember("member@example.com", apitokens.MailRead, apitokens.MailWrite)
		f.withMail(memberID)
		reader := f.mustToken(apitokens.Projects{}, apitokens.MailRead).Token
		writer := f.mustToken(apitokens.Projects{}, apitokens.MailRead, apitokens.MailWrite).Token
		tasks := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead).Token

		if names := f.toolNames(tasks); slices.Contains(names, "list_mailboxes") {
			t.Error("a tasks:read token lists the mail tools")
		}
		if names := f.toolNames(reader); !slices.Contains(names, "list_mailboxes") || slices.Contains(names, "send_mail_draft") {
			t.Errorf("mail:read lists %v", names)
		}
		if names := f.toolNames(writer); !slices.Contains(names, "send_mail_draft") {
			t.Errorf("mail:write lists %v", names)
		}
		if got := f.call(tasks, "list_mailboxes", map[string]any{}); got.error != "Connection lacks the required permission" {
			t.Errorf("tasks:read reads mail: %+v", got)
		}

		// Each person reads their own mailbox and the shared one, never another person's.
		boxes := itemList(t, f.ok(reader, "list_mailboxes", map[string]any{}))
		if len(boxes) != 2 || boxes[0]["primary_address"] != "dev@orbit.test" || boxes[1]["kind"] != "shared" {
			t.Fatalf("owner mailboxes: %v", boxes)
		}
		memberBoxes := itemList(t, f.ok(member, "list_mailboxes", map[string]any{}))
		if len(memberBoxes) != 2 || memberBoxes[0]["primary_address"] != "member@orbit.test" ||
			memberBoxes[1]["id"] != boxes[1]["id"] {
			t.Fatalf("member mailboxes: %v", memberBoxes)
		}
		threads := itemList(t, f.ok(reader, "list_mail_threads", map[string]any{"mailbox_id": boxes[0]["id"]}))
		if len(threads) == 0 {
			t.Fatal("no threads in dev@")
		}
		f.ok(reader, "get_mail_thread", map[string]any{"thread_id": threads[0]["id"]})
		if got := f.call(member, "get_mail_thread", map[string]any{"thread_id": threads[0]["id"]}); got.refusal != "Resource is not available" {
			t.Errorf("member reads the owner's thread: %+v", got)
		}
		if got := f.call(member, "list_mail_threads", map[string]any{"mailbox_id": boxes[0]["id"]}); got.result != nil &&
			len(itemList(t, got.result)) != 0 {
			t.Errorf("member lists the owner's mailbox: %v", got.result)
		}

		// A draft: mail:write makes and sends it, held for the undo time; nobody else sees or cancels it.
		var address string
		for _, from := range itemList(t, f.ok(writer, "list_mail_from_addresses", map[string]any{})) {
			if from["address"] == "dev@orbit.test" {
				address = from["address_id"].(string)
			}
		}
		if address == "" {
			t.Fatal("dev@ is not a from address of the owner")
		}
		draftArgs := map[string]any{"mode": "new", "from_address_id": address, "to": []string{"member@orbit.test"},
			"subject": "Hello", "body_html": "<p>Hi</p>"}
		if got := f.call(reader, "create_mail_draft", draftArgs); got.error != "Connection lacks the required permission" {
			t.Errorf("mail:read makes a draft: %+v", got)
		}
		draft := f.ok(writer, "create_mail_draft", draftArgs)["draft"].(map[string]any)
		if got := f.call(member, "get_mail_draft", map[string]any{"draft_id": draft["id"]}); got.refusal != "Resource is not available" {
			t.Errorf("member reads the owner's draft: %+v", got)
		}
		if got := f.call(member, "send_mail_draft", map[string]any{"draft_id": draft["id"]}); got.refusal != "Resource is not available" {
			t.Errorf("member sends the owner's draft: %+v", got)
		}
		sent := f.ok(writer, "send_mail_draft", map[string]any{"draft_id": draft["id"]})
		outbound := sent["outbound"].(map[string]any)
		if outbound["status"] != "held" || outbound["scheduled"] != false {
			t.Fatalf("sent: %v", sent)
		}
		if got := f.call(member, "cancel_mail_outbound", map[string]any{"outbound_id": outbound["id"]}); got.refusal != "Resource is not available" {
			t.Errorf("member cancels the owner's send: %+v", got)
		}
		if back := f.ok(writer, "cancel_mail_outbound", map[string]any{"outbound_id": outbound["id"]}); back["id"] != draft["id"] {
			t.Errorf("cancel: %v", back)
		}

		// A service account gets no mail scope.
		if _, err := f.token(apitokens.Projects{All: true}, true, apitokens.TasksRead, apitokens.MailRead); err == nil {
			t.Error("a service account token with mail:read was made")
		}
	})
}

func TestTaskAdminToolsNeedManageAndTheRole(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		owner := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead, apitokens.TasksWrite,
			apitokens.TasksManage).Token
		writer := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead, apitokens.TasksWrite).Token
		memberID, member := f.addMember("member@example.com", apitokens.TasksRead, apitokens.TasksWrite,
			apitokens.TasksManage)
		projectID, _ := f.project(owner, "ADM")

		// Project members: tasks:read lists them, tasks:manage changes them.
		if got := f.call(writer, "add_project_member", map[string]any{"project_id": projectID, "user_id": memberID.String()}); got.error != "Connection lacks the required permission" {
			t.Errorf("tasks:write adds a member: %+v", got)
		}
		f.ok(owner, "add_project_member", map[string]any{"project_id": projectID, "user_id": memberID.String()})
		members := itemList(t, f.ok(writer, "list_project_members", map[string]any{"project_id": projectID}))
		if !slices.ContainsFunc(members, func(m map[string]any) bool { return m["user_id"] == memberID.String() }) {
			t.Errorf("members: %v", members)
		}
		f.ok(owner, "remove_project_member", map[string]any{"project_id": projectID, "user_id": memberID.String()})

		// Purges: tasks:write is refused; tasks:manage of a plain member is refused by the role check.
		var version any
		for _, project := range itemList(t, f.ok(owner, "list_projects", map[string]any{})) {
			if project["id"] == projectID {
				version = project["version"]
			}
		}
		f.ok(owner, "delete_project", map[string]any{"project_id": projectID, "expected_version": version})
		if got := f.call(writer, "purge_project", map[string]any{"project_id": projectID}); got.error != "Connection lacks the required permission" {
			t.Errorf("tasks:write purges: %+v", got)
		}
		if got := f.call(writer, "empty_task_trash", map[string]any{}); got.error != "Connection lacks the required permission" {
			t.Errorf("tasks:write empties the trash: %+v", got)
		}
		if got := f.call(member, "purge_project", map[string]any{"project_id": projectID}); got.result != nil {
			t.Errorf("a member purges a project: %v", got.result)
		}
		if got := f.call(member, "empty_task_trash", map[string]any{}); got.refusal !=
			"Only workspace owners and administrators, or members whose custom role allows it, may empty the trash" {
			t.Errorf("a member empties the trash: %+v", got)
		}
		if got := f.ok(owner, "purge_project", map[string]any{"project_id": projectID}); got["deleted"] != true {
			t.Errorf("purge: %v", got)
		}
		f.ok(owner, "empty_task_trash", map[string]any{})
	})
}

func TestDocAdminToolsNeedManageAndTheRole(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		owner := f.mustToken(apitokens.Projects{}, apitokens.DocsRead, apitokens.DocsWrite, apitokens.DocsManage).Token
		writer := f.mustToken(apitokens.Projects{}, apitokens.DocsRead, apitokens.DocsWrite).Token
		_, member := f.addMember("member@example.com", apitokens.DocsRead, apitokens.DocsWrite, apitokens.DocsManage)

		// Teamspaces need docs:manage; deleting one needs a role that may.
		if got := f.call(writer, "create_teamspace", map[string]any{"name": "Ops"}); got.error != "Connection lacks the required permission" {
			t.Errorf("docs:write creates a teamspace: %+v", got)
		}
		space := f.ok(owner, "create_teamspace", map[string]any{"name": "Ops"})
		renamed := f.ok(owner, "update_teamspace", map[string]any{"teamspace_id": space["id"],
			"expected_version": space["version"], "name": "Operations"})
		if renamed["name"] != "Operations" {
			t.Errorf("rename: %v", renamed)
		}
		if got := f.call(member, "delete_teamspace", map[string]any{"teamspace_id": space["id"],
			"expected_version": renamed["version"]}); got.result != nil {
			t.Errorf("a member deletes a teamspace: %v", got.result)
		}
		f.ok(owner, "delete_teamspace", map[string]any{"teamspace_id": space["id"], "expected_version": renamed["version"]})

		// A doc with a sub-doc: descendants for docs:read; a purge from the trash for docs:manage and the role.
		parent := f.ok(writer, "create_doc", map[string]any{"title": "Parent"})
		f.ok(writer, "create_doc", map[string]any{"title": "Child", "parent_id": parent["id"]})
		if descendants := itemList(t, f.ok(writer, "list_doc_descendants", map[string]any{"page_id": parent["id"]})); len(descendants) != 1 {
			t.Errorf("descendants: %v", descendants)
		}
		f.ok(owner, "delete_doc", map[string]any{"page_id": parent["id"], "expected_version": parent["version"]})
		var version any
		for _, item := range itemList(t, f.ok(owner, "list_doc_trash", map[string]any{})) {
			if item["id"] == parent["id"] {
				version = item["version"]
			}
		}
		if version == nil {
			t.Fatal("the doc is not in the trash")
		}
		purge := map[string]any{"page_id": parent["id"], "expected_version": version}
		if got := f.call(writer, "purge_doc", purge); got.error != "Connection lacks the required permission" {
			t.Errorf("docs:write purges: %+v", got)
		}
		if got := f.call(member, "purge_doc", purge); got.result != nil {
			t.Errorf("a member purges a teamspace doc: %v", got.result)
		}
		if got := f.ok(owner, "purge_doc", purge); got["deleted"] != true {
			t.Errorf("purge: %v", got)
		}
	})
}
