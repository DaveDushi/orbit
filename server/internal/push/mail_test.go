package push

// Fork: a received message that the ingest files into a mailbox's Inbox notifies each reader of the mailbox (one push
// and one inbox item for each thread); Spam, the reader's own sends, the Mail switch and bulk mail do not push.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/mail"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

// mailFixture is the push fixture with the verified domain one.test, the shared mailbox Box (box@one.test) read by
// ada and bob, and ada's personal mailbox (ada@one.test). carl is a member outside both.
type mailFixture struct {
	*fixture
	store           *mailstore.Store
	uploads         *files.UploadService
	box, boxAddress id.ID
	ada, bob, carl  id.ID
	adaToken        string
}

func newMailFixture(t *testing.T, database *db.Database) *mailFixture {
	t.Helper()
	f := &mailFixture{fixture: newFixture(t, database)}
	mutations := files.NewAttachmentMutationCoordinator()
	blobs := files.NewTieredBlobStore(files.NewLocalBlobStore(t.TempDir()), files.NewObjectStorage(), mutations)
	f.uploads = files.NewUploadService(database, blobs, mutations, files.DefaultUploadLimits())
	f.store = mailstore.NewStore(database, f.uploads, [32]byte{7})
	f.store.OnDelivered(f.push.MailDelivered)
	var bobToken, carlToken string
	f.ada, f.adaToken = f.member("ada")
	f.bob, bobToken = f.member("bob")
	f.carl, carlToken = f.member("carl")
	f.exec("UPDATE users SET display_name = 'Ada' WHERE id = $1", f.ada)
	for user, token := range map[id.ID]string{f.ada: f.adaToken, f.bob: bobToken, f.carl: carlToken} {
		f.subscribe(token, "https://fcm.googleapis.com/fcm/send/"+user.String())
	}
	now := timestamp.Now()
	domain := id.New()
	f.exec("INSERT INTO mail_domains (id, workspace_id, name, status, verify_token, created_at, updated_at) "+
		"VALUES ($1, $2, 'one.test', 'verified', 'token', $3, $4)", domain, f.ws, now, now)
	mailbox := func(name, local string, members ...id.ID) (id.ID, id.ID) {
		mailboxID, addressID := id.New(), id.New()
		f.exec("INSERT INTO mailboxes (id, workspace_id, kind, name, status, created_at, updated_at) "+
			"VALUES ($1, $2, 'shared', $3, 'active', $4, $5)", mailboxID, f.ws, name, now, now)
		f.exec("INSERT INTO mail_addresses (id, domain_id, mailbox_id, local_part, kind, created_at) "+
			"VALUES ($1, $2, $3, $4, 'primary', $5)", addressID, domain, mailboxID, local, now)
		for _, user := range members {
			f.exec("INSERT INTO mailbox_members (mailbox_id, membership_id, created_at) "+
				"SELECT $1, id, $2 FROM memberships WHERE workspace_id = $3 AND user_id = $4",
				mailboxID, now, f.ws, user)
		}
		return mailboxID, addressID
	}
	f.box, f.boxAddress = mailbox("Box", "box", f.ada, f.bob)
	mailbox("Ada", "ada", f.ada)
	return f
}

