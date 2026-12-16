package agent_test

// work_from_mail over HTTP: the original bytes of an attachment the driver reads now, only in their DM with the
// agent, only when the attachment is on that message of that thread, with an audit row.

import (
	"bytes"
	"context"
	"encoding/base64"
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

func TestWorkFromMailCopiesOnlyTheDriversAttachmentsInTheirDM(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agent_mail_work_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		mailStore := mailstore.NewStore(database, uploads, appKey)
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test", Mail: mailStore})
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

		// Mailboxes: David's and Ann's own, a shared one with David as a member, and a shared one without him.
		now := timestamp.Now()
		exec("UPDATE instance_settings SET mail_enabled = 1 WHERE id = 1")
		domain := id.New()
		exec("INSERT INTO mail_domains (id, workspace_id, name, status, verify_token, created_at, updated_at) "+
			"VALUES ($1, $2, 'mail.wellrox.test', 'verified', 'token', $3, $3)", domain, workspace, now)
		membership := func(user id.ID) id.ID {
			var found id.ID
			if err := database.Pool().QueryRowContext(ctx, "SELECT id FROM memberships WHERE workspace_id = $1 AND "+
				"user_id = $2", workspace, user).Scan(&found); err != nil {
				t.Fatal(err)
			}
			return found
		}
		mailbox := func(local string, personal *id.ID, members ...id.ID) id.ID {
			box, address := id.New(), id.New()
			kind := "shared"
			if personal != nil {
				kind = "personal"
			}
			exec("INSERT INTO mailboxes (id, workspace_id, kind, name, owner_membership_id, status, created_at, "+
				"updated_at) VALUES ($1, $2, $3, $4, $5, 'active', $6, $6)", box, workspace, kind, local, personal, now)
			for _, member := range members {
				exec("INSERT INTO mailbox_members (mailbox_id, membership_id, created_at) VALUES ($1, $2, $3)",
					box, member, now)
			}
			exec("INSERT INTO mail_addresses (id, domain_id, mailbox_id, local_part, kind, created_at) "+
				"VALUES ($1, $2, $3, $4, 'primary', $5)", address, domain, box, local, now)
			return address
		}
		davidMembership, annMembership := membership(owner), membership(ann)
		davidAddress := mailbox("david", &davidMembership, davidMembership)
		annAddress := mailbox("ann", &annMembership, annMembership)
		salesAddress := mailbox("sales", nil, davidMembership, annMembership)
		hrAddress := mailbox("hr", nil, annMembership)

		// A Word file whose sender labeled it application/octet-stream, under a name with folders and a dot.
		docx := append([]byte("PK\x03\x04"), bytes.Repeat([]byte{0x00, 0xff, 0x10, 0x80}, 300)...)
		message := func(subject, name string, content []byte) []byte {
			return []byte("From: Carl <carl@sender.test>\r\nTo: x@mail.wellrox.test\r\nSubject: " + subject + "\r\n" +
				"Message-ID: <" + id.New().String() + "@sender.test>\r\nMIME-Version: 1.0\r\n" +
				"Content-Type: multipart/mixed; boundary=\"mix\"\r\n\r\n" +
				"--mix\r\nContent-Type: text/plain\r\n\r\nSee the file.\r\n" +
				"--mix\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"" + name +
				"\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(content) +
				"\r\n--mix--\r\n")
		}
		davidThread := deliverMail(t, database, mailStore, uploads, workspace, davidAddress,
			message("Report", "../../.Report.docx", docx))
		otherThread := deliverMail(t, database, mailStore, uploads, workspace, davidAddress,
			message("Other", "other.txt", []byte("other")))
		annThread := deliverMail(t, database, mailStore, uploads, workspace, annAddress,
			message("Ann's", "ann.docx", docx))
		salesThread := deliverMail(t, database, mailStore, uploads, workspace, salesAddress,
			message("Sales", "sales.docx", docx))
		hrThread := deliverMail(t, database, mailStore, uploads, workspace, hrAddress,
			message("HR", "hr.docx", docx))
		// The ids as mail_read gives them: the thread's first message and its attachment.
		ref := func(thread id.ID) map[string]any {
			t.Helper()
			var message, attachment id.ID
			if err := database.Pool().QueryRowContext(ctx, "SELECT a.message_id, a.id FROM mail_attachments a "+
				"JOIN mail_thread_messages tm ON tm.message_id = a.message_id WHERE tm.thread_id = $1",
				thread).Scan(&message, &attachment); err != nil {
				t.Fatal(err)
			}
			return map[string]any{"thread_id": thread.String(), "message_id": message.String(),
				"attachment_id": attachment.String()}
		}

		// David's running threads: one in his DM with the agent, one in a channel.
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
				map[string]any{"body": "get the photos", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
			must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
				"conversation_id": conversation, "root_message_id": root, "status": "running", "driver_user_id": owner,
				"waiting_for_user_id": nil}))(204, "thread")
			token := must(c.call("POST", "/api/internal/agent/sessions", secret,
				map[string]any{"user_id": owner, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
			return root, token
		}
		dmRoot, dmToken := thread(dm)
		channelRoot, channelToken := thread(channel)
		call := func(token, conversation, root string, arguments map[string]any) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/mail", token, map[string]any{"tool": "work_from_mail",
				"arguments": arguments, "conversation_id": conversation, "root_message_id": root}))(200, "work_from_mail")
		}
		copied := func(arguments map[string]any) map[string]any {
			t.Helper()
			answer := call(dmToken, dm, dmRoot, arguments)
			if answer["status"] != "ok" {
				t.Fatalf("copy %v: %v", arguments, answer)
			}
			return answer["result"].(map[string]any)
		}
		denied := func(what string, answer map[string]any) {
			t.Helper()
			if answer["status"] != "failed" || answer["detail"] != "The attachment is not available to the driver." {
				t.Fatalf("%s: %v", what, answer)
			}
		}

		// David's own attachment: the original bytes, whatever its declared type, under a name without folders.
		david := ref(davidThread)
		file := copied(david)
		data, err := base64.StdEncoding.DecodeString(file["data"].(string))
		if err != nil || !bytes.Equal(data, docx) || file["size"] != float64(len(docx)) {
			t.Fatalf("bytes: %v %d", err, len(data))
		}
		if name := file["name"].(string); name != ".Report.docx" || strings.ContainsAny(name, "/\\") {
			t.Fatalf("name: %q", name)
		}
		var audited int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT CAST(COUNT(*) AS BIGINT) FROM audit_events WHERE "+
			"action = 'agent_mail.attachment_to_work' AND actor_id = $1 AND resource_id = $2", owner,
			david["attachment_id"]).Scan(&audited); err != nil || audited != 1 {
			t.Fatalf("audit: %d %v", audited, err)
		}
		// A shared mailbox David belongs to: allowed. One he does not, or Ann's own: not his.
		if file := copied(ref(salesThread)); file["name"] != "sales.docx" {
			t.Fatalf("sales: %v", file)
		}
		denied("hr", call(dmToken, dm, dmRoot, ref(hrThread)))
		denied("ann", call(dmToken, dm, dmRoot, ref(annThread)))
		// The attachment must be on that message of that thread.
		other := ref(otherThread)
		denied("other thread", call(dmToken, dm, dmRoot, map[string]any{"thread_id": david["thread_id"],
			"message_id": david["message_id"], "attachment_id": other["attachment_id"]}))
		denied("other message", call(dmToken, dm, dmRoot, map[string]any{"thread_id": david["thread_id"],
			"message_id": other["message_id"], "attachment_id": david["attachment_id"]}))
		denied("thread of another message", call(dmToken, dm, dmRoot, map[string]any{
			"thread_id": other["thread_id"], "message_id": david["message_id"], "attachment_id": david["attachment_id"]}))
		denied("bad id", call(dmToken, dm, dmRoot, map[string]any{"thread_id": "x", "message_id": "y",
			"attachment_id": "z"}))
		// In a channel other people read the thread: refused, also for David's own mail.
		if answer := call(channelToken, channel, channelRoot, david); answer["status"] != "refused" ||
			!strings.Contains(answer["detail"].(string), "direct message") {
			t.Fatalf("channel: %v", answer)
		}
		// Over the size limit: refused with the sizes.
		restore := agent.SetMaxMailToWorkBytes(1_000)
		answer := call(dmToken, dm, dmRoot, david)
		restore()
		if answer["status"] != "failed" || !strings.Contains(answer["detail"].(string), "the limit here is") {
			t.Fatalf("size: %v", answer)
		}
		// Mail turned off on the server: refused.
		exec("UPDATE instance_settings SET mail_enabled = 0 WHERE id = 1")
		if answer := call(dmToken, dm, dmRoot, david); answer["status"] != "refused" {
			t.Fatalf("mail off: %v", answer)
		}
	})
}
