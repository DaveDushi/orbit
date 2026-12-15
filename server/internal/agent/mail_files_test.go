package agent_test

// Files on the agent's emails over HTTP: mail_draft, mail_attach and mail_send copy files the DRIVER reads (Drive,
// chat, task, mail) into Mail's draft files; a file the driver cannot read is refused; a file over the upload limit
// is refused and files too large for the send route go as links; the email's question names every file.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/fileparse"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mail"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// mailFakeS3 keeps objects by path (PUT, HEAD, GET); the signature is not checked.
func mailFakeS3(t *testing.T) *files.S3Bucket {
	var mu sync.Mutex
	objects := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = body
		case http.MethodHead, http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
		default:
			w.WriteHeader(http.StatusNotImplemented)
		}
	}))
	t.Cleanup(server.Close)
	bucket, err := files.NewS3Bucket(files.S3Config{Endpoint: server.URL, Bucket: "b", AccessKeyID: "key",
		SecretAccessKey: "s", Region: "auto", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	return bucket
}

func TestTheAgentAttachesFilesTheDriverReadsToMail(t *testing.T) {
	fileparse.SetShared(fileparse.NewReader(fileparse.Program{}))
	testdb.EachBackendNamed(t, "go_agent_mail_files_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		defaultAnswer := chat.AnswerApproval
		chat.AnswerApproval = agent.AnswerApproval
		t.Cleanup(func() { chat.AnswerApproval = defaultAnswer })
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		blobs, coordinator := files.NewLocalBlobStore(t.TempDir()), files.NewAttachmentMutationCoordinator()
		chatUploads := files.NewUploadService(database, blobs, coordinator, files.DefaultUploadLimits())
		// Mail attaches files of at most 30,000 bytes here.
		mailLimits, err := files.NewUploadLimits(30_000, 1_000_000)
		if err != nil {
			t.Fatal(err)
		}
		mailUploads := files.NewUploadService(database, blobs, coordinator, mailLimits)
		store := chat.NewStore(database).WithUploads(chatUploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		storage := files.NewObjectStorage()
		storage.Configure(files.ObjectStorageState{Bucket: mailFakeS3(t)})
		driveService := drive.NewService(database, storage)
		mailStore := mailstore.NewStore(database, mailUploads, appKey)
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test", Mail: mailStore,
			Drive: driveService})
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
		count := func(query string, args ...any) int64 {
			t.Helper()
			var n int64
			if err := database.Pool().QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
			return n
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
		ownerToken, annToken := testdb.Session(t, database, owner), testdb.Session(t, database, ann)
		ws := "/api/v1/workspaces/" + workspace.String()

		// A domain that can send, with David's mailbox.
		now := timestamp.Now()
		exec("UPDATE instance_settings SET mail_enabled = 1 WHERE id = 1")
		route, domain := id.New(), id.New()
		exec("INSERT INTO mail_send_routes (id, workspace_id, kind, name, secrets, settings, created_at, updated_at) "+
			"VALUES ($1, NULL, 'smtp', 'Relay', $2, '{}', $3, $3)", route, []byte("sealed"), now)
		exec("INSERT INTO mail_domains (id, workspace_id, name, status, verify_token, send_route_id, dns_report, "+
			"created_at, updated_at) VALUES ($1, $2, 'mail.wellrox.test', 'verified', 'token', $3, $4, $5, $5)",
			domain, workspace, route, `{"verify":{"status":"ok"},"mx":{"status":"ok"},"dkim":{"status":"ok"},`+
				`"spf":{"status":"ok"},"dmarc":{"status":"ok"}}`, now)
		exec("INSERT INTO mail_dkim_keys (id, domain_id, selector, public_key, private_sealed, status, created_at, "+
			"updated_at) VALUES ($1, $2, 'orbit1', 'key', $3, 'active', $4, $4)", id.New(), domain, []byte("sealed"), now)
		var membership id.ID
		if err := database.Pool().QueryRowContext(ctx, "SELECT id FROM memberships WHERE workspace_id = $1 AND "+
			"user_id = $2", workspace, owner).Scan(&membership); err != nil {
			t.Fatal(err)
		}
		box, address := id.New(), id.New()
		exec("INSERT INTO mailboxes (id, workspace_id, kind, name, owner_membership_id, status, created_at, "+
			"updated_at) VALUES ($1, $2, 'personal', 'david', $3, 'active', $4, $4)", box, workspace, membership, now)
		exec("INSERT INTO mailbox_members (mailbox_id, membership_id, created_at) VALUES ($1, $2, $3)",
			box, membership, now)
		exec("INSERT INTO mail_addresses (id, domain_id, mailbox_id, local_part, kind, created_at) "+
			"VALUES ($1, $2, $3, 'david', 'primary', $4)", address, domain, box, now)

		// David's running thread in his DM with the agent.
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		bot, err := agent.BotUserID(ctx, database.Pool())
		if err != nil || bot == nil {
			t.Fatalf("bot: %v", err)
		}
		dm := must(c.call("POST", ws+"/chat/dms", ownerToken,
			map[string]any{"user_ids": []string{bot.String()}}))(200, "dm")["result"].(map[string]any)["id"].(string)
		root := must(c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
			map[string]any{"body": "mail the files", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
		must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
			"conversation_id": dm, "root_message_id": root, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil}))(204, "thread")
		token := must(c.call("POST", "/api/internal/agent/sessions", secret,
			map[string]any{"user_id": owner, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
		call := func(tool string, arguments map[string]any) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/mail", token, map[string]any{"tool": tool,
				"arguments": arguments, "conversation_id": dm, "root_message_id": root}))(200, tool)
		}
		yes := func() {
			t.Helper()
			must(c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
				map[string]any{"body": "yes", "nonce": id.New().String(), "thread_root_id": root}))(200, "yes")
		}

		// The files: a chat file David sent in the DM, one Ann uploaded but never sent (only hers), a Drive file,
		// a task attachment, and two more chat files (20 KB, 40 KB) for the size rules.
		upload := func(userToken, name string, content []byte, send bool) string {
			t.Helper()
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, _ := form.CreateFormFile("file", name)
			part.Write(content)
			form.Close()
			request, _ := http.NewRequest("POST", server.URL+ws+"/chat/files", &body)
			request.Header.Set("Content-Type", form.FormDataContentType())
			request.Header.Set("Authorization", "Bearer "+userToken)
			response, err := http.DefaultClient.Do(request)
			if err != nil || response.StatusCode != 201 {
				t.Fatalf("upload %s: %v %v", name, err, response)
			}
			var file map[string]any
			decodeJSON(t, response, &file)
			if send {
				must(c.call("POST", ws+"/chat/conversations/"+dm+"/messages", userToken,
					map[string]any{"body": "", "nonce": id.New().String(), "file_ids": []any{file["id"]}}))(200, "send")
			}
			return file["id"].(string)
		}
		notes := upload(ownerToken, "notes.txt", []byte("Chat notes"), true)
		annFile := upload(annToken, "ann.txt", []byte("Only Ann's"), false)
		big := upload(ownerToken, "big.bin", bytes.Repeat([]byte{1}, 20_000), true)
		huge := upload(ownerToken, "huge.bin", bytes.Repeat([]byte{2}, 40_000), true)
		report, err := driveService.PutText(ctx, workspace, owner, nil, "report.txt", "text/plain", "Drive report",
			drive.ConflictFail, now)
		if err != nil {
			t.Fatal(err)
		}
		project, status, task := id.New(), id.New(), id.New()
		exec("INSERT INTO projects (id, workspace_id, name, project_key, color, private, created_at, updated_at) "+
			"VALUES ($1, $2, 'Ops', 'OPS', '#112233', 0, $3, $3)", project, workspace, now)
		exec("INSERT INTO task_statuses (id, workspace_id, project_id, name, description, color, category, "+
			"position, created_at, updated_at) VALUES ($1, $2, $3, 'Todo', '', '#000000', 'unstarted', 0, $4, $4)",
			status, workspace, project, now)
		exec("INSERT INTO tasks (id, workspace_id, project_id, status_id, title, creator_id, created_at, updated_at) "+
			"VALUES ($1, $2, $3, $4, 'Quote', $5, $6, $6)", task, workspace, project, status, owner, now)
		staged, err := chatUploads.StageOriginal(ctx, workspace, owner, "quote.csv", strings.NewReader("item,price\nA,42\n"))
		if err != nil {
			t.Fatal(err)
		}
		reference := files.NewAttachmentReferenceFor(task, nil)
		if _, err := chatUploads.Finalize(ctx, staged, reference); err != nil {
			t.Fatal(err)
		}

		// A file the driver cannot read is refused before any question: Ann's upload, an unknown id.
		for _, ref := range []map[string]any{{"source": "chat", "id": annFile}, {"source": "task", "id": id.New().String()},
			{"source": "drive", "id": id.New().String()}} {
			answer := call("mail_draft", map[string]any{"to": []string{"carl@supplier.test"}, "subject": "Files",
				"body_html": "<p>Here</p>", "attachments": []any{ref}})
			if answer["status"] != "failed" || !strings.Contains(answer["detail"].(string), "not available to the driver") {
				t.Fatalf("unreadable %v: %v", ref, answer)
			}
		}
		// Over Mail's upload limit: refused, with the way out.
		if answer := call("mail_draft", map[string]any{"to": []string{"carl@supplier.test"}, "subject": "Files",
			"body_html": "<p>Here</p>", "attachments": []any{map[string]any{"source": "chat", "id": huge}}}); answer["status"] != "failed" ||
			!strings.Contains(answer["detail"].(string), "drive_share") {
			t.Fatalf("too large: %v", answer)
		}
		if n := count("SELECT CAST(COUNT(*) AS BIGINT) FROM agent_drive_approvals"); n != 0 {
			t.Fatalf("a refused file asked the driver (%d questions)", n)
		}

		// A draft with a Drive file, a chat file and a task attachment: the question names each; after the yes,
		// Orbit copies them into the draft.
		draftArgs := map[string]any{"to": []string{"carl@supplier.test"}, "subject": "Files", "body_html": "<p>Here</p>",
			"attachments": []any{map[string]any{"source": "drive", "id": report.ID.String()},
				map[string]any{"source": "chat", "id": notes}, map[string]any{"source": "task", "id": reference.ID.String()}}}
		question := call("mail_draft", draftArgs)
		for _, want := range []string{"report.txt (12 bytes, from Drive)", "notes.txt (10 bytes, from chat)",
			"quote.csv (16 bytes, from a task)"} {
			if question["status"] != "approval_required" || !strings.Contains(question["action"].(string), want) {
				t.Fatalf("draft question lacks %q: %v", want, question)
			}
		}
		yes()
		saved := call("mail_draft", draftArgs)
		result, _ := saved["result"].(map[string]any)
		if saved["status"] != "ok" || len(result["files"].([]any)) != 3 {
			t.Fatalf("draft: %v", saved)
		}
		draftID := result["draft_id"].(string)
		contents := map[string]string{}
		for _, file := range result["files"].([]any) {
			fileID := id.MustParse(file.(map[string]any)["file_id"].(string))
			got, reader, err := mailStore.OpenDraftFile(ctx, membership, id.MustParse(draftID), fileID)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(reader)
			reader.Close()
			contents[got.Filename] = string(data)
		}
		if contents["report.txt"] != "Drive report" || contents["notes.txt"] != "Chat notes" ||
			contents["quote.csv"] != "item,price\nA,42\n" {
			t.Fatalf("copied bytes: %v", contents)
		}
		// Copied, not moved: the sources are still there.
		if count("SELECT CAST(COUNT(*) AS BIGINT) FROM chat_message_files WHERE id = $1", notes) != 1 ||
			count("SELECT CAST(COUNT(*) AS BIGINT) FROM attachment_references WHERE id = $1", reference.ID) != 1 {
			t.Fatal("a source file was moved")
		}

		// The send route takes 6,000 bytes: a 20 KB file goes as a link, and the question says so.
		exec("UPDATE mail_send_routes SET settings = '{\"max_message_bytes\":6000}' WHERE id = $1", route)
		attach := map[string]any{"draft_id": draftID, "attachments": []any{map[string]any{"source": "chat", "id": big}}}
		if answer := call("mail_attach", attach); answer["status"] != "approval_required" ||
			!strings.Contains(answer["action"].(string), "big.bin (19 KB, from chat) as a link") {
			t.Fatalf("attach question: %v", answer)
		}
		yes()
		attached := call("mail_attach", attach)
		if attached["status"] != "ok" || count("SELECT CAST(COUNT(*) AS BIGINT) FROM mail_draft_files WHERE "+
			"draft_id = $1 AND filename = 'big.bin' AND as_link = 1", draftID) != 1 {
			t.Fatalf("attach: %v", attached)
		}
		// Another member's draft is not the driver's.
		if answer := call("mail_attach", map[string]any{"draft_id": id.New().String(), "attachments": []any{
			map[string]any{"source": "chat", "id": notes}}}); answer["status"] != "failed" {
			t.Fatalf("unknown draft: %v", answer)
		}

		// A received mail with a text attachment: mail_read lists it and reads its text; mail_send forwards it.
		exec("UPDATE mail_send_routes SET settings = '{}' WHERE id = $1", route)
		raw := []byte("From: Carl <carl@sender.test>\r\nTo: david@mail.wellrox.test\r\nSubject: Invoice\r\n" +
			"Message-ID: <inv1@sender.test>\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"mix\"\r\n\r\n" +
			"--mix\r\nContent-Type: text/plain\r\n\r\nSee the invoice.\r\n" +
			"--mix\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=\"invoice.txt\"\r\n" +
			"Content-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte("Total: 42 EUR")) +
			"\r\n--mix--\r\n")
		thread := deliverMail(t, database, mailStore, mailUploads, workspace, address, raw)
		read := call("mail_read", map[string]any{"thread_id": thread.String()})
		messages, _ := read["result"].(map[string]any)["messages"].([]any)
		if read["status"] != "ok" || len(messages) != 1 {
			t.Fatalf("read: %v", read)
		}
		files := messages[0].(map[string]any)["attachments"].([]any)
		if len(files) != 1 || files[0].(map[string]any)["name"] != "invoice.txt" {
			t.Fatalf("attachments: %v", files)
		}
		attachment := files[0].(map[string]any)["id"].(string)
		text := call("mail_read", map[string]any{"thread_id": thread.String(), "attachment_id": attachment})
		if text["status"] != "ok" || !strings.Contains(fmt.Sprint(text["result"]), "Total: 42 EUR") {
			t.Fatalf("attachment text: %v", text)
		}
		forward := map[string]any{"to": []string{"eve@supplier.test"}, "subject": "Fwd: Invoice",
			"body_html": "<p>See attached.</p>", "attachments": []any{map[string]any{"source": "mail", "id": attachment}}}
		ask := call("mail_send", forward)
		if ask["status"] != "approval_required" ||
			!strings.Contains(ask["action"].(string), "Attachments: invoice.txt (13 bytes, from mail)") {
			t.Fatalf("send question: %v", ask)
		}
		yes()
		sent := call("mail_send", forward)
		if sent["status"] != "ok" {
			t.Fatalf("send: %v", sent)
		}
		sentDraft := sent["result"].(map[string]any)["draft_id"].(string)
		if count("SELECT CAST(COUNT(*) AS BIGINT) FROM mail_draft_files WHERE draft_id = $1 AND "+
			"filename = 'invoice.txt' AND size = 13", sentDraft) != 1 {
			t.Fatalf("the forwarded file is not on the sent email")
		}
	})
}

