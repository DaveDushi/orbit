package support

// Fork (S6b): DB-level tests of the support desk, ported from apps/server/tests/support_api.rs: threading by
// Message-ID and subject tag, the status rules of replies, forged ids, dropped automatic mail and the inbound URL's
// secret. The mailbox's SMTP server is a local fake that records each message.

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/tasks"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

var testKey = [32]byte{7}

type supportFixture struct {
	t         *testing.T
	db        *db.Database
	router    *httpx.Router
	h         *routes
	workspace id.ID
	project   id.ID
	owner     id.ID
	token     string
	smtp      *fakeSMTP
}

// fakeSMTP accepts every message and keeps it.
type fakeSMTP struct {
	port int
	mu   sync.Mutex
	sent []string
}

func startFakeSMTP(t *testing.T) *fakeSMTP {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	f := &fakeSMTP{port: listener.Addr().(*net.TCPAddr).Port}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go f.session(conn)
		}
	}()
	return f
}

func (f *fakeSMTP) session(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	send := func(line string) { conn.Write([]byte(line + "\r\n")) }
	send("220 fake ESMTP")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		command := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(command, "EHLO"):
			send("250-fake\r\n250-8BITMIME\r\n250 AUTH PLAIN LOGIN")
		case strings.HasPrefix(command, "AUTH"):
			send("235 2.7.0 ok")
		case command == "DATA":
			send("354 go on")
			var data strings.Builder
			for {
				part, err := reader.ReadString('\n')
				if err != nil || part == ".\r\n" {
					break
				}
				data.WriteString(strings.TrimPrefix(part, "."))
			}
			f.mu.Lock()
			f.sent = append(f.sent, data.String())
			f.mu.Unlock()
			send("250 2.0.0 Ok: queued as 4ABC")
		case command == "QUIT":
			send("221 bye")
			return
		default:
			send("250 ok")
		}
	}
}

func newSupportFixture(t *testing.T, database *db.Database) *supportFixture {
	t.Helper()
	f := &supportFixture{t: t, db: database, smtp: startFakeSMTP(t)}
	owner := testdb.User(t, database, "owner@example.com")
	f.owner = owner
	f.workspace = testdb.Workspace(t, database, owner, "Orbit")
	project, err := tasks.NewStore(database).CreateProject(context.Background(), f.workspace, owner, "Support", "SUP",
		"#7c3aed", false, "setup", timestamp.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.project = project.ID
	f.token = testdb.Session(t, database, owner)
	uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
		files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
	f.router = httpx.NewRouter()
	o := Options{DB: database, Auth: session.NewAuthenticator(database, session.SecureCookies()), Uploads: uploads,
		AppKey: &testKey, HooksOrigin: "https://hooks.orbit.test", Development: true}
	Register(f.router, o)
	f.h = &routes{Options: o, store: tasks.NewStore(database), sender: NewSender(database, &testKey, true)}
	return f
}

func (f *supportFixture) do(method, path, contentType, body string, auth bool) (int, string) {
	f.t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if auth {
		request.Header.Set("Authorization", "Bearer "+f.token)
	}
	response := httptest.NewRecorder()
	f.router.ServeHTTP(response, request)
	return response.Code, response.Body.String()
}

func (f *supportFixture) ok(method, path string, body any) map[string]any {
	f.t.Helper()
	encoded := ""
	if body != nil {
		raw, _ := json.Marshal(body)
		encoded = string(raw)
	}
	status, text := f.do(method, "/api/v1/workspaces/"+f.workspace.String()+path, "application/json", encoded, true)
	if status < 200 || status > 299 {
		f.t.Fatalf("%s %s: %d %s", method, path, status, text)
	}
	var value map[string]any
	_ = json.Unmarshal([]byte(text), &value)
	return value
}

// connect makes the project's mailbox (SMTP to the fake) and returns its inbound path.
func (f *supportFixture) connect(moveToPending bool) string {
	f.t.Helper()
	created := f.ok("POST", "/projects/"+f.project.String()+"/support-mailbox", map[string]any{
		"address": "Support@Acme.test", "display_name": "Acme Support", "smtp_host": "127.0.0.1",
		"smtp_port": f.smtp.port, "smtp_security": "none", "smtp_password": "smtp secret",
		"move_to_pending": moveToPending})
	hook, ok := strings.CutPrefix(created["inbound_url"].(string), "https://hooks.orbit.test")
	if !ok {
		f.t.Fatalf("inbound url: %v", created)
	}
	return hook
}

func (f *supportFixture) deliver(hook, raw string) (int, string) {
	f.t.Helper()
	return f.do("POST", hook, "message/rfc822", raw, false)
}

func (f *supportFixture) tickets() []string {
	f.t.Helper()
	rows, err := f.db.Pool().Query("SELECT task_id FROM support_tickets ORDER BY created_at DESC, task_id DESC")
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var task string
		if err := rows.Scan(&task); err != nil {
			f.t.Fatal(err)
		}
		list = append(list, task)
	}
	return list
}