// receive stores raw for box@one.test as the intake does and ingests it (which notifies); spam: DMARC failed.
func (f *mailFixture) receive(raw string, spam bool) mailstore.IngestOutcome {
	f.t.Helper()
	ctx := context.Background()
	raw = strings.ReplaceAll(raw, "\n", "\r\n")
	tx, err := f.database.ImmediateTransaction(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	version, key, err := f.store.Keys().Current(ctx, tx, f.ws)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		f.t.Fatal(err)
	}
	receiptID := id.New()
	sealed, err := mailstore.SealBlob(&key, mailstore.ReceiptAAD(receiptID), []byte(raw))
	if err != nil {
		f.t.Fatal(err)
	}
	finalization, err := f.uploads.BeginFinalization(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	defer finalization.Close()
	prepared, err := finalization.PrepareBytes(ctx, f.ws, sealed)
	if err != nil {
		f.t.Fatal(err)
	}
	tx, err = f.database.ImmediateTransaction(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	blob, err := finalization.FinalizeBytesInTransaction(ctx, tx, prepared)
	if err != nil {
		f.t.Fatal(err)
	}
	dmarc := mail.DmarcVerdictPass
	if spam {
		dmarc = mail.DmarcVerdictFail(mail.DmarcPolicyReject)
	}
	domain := "sender.test"
	auth, _ := jsonx.Marshal(mail.NewAuthOutcome(mail.VerdictPass, mail.VerdictPass, dmarc, &domain, &domain, &domain))
	sum := sha256.Sum256([]byte(raw))
	from := "ann@sender.test"
	if err := mailstore.InsertReceipt(ctx, tx, &mailstore.NewReceipt{ID: receiptID, WorkspaceID: f.ws,
		Source: "smtp", BlobID: blob.ID, KeyVersion: version, RawSha256: hex.EncodeToString(sum[:]),
		Size: int64(len(raw)), MailFrom: &from, PeerIP: "192.0.2.1", Helo: "mx.sender.test", Auth: string(auth)},
		timestamp.Now()); err != nil {
		f.t.Fatal(err)
	}
	if err := mailstore.InsertReceiptRecipient(ctx, tx, receiptID, f.boxAddress, "box@one.test"); err != nil {
		f.t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		f.t.Fatal(err)
	}
	outcome, err := f.store.Ingest(ctx, receiptID, timestamp.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	return outcome
}

// pushed is "user title | body | url" of each push, by endpoint (the user id ends it).
func (f *mailFixture) pushed() []string {
	f.t.Helper()
	names := map[string]string{f.ada.String(): "ada", f.bob.String(): "bob", f.carl.String(): "carl"}
	var out []string
	for _, s := range f.sender.take() {
		user := names[s.endpoint[strings.LastIndexByte(s.endpoint, '/')+1:]]
		out = append(out, fmt.Sprintf("%s %s | %s | %s | %s", user, s.payload["title"], s.payload["body"],
			s.payload["url"], s.payload["tag"]))
	}
	return out
}

func (f *mailFixture) items(userID id.ID) int64 {
	f.t.Helper()
	var n int64
	if err := f.database.Pool().QueryRow("SELECT COUNT(*) FROM notifications WHERE recipient_user_id = $1 "+
		"AND kind = 'mail_received' AND read_at IS NULL", userID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func mailText(from, messageID, headers, subject, body string) string {
	return fmt.Sprintf("From: %s\nTo: Box <box@one.test>\nSubject: %s\nMessage-ID: <%s>\n"+
		"Date: Thu, 10 Dec 2026 10:00:00 +0000\n%s\n%s\n", from, subject, messageID, headers, body)
}

func sortedLines(lines []string) string {
	copied := append([]string(nil), lines...)
	for i := range copied {
		for j := i + 1; j < len(copied); j++ {
			if copied[j] < copied[i] {
				copied[i], copied[j] = copied[j], copied[i]
			}
		}
	}
	return strings.Join(copied, "\n")
}

func TestNewMailInTheInboxNotifiesEachReaderOfTheMailbox(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newMailFixture(t, database)
		outcome := f.receive(mailText("Ann Example <ann@sender.test>", "one@sender.test", "",
			"Invoice for October", "<b>Please</b> find the invoice attached."), false)
		thread := outcome.Deliveries[0].ThreadID.String()
		url := "/mail/t/" + thread + "?workspace=" + f.ws.String()
		want := sortedLines([]string{
			"ada Ann Example · Mail | Invoice for October — <b>Please</b> find the invoice attached. | " + url + " | mail:" + thread,
			"bob Ann Example · Mail | Invoice for October — <b>Please</b> find the invoice attached. | " + url + " | mail:" + thread,
		})
		if got := sortedLines(f.pushed()); got != want {
			t.Fatalf("pushes:\n%s\nwant:\n%s", got, want)
		}
		if f.items(f.ada) != 1 || f.items(f.bob) != 1 || f.items(f.carl) != 0 || f.items(f.owner) != 0 {
			t.Fatal("one inbox item for each reader, none for a member outside the mailbox")
		}

		// A reply in the thread pushes again with the same tag and moves the one item up, unread again.
		f.exec("UPDATE notifications SET read_at = 1 WHERE recipient_user_id = $1", f.ada)
		f.receive(mailText("ann@sender.test", "two@sender.test", "In-Reply-To: <one@sender.test>\n",
			"Re: Invoice for October", "Any news?"), false)
		got := f.pushed()
		if len(got) != 2 || !strings.HasPrefix(sortedLines(got), "ada ann@sender.test · Mail | Re: Invoice for October — Any news? | "+url) {
			t.Fatalf("the reply's pushes: %v", got)
		}
		if f.items(f.ada) != 1 {
			t.Fatal("the reply makes the thread's one item unread again")
		}

		// The web list shows the item to a client that asks for mail, the iPhone app's list does not.
		store := tasks.NewStore(database)
		page, err := store.NotificationsWith(context.Background(), f.ws, f.ada, false, true, true, nil, 50)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 || page.Items[0].MailThreadID == nil || page.Items[0].MailThreadID.String() != thread ||
			*page.Items[0].ActorGithubLogin != "ann@sender.test" {
			t.Fatalf("the web list: %+v", page.Items)
		}
		if page, _ := store.NotificationsWith(context.Background(), f.ws, f.ada, false, true, false, nil, 50); len(page.Items) != 0 {
			t.Fatal("a client without mail screens gets no mail item")
		}
		// Once ada no longer reads the mailbox, its item is hidden.
		f.exec("DELETE FROM mailbox_members WHERE mailbox_id = $1 AND membership_id = "+
			"(SELECT id FROM memberships WHERE workspace_id = $2 AND user_id = $3)", f.box, f.ws, f.ada)
		if page, _ := store.NotificationsWith(context.Background(), f.ws, f.ada, false, true, true, nil, 50); len(page.Items) != 0 {
			t.Fatal("an item of a mailbox the user left stays hidden")
		}

		// Reading the thread in the mail app reads bob's item, and only bob's.
		f.store.ReadMailItems(context.Background(), f.ws, f.bob, []id.ID{outcome.Deliveries[0].ThreadID})
		if f.items(f.bob) != 0 || f.items(f.ada) != 1 {
			t.Fatal("reading the thread reads the reader's own item only")
		}
		// The badge of the iPhones (no mail screens yet) leaves mail out.
		if badge, err := f.push.BadgeCount(context.Background(), f.ada); err != nil || badge != 0 {
			t.Fatalf("badge %d %v", badge, err)
		}
	})
}

func TestMailThatDoesNotNotify(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newMailFixture(t, database)

		// Spam (DMARC failed): no push, no item.
		f.receive(mailText("ann@sender.test", "spam@sender.test", "", "You won", "Claim it."), true)
		if got := f.pushed(); len(got) != 0 || f.items(f.ada)+f.items(f.bob) != 0 {
			t.Fatalf("spam notified: %v", got)
		}

		// Sent from ada's own mailbox: bob only.
		f.receive(mailText("Ada <ada@one.test>", "own@one.test", "", "Note to the team", "Hi."), false)
		if got := f.pushed(); len(got) != 1 || !strings.HasPrefix(got[0], "bob ") || f.items(f.ada) != 0 {
			t.Fatalf("own send: %v", got)
		}

		// Bulk mail: the inbox item, no push.
		f.receive(mailText("news@sender.test", "bulk@sender.test",
			"List-Unsubscribe: <mailto:unsubscribe@sender.test>\n", "Our December news", "Sale."), false)
		if got := f.pushed(); len(got) != 0 || f.items(f.ada) != 1 {
			t.Fatalf("bulk mail: %v", got)
		}
		f.receive(mailText("news@sender.test", "bulk2@sender.test", "Precedence: bulk\n", "More news", "Sale."), false)
		if got := f.pushed(); len(got) != 0 {
			t.Fatalf("Precedence bulk: %v", got)
		}

		// The Mail switch off: no push for ada, bob still gets it.
		if status, body := f.call("PUT", "/api/v1/notification-preferences", f.adaToken, map[string]any{
			"direct_messages": true, "chat_mentions": true, "thread_replies": true, "channel_messages": true,
			"task_assigned": true, "mentions": true, "mail": false}); status != 200 {
			t.Fatalf("preferences: %d %v", status, body)
		}
		if prefs, err := f.push.Prefs(context.Background(), f.ada); err != nil || prefs.Mail || !prefs.Github {
			t.Fatalf("prefs %+v %v", prefs, err)
		}
		f.receive(mailText("ann@sender.test", "off@sender.test", "", "Hello", "Hi."), false)
		if got := f.pushed(); len(got) != 1 || !strings.HasPrefix(got[0], "bob ") {
			t.Fatalf("the Mail switch off: %v", got)
		}
	})
}

func TestIsBulk(t *testing.T) {
	for raw, want := range map[string]bool{
		"From: a@b.test\r\nList-Unsubscribe: <https://b.test/u>\r\n\r\nHi":       true,
		"From: a@b.test\r\nPrecedence: List\r\n\r\nHi":                           true,
		"From: a@b.test\r\nPrecedence: junk\r\n\r\nHi":                           true,
		"From: a@b.test\r\nSubject: List-Unsubscribe\r\n\r\nList-Unsubscribe: x": false,
		"From: a@b.test\r\n\r\nHi":                                               false,
	} {
		if got := mailstore.IsBulk([]byte(raw)); got != want {
			t.Errorf("IsBulk(%q) = %v", raw, got)
		}
	}
}

// BulkMessage (the PAs' mail checks) adds no-reply senders to IsBulk.
func TestBulkMessage(t *testing.T) {
	plain := []byte("From: a@b.test\r\n\r\nHi")
	for from, want := range map[string]bool{"NoReply@shop.test": true, "no-reply@x.test": true,
		"mailer-daemon@mx.test": true, "carl@sender.test": false, "noreply.team@x.test": false} {
		if got := mailstore.BulkMessage(plain, &mail.Mailbox{Address: from}); got != want {
			t.Errorf("BulkMessage(%q) = %v", from, got)
		}
	}
	if !mailstore.BulkMessage([]byte("Precedence: bulk\r\n\r\nHi"), nil) || mailstore.BulkMessage(plain, nil) {
		t.Error("BulkMessage without a sender")
	}
}

func TestMailNotice(t *testing.T) {
	long := strings.Repeat("word ", 60)
	notice := mailNotice("", "ann@sender.test", "", "  line one\n\nline two  ")
	if notice.Title != "ann@sender.test · Mail" || notice.Body != "(no subject) — line one line two" {
		t.Fatalf("%+v", notice)
	}
	if n := mailNotice("Ann", "", "Hi", long); len([]rune(n.Body)) != bodyChars || !strings.HasSuffix(n.Body, "…") {
		t.Fatalf("a long body is cut: %q", n.Body)
	}
}