// deliverMail stores raw for address as the intake does and ingests it; returns the thread.
func deliverMail(t *testing.T, database *db.Database, store *mailstore.Store, uploads *files.UploadService,
	workspace, address id.ID, raw []byte) id.ID {
	t.Helper()
	ctx := context.Background()
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	version, key, err := store.Keys().Current(ctx, tx, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	receipt := id.New()
	sealed, err := mailstore.SealBlob(&key, mailstore.ReceiptAAD(receipt), raw)
	if err != nil {
		t.Fatal(err)
	}
	finalization, err := uploads.BeginFinalization(ctx)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := finalization.PrepareBytes(ctx, workspace, sealed)
	if err != nil {
		t.Fatal(err)
	}
	now := timestamp.Now()
	tx, err = database.ImmediateTransaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := finalization.FinalizeBytesInTransaction(ctx, tx, prepared)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	domain := "sender.test"
	authJSON, _ := jsonx.Marshal(mail.NewAuthOutcome(mail.VerdictPass, mail.VerdictPass, mail.DmarcVerdictPass,
		&domain, &domain, &domain))
	from := "carl@sender.test"
	if err := mailstore.InsertReceipt(ctx, tx, &mailstore.NewReceipt{ID: receipt, WorkspaceID: workspace,
		Source: "smtp", BlobID: blob.ID, KeyVersion: version, RawSha256: hex.EncodeToString(sum[:]),
		Size: int64(len(raw)), MailFrom: &from, PeerIP: "192.0.2.1", Helo: "mx.sender.test",
		Auth: string(authJSON)}, now); err != nil {
		t.Fatal(err)
	}
	if err := mailstore.InsertReceiptRecipient(ctx, tx, receipt, address, "david@mail.wellrox.test"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	finalization.Close()
	if _, err := store.Ingest(ctx, receipt, timestamp.Now()); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	var thread id.ID
	if err := database.Pool().QueryRowContext(ctx, "SELECT tm.thread_id FROM mail_thread_messages tm "+
		"JOIN mail_messages m ON m.id = tm.message_id WHERE m.receipt_id = $1", receipt).Scan(&thread); err != nil {
		t.Fatal(err)
	}
	return thread
}