func (f *supportFixture) scalar(query string, args ...any) string {
	f.t.Helper()
	var value string
	if err := f.db.Pool().QueryRow(query, args...).Scan(&value); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
	return value
}

func (f *supportFixture) statusName(task string) string {
	return f.scalar("SELECT task_statuses.name FROM tasks JOIN task_statuses ON task_statuses.id = tasks.status_id WHERE tasks.id = $1", task)
}

func (f *supportFixture) setStatus(task, name string) {
	f.t.Helper()
	status := f.scalar("SELECT id FROM task_statuses WHERE project_id = $1 AND name = $2", f.project.String(), name)
	if _, err := f.db.Pool().Exec("UPDATE tasks SET status_id = $1, version = version + 1 WHERE id = $2", status, task); err != nil {
		f.t.Fatal(err)
	}
}

// flush sends the queued replies and returns the messages the fake received.
func (f *supportFixture) flush() []string {
	f.t.Helper()
	rows, err := f.db.Pool().Query("SELECT id FROM support_messages WHERE send_state = 'queued' ORDER BY created_at")
	if err != nil {
		f.t.Fatal(err)
	}
	var queued []string
	for rows.Next() {
		var message string
		rows.Scan(&message)
		queued = append(queued, message)
	}
	rows.Close()
	for _, message := range queued {
		messageID, _ := id.Parse(message)
		if failed := f.h.sender.deliver(context.Background(), messageID, true); failed != nil {
			f.t.Fatalf("send: %s", failed.text)
		}
	}
	f.smtp.mu.Lock()
	defer f.smtp.mu.Unlock()
	return append([]string(nil), f.smtp.sent...)
}

func supportEmail(from, subject, messageID, extra, body string) string {
	return "From: " + from + "\r\nTo: support@acme.test\r\nSubject: " + subject + "\r\nMessage-ID: <" + messageID + ">\r\n" +
		extra + "Content-Type: text/plain; charset=utf-8\r\n\r\n" + body + "\r\n"
}

