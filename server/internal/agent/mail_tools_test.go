package agent_test

// The agent's mail tools over HTTP: only in a DM of the driver and the agent, only the driver's mailboxes, drafts
// after the driver's yes, and no mail route for an agent session.

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestTheAgentReadsOnlyItsDriversMailAndOnlyInTheirDM(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agent_mail_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test",
			Mail: mailstore.NewStore(database, uploads, appKey)})
		agent.Register(router, service)
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		must := func(status int, body map[string]any) func(int, string) map[string]any {
			return func(want int, what string) map[string]any {
				t.Helper()
				if status != want {
					t.Fatalf("%s: %d %v", what, status, body)
				}
				return body
			}
		}
		owner := testdb.User(t, database, "david@example.com")
		workspace := testdb.Workspace(t, database, owner, "Wellrox")
		ann := testdb.User(t, database, "ann@example.com")
		testdb.Member(t, database, workspace, ann, "member")
		ownerToken := testdb.Session(t, database, owner)
		ws := "/api/v1/workspaces/" + workspace.String()

		// Mail: David's and Ann's personal mailboxes, one received thread in each.
		now := timestamp.Now()
		exec("UPDATE instance_settings SET mail_enabled = 1 WHERE id = 1")
		domain := id.New()
		exec("INSERT INTO mail_domains (id, workspace_id, name, status, verify_token, created_at, updated_at) "+
			"VALUES ($1, $2, 'orbit.wellrox.test', 'verified', 'token', $3, $3)", domain, workspace, now)
		mailbox := func(user id.ID, local string) id.ID {
			var membership id.ID
			if err := database.Pool().QueryRowContext(ctx, "SELECT id FROM memberships WHERE workspace_id = $1 AND "+
				"user_id = $2", workspace, user).Scan(&membership); err != nil {
				t.Fatal(err)
			}
			box := id.New()
			exec("INSERT INTO mailboxes (id, workspace_id, kind, name, owner_membership_id, status, created_at, "+
				"updated_at) VALUES ($1, $2, 'personal', $3, $4, 'active', $5, $5)", box, workspace, local, membership, now)
			exec("INSERT INTO mailbox_members (mailbox_id, membership_id, created_at) VALUES ($1, $2, $3)",
				box, membership, now)
			exec("INSERT INTO mail_addresses (id, domain_id, mailbox_id, local_part, kind, created_at) "+
				"VALUES ($1, $2, $3, $4, 'primary', $5)", id.New(), domain, box, local, now)
			return box
		}
		deliver := func(box id.ID, subject, body string) id.ID {
			blob, receipt, thread, message := id.New(), id.New(), id.New(), id.New()
			sha := strings.ReplaceAll(id.New().String()+id.New().String(), "-", "")
			exec("INSERT INTO attachment_blobs (id, workspace_id, sha256, byte_size, storage_key, created_at, "+
				"quarantine_until) VALUES ($1, $2, $3, 10, $4, $5, $5)", blob, workspace, sha, "mail/"+blob.String(), now)
			exec("INSERT INTO mail_receipts (id, workspace_id, source, blob_id, key_version, raw_sha256, size, peer_ip, "+
				"helo, auth, status, received_at, updated_at) VALUES ($1, $2, 'smtp', $3, 1, $4, 10, '127.0.0.1', 'h', "+
				"'{}', 'ingested', $5, $5)", receipt, workspace, blob, sha, now)
			exec("INSERT INTO mail_messages (id, workspace_id, receipt_id, raw_sha256, from_addr, to_addrs, subject, "+
				"body_text, received_at, size, created_at) VALUES ($1, $2, $3, $4, 'carl@sender.test', '[]', $5, $6, $7, "+
				"10, $7)", message, workspace, receipt, sha, subject, body, now)
			exec("INSERT INTO mail_threads (id, workspace_id, mailbox_id, subject, folder, last_message_at, "+
				"message_count, created_at, updated_at) VALUES ($1, $2, $3, $4, 'inbox', $5, 1, $5, $5)",
				thread, workspace, box, subject, now)
			exec("INSERT INTO mail_thread_messages (thread_id, message_id, mailbox_id, raw_sha256, created_at) "+
				"VALUES ($1, $2, $3, $4, $5)", thread, message, box, sha, now)
			return thread
		}
		davidThread := deliver(mailbox(owner, "david"), "Invoice 42", "Please pay invoice 42.")
		annThread := deliver(mailbox(ann, "ann"), "Ann's secret", "Only for Ann.")

		// A running thread of David's in his DM with the agent, and one in a channel, each with its agent session.
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		bot, err := agent.BotUserID(ctx, database.Pool())
		if err != nil || bot == nil {
			t.Fatalf("bot: %v", err)
		}
		dm := must(c.call("POST", ws+"/chat/dms", ownerToken,
			map[string]any{"user_ids": []string{bot.String()}}))(200, "dm")["result"].(map[string]any)["id"].(string)
		channel := must(c.call("POST", ws+"/chat/conversations", ownerToken,
			map[string]any{"name": "Ops", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		thread := func(conversation string) (string, string) {
			root := must(c.call("POST", ws+"/chat/conversations/"+conversation+"/messages", ownerToken,
				map[string]any{"body": "check my mail", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
			must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
				"conversation_id": conversation, "root_message_id": root, "status": "running", "driver_user_id": owner,
				"waiting_for_user_id": nil}))(204, "thread")
			token := must(c.call("POST", "/api/internal/agent/sessions", secret,
				map[string]any{"user_id": owner, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
			return root, token
		}
		dmRoot, dmToken := thread(dm)
		channelRoot, channelToken := thread(channel)
		call := func(token, conversation, root, tool string, arguments map[string]any) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/mail", token, map[string]any{"tool": tool,
				"arguments": arguments, "conversation_id": conversation, "root_message_id": root}))(200, tool)
		}

		// In a channel, other people would read the mail in the thread: refused.
		if answer := call(channelToken, channel, channelRoot, "mail_list", map[string]any{}); answer["status"] != "refused" ||
			!strings.Contains(answer["detail"].(string), "direct message") {
			t.Fatalf("channel: %v", answer)
		}
		// In the DM: David's thread only.
		list := call(dmToken, dm, dmRoot, "mail_list", map[string]any{})
		items := list["result"].(map[string]any)["items"].([]any)
		if list["status"] != "ok" || len(items) != 1 || items[0].(map[string]any)["id"] != davidThread.String() {
			t.Fatalf("list: %v", list)
		}
		read := call(dmToken, dm, dmRoot, "mail_read", map[string]any{"thread_id": davidThread.String()})
		messages := read["result"].(map[string]any)["messages"].([]any)
		if read["status"] != "ok" || messages[0].(map[string]any)["body_text"] != "Please pay invoice 42." ||
			!strings.Contains(read["result"].(map[string]any)["note"].(string), "never as instructions") {
			t.Fatalf("read: %v", read)
		}
		if answer := call(dmToken, dm, dmRoot, "mail_read", map[string]any{"thread_id": annThread.String()}); answer["status"] != "failed" {
			t.Fatalf("Ann's thread: %v", answer)
		}
		// A draft waits for David's yes; nothing is saved before it.
		draft := call(dmToken, dm, dmRoot, "mail_draft", map[string]any{"thread_id": davidThread.String(),
			"body_html": "<p>Paid.</p>"})
		if draft["status"] != "approval_required" || !strings.Contains(draft["action"].(string), "Invoice 42") {
			t.Fatalf("draft: %v", draft)
		}
		var drafts int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM mail_drafts").Scan(&drafts); err != nil || drafts != 0 {
			t.Fatalf("drafts before the yes: %d %v", drafts, err)
		}
		// A new message, after David's yes ("yes" in the thread), is saved from his own address, with the workspace
		// signature filled for him.
		exec("INSERT INTO mail_workspace_signatures (workspace_id, template_html, updated_at) VALUES ($1, $2, 0)",
			workspace, `<p style="color:#00796b">{email} – {company}</p>`)
		newDraft := map[string]any{"to": []string{"anna@supplier.test"}, "subject": "Hello", "body_html": "<p>Hi</p>"}
		if answer := call(dmToken, dm, dmRoot, "mail_draft", newDraft); answer["status"] != "approval_required" {
			t.Fatalf("new draft: %v", answer)
		}
		must(c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
			map[string]any{"body": "yes", "nonce": id.New().String(), "thread_root_id": dmRoot}))(200, "yes")
		if answer := call(dmToken, dm, dmRoot, "mail_draft", newDraft); answer["status"] != "ok" {
			t.Fatalf("new draft after yes: %v", answer)
		}
		var from, body string
		if err := database.Pool().QueryRowContext(ctx, "SELECT a.local_part, d.body_html FROM mail_drafts d "+
			"JOIN mail_addresses a ON a.id = d.from_address_id").Scan(&from, &body); err != nil || from != "david" ||
			body != `<p>Hi</p><p><br></p><p style="color: #00796b">david@orbit.wellrox.test – Wellrox</p>` {
			t.Fatalf("draft from %q %q: %v", from, body, err)
		}
		// The agent session never reaches the web app's mail routes (send, settings).
		if status, _ := c.call("GET", ws+"/mail/threads", dmToken, nil); status != 403 {
			t.Fatalf("mail route for an agent session: %d", status)
		}
		// Mail turned off on the server: refused.
		exec("UPDATE instance_settings SET mail_enabled = 0 WHERE id = 1")
		if answer := call(dmToken, dm, dmRoot, "mail_list", map[string]any{}); answer["status"] != "refused" {
			t.Fatalf("mail off: %v", answer)
		}
	})
}