func headerOf(raw, name string) string {
	for _, line := range strings.Split(raw, "\r\n") {
		if value, ok := strings.CutPrefix(line, name+": "); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// reply_queues_an_email_moves_to_pending_and_a_customer_reply_reopens and
// a_reply_without_the_pending_setting_keeps_the_status.
func TestReplyQueuesMovesToPendingAndACustomerReplyReopens(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s6b_support_reply_", func(t *testing.T, database *db.Database) {
		f := newSupportFixture(t, database)
		hook := f.connect(true)
		if status, text := f.deliver(hook, supportEmail("ada@customer.test", "Login", "c1@customer.test", "", "Help")); status != http.StatusOK || text != "ok" {
			t.Fatalf("deliver: %d %s", status, text)
		}
		task := f.tickets()[0]
		if f.statusName(task) != "Open" {
			t.Fatalf("status: %s", f.statusName(task))
		}
		// An internal note is a comment: no email.
		taskID, _ := id.Parse(task)
		if _, err := tasks.NewStore(database).CreateComment(context.Background(), f.workspace, taskID, f.owner, nil,
			tasks.MarkdownContent("internal: check the logs", nil), "test", timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		if sent := f.flush(); len(sent) != 0 {
			t.Fatalf("a comment was sent: %v", sent)
		}
		reply := f.ok("POST", "/tasks/"+task+"/support/replies", map[string]any{"body": "Please try again now."})
		if reply["send_state"] != "queued" || len(reply["to"].([]any)) != 1 || reply["to"].([]any)[0] != "ada@customer.test" ||
			f.statusName(task) != "Pending" {
			t.Fatalf("reply: %v, status %s", reply, f.statusName(task))
		}
		sent := f.flush()
		if len(sent) != 1 || !strings.Contains(sent[0], "Please try again now.") ||
			headerOf(sent[0], "In-Reply-To") != "<c1@customer.test>" || !strings.Contains(headerOf(sent[0], "Subject"), "[#") {
			t.Fatalf("sent: %q", sent)
		}
		ourID := headerOf(sent[0], "Message-ID")
		view := f.ok("GET", "/tasks/"+task+"/support", nil)
		if state := view["messages"].([]any)[1].(map[string]any)["send_state"]; state != "sent" {
			t.Fatalf("send state: %v", state)
		}
		// The customer answers our reply: same ticket, back to Open.
		f.deliver(hook, supportEmail("ada@customer.test", "Re: Login", "c2@customer.test",
			"In-Reply-To: "+ourID+"\r\nReferences: <c1@customer.test> "+ourID+"\r\n", "Works, thanks"))
		if len(f.tickets()) != 1 || f.statusName(task) != "Open" {
			t.Fatalf("tickets %v, status %s", f.tickets(), f.statusName(task))
		}
		// Solved reopens; Closed makes a new ticket.
		f.setStatus(task, "Solved")
		f.deliver(hook, supportEmail("ada@customer.test", "Re: Login", "c3@customer.test", "In-Reply-To: "+ourID+"\r\n", "Again"))
		if len(f.tickets()) != 1 || f.statusName(task) != "Open" {
			t.Fatalf("after solved: tickets %v, status %s", f.tickets(), f.statusName(task))
		}
		f.setStatus(task, "Closed")
		f.deliver(hook, supportEmail("ada@customer.test", "Re: Login", "c4@customer.test", "In-Reply-To: "+ourID+"\r\n", "Once more"))
		tickets := f.tickets()
		if len(tickets) != 2 || tickets[0] == task || f.statusName(tickets[0]) != "Open" || f.statusName(task) != "Closed" {
			t.Fatalf("after closed: tickets %v", tickets)
		}
		// Without the pending setting a reply keeps the status.
		f.ok("PUT", "/projects/"+f.project.String()+"/support-mailbox", map[string]any{
			"address": "support@acme.test", "display_name": "Acme Support", "smtp_host": "127.0.0.1",
			"smtp_port": f.smtp.port, "smtp_security": "none", "move_to_pending": false})
		f.ok("POST", "/tasks/"+tickets[0]+"/support/replies", map[string]any{"body": "On it."})
		if f.statusName(tickets[0]) != "Open" {
			t.Fatalf("without pending: %s", f.statusName(tickets[0]))
		}
	})
}

// forged_message_ids_and_foreign_subject_tags_make_new_tickets
func TestForgedMessageIDsAndForeignSubjectTagsMakeNewTickets(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s6b_support_forged_", func(t *testing.T, database *db.Database) {
		f := newSupportFixture(t, database)
		hook := f.connect(true)
		f.deliver(hook, supportEmail("ada@customer.test", "Mine", "a1@customer.test", "", "x"))
		ada := f.tickets()[0]
		number := f.scalar("SELECT CAST(number AS TEXT) FROM tasks WHERE id = $1", ada)
		identifier := "SUP-" + number
		forged := "orbit." + ada + ".0123." + strings.Repeat("ab", 16) + "@acme.test"
		f.deliver(hook, supportEmail("eve@attacker.test", "Hi", "e1@attacker.test", "In-Reply-To: <"+forged+">\r\n", "x"))
		if len(f.tickets()) != 2 {
			t.Fatalf("a forged id threaded: %v", f.tickets())
		}
		f.deliver(hook, supportEmail("eve@attacker.test", "Re: [#"+identifier+"]", "e2@attacker.test", "", "x"))
		count := func() int {
			n, _ := strconv.Atoi(f.scalar("SELECT CAST(COUNT(*) AS TEXT) FROM support_messages WHERE task_id = $1", ada))
			return n
		}
		if len(f.tickets()) != 3 || count() != 1 {
			t.Fatalf("another sender's tag threaded: %v %d", f.tickets(), count())
		}
		f.deliver(hook, supportEmail("ada@customer.test", "Re: Mine [#"+identifier+"]", "a2@customer.test", "", "x"))
		if len(f.tickets()) != 3 || count() != 2 {
			t.Fatalf("the customer's own tag did not thread: %v %d", f.tickets(), count())
		}
	})
}

// auto_replies_and_bounces_are_dropped and the_inbound_url_needs_the_mailbox_and_its_current_secret.
func TestDroppedMailAndTheInboundSecret(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s6b_support_hook_", func(t *testing.T, database *db.Database) {
		f := newSupportFixture(t, database)
		hook := f.connect(true)
		for _, c := range [][2]string{{"ada@customer.test", "Auto-Submitted: auto-replied\r\n"},
			{"ada@customer.test", "Precedence: bulk\r\n"}, {"MAILER-DAEMON@customer.test", ""}} {
			if status, text := f.deliver(hook, supportEmail(c[0], "Out of office", id.New().String()+"@x", c[1], "x")); status != http.StatusOK || text != "dropped" {
				t.Fatalf("%v: %d %s", c, status, text)
			}
		}
		if len(f.tickets()) != 0 {
			t.Fatal("an automatic mail made a ticket")
		}
		raw := supportEmail("ada@customer.test", "x", "s1@customer.test", "", "x")
		mailbox, secret, _ := strings.Cut(strings.TrimPrefix(hook, "/api/v1/hooks/support/"), "/")
		for _, wrong := range []string{"/api/v1/hooks/support/" + mailbox + "/wrong-secret",
			"/api/v1/hooks/support/" + id.New().String() + "/" + secret, "/api/v1/hooks/support/not-an-id/" + secret} {
			if status, _ := f.deliver(wrong, raw); status != http.StatusNotFound {
				t.Fatalf("%s: %d", wrong, status)
			}
		}
		if status, _ := f.deliver(hook, "not an email"); status != http.StatusUnprocessableEntity {
			t.Fatalf("not an email: %d", status)
		}
		rotated := f.ok("POST", "/projects/"+f.project.String()+"/support-mailbox/rotate", nil)
		if status, _ := f.deliver(hook, raw); status != http.StatusNotFound {
			t.Fatalf("the old secret works: %d", status)
		}
		newHook := strings.TrimPrefix(rotated["inbound_url"].(string), "https://hooks.orbit.test")
		if status, text := f.deliver(newHook, raw); status != http.StatusOK {
			t.Fatalf("the new secret: %d %s", status, text)
		}
		var stored, password []byte
		if err := f.db.Pool().QueryRow("SELECT secret_hash, smtp_password FROM support_mailboxes").Scan(&stored, &password); err != nil {
			t.Fatal(err)
		}
		if len(stored) != 32 || strings.Contains(string(password), "smtp secret") {
			t.Fatalf("stored secret %d bytes, password in plain text: %v", len(stored), strings.Contains(string(password), "smtp secret"))
		}
	})
}
