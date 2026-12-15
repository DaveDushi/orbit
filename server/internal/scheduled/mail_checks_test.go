package scheduled_test

// The PAs' mail checks (mail_checks.go) on both databases: the personal PA's beat lists only the driver's own
// mailboxes, without bulk mail, once per 12 hours, and only while "Include my mail" is on; the Team PA gives the
// fallback's personal mail in the person's DM; a shared mailbox's mail goes only to a group DM of its readers.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/scheduled"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

type mailFixture struct {
	*teamFixture
	outsider                  id.ID
	ownerBox, memberBox, info id.ID
}

func (f *mailFixture) membership(user id.ID) string {
	f.t.Helper()
	var membership string
	if err := f.database.Pool().QueryRowContext(context.Background(), "SELECT id FROM memberships WHERE workspace_id = $1 "+
		"AND user_id = $2", f.workspace, user).Scan(&membership); err != nil {
		f.t.Fatal(err)
	}
	return membership
}

func (f *mailFixture) mailbox(kind, name string, owner *id.ID, readers ...id.ID) id.ID {
	box, now := id.New(), timestamp.Now()
	var ownerMembership any
	if owner != nil {
		ownerMembership = f.membership(*owner)
	}
	f.exec("INSERT INTO mailboxes (id, workspace_id, kind, name, owner_membership_id, status, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, $5, 'active', $6, $6)", box, f.workspace, kind, name, ownerMembership, now)
	for _, reader := range readers {
		f.exec("INSERT INTO mailbox_members (mailbox_id, membership_id, created_at) VALUES ($1, $2, $3)", box,
			f.membership(reader), now)
	}
	return box
}

// message stores a message of the thread at at: received from sender, or sent (outgoing).
func (f *mailFixture) message(box, thread id.ID, sender, body string, at int64, outgoing, bulk bool) {
	blob, receipt, message := id.New(), id.New(), id.New()
	sha := strings.ReplaceAll(id.New().String()+id.New().String(), "-", "")
	flag := func(b bool) int64 {
		if b {
			return 1
		}
		return 0
	}
	f.exec("INSERT INTO attachment_blobs (id, workspace_id, sha256, byte_size, storage_key, created_at, quarantine_until) "+
		"VALUES ($1, $2, $3, 10, $4, $5, $5)", blob, f.workspace, sha, "mail/"+blob.String(), at)
	f.exec("INSERT INTO mail_receipts (id, workspace_id, source, blob_id, key_version, raw_sha256, size, peer_ip, helo, auth, "+
		"status, received_at, updated_at) VALUES ($1, $2, 'smtp', $3, 1, $4, 10, '127.0.0.1', 'h', '{}', 'ingested', $5, $5)",
		receipt, f.workspace, blob, sha, at)
	f.exec("INSERT INTO mail_messages (id, workspace_id, receipt_id, raw_sha256, from_name, from_addr, subject, received_at, "+
		"snippet, body_text, size, created_at, bulk) VALUES ($1, $2, $3, $4, $5, $6, 's', $7, $8, $8, 10, $7, $9)", message,
		f.workspace, receipt, sha, sender, strings.ToLower(sender)+"@sender.test", at, body, flag(bulk))
	f.exec("INSERT INTO mail_thread_messages (thread_id, message_id, mailbox_id, raw_sha256, created_at, outgoing) "+
		"VALUES ($1, $2, $3, $4, $5, $6)", thread, message, box, sha, at, flag(outgoing))
	column := "last_incoming_at"
	if outgoing {
		column = "last_sent_at"
	}
	f.exec("UPDATE mail_threads SET "+column+" = $1, last_message_at = $1, snippet = $2, message_count = message_count + 1 "+
		"WHERE id = $3", at, body, thread)
}

// thread is a new inbox thread with one received message.
func (f *mailFixture) thread(box id.ID, subject, sender string, at int64, bulk bool) id.ID {
	thread := id.New()
	f.exec("INSERT INTO mail_threads (id, workspace_id, mailbox_id, subject, folder, last_message_at, message_count, "+
		"created_at, updated_at) VALUES ($1, $2, $3, $4, 'inbox', $5, 0, $5, $5)", thread, f.workspace, box, subject, at)
	f.message(box, thread, sender, "About "+subject, at, false, bulk)
	return thread
}

func newMailFixture(t *testing.T, database *db.Database) *mailFixture {
	f := &mailFixture{teamFixture: newTeamFixture(t, database)}
	f.outsider = testdb.User(t, database, "outsider@example.com")
	testdb.Member(t, database, f.workspace, f.outsider, "member")
	f.ownerBox = f.mailbox("personal", "David", &f.owner, f.owner)
	f.memberBox = f.mailbox("personal", "Rachel", &f.member, f.member)
	f.info = f.mailbox("shared", "Wellrox Info", nil, f.owner, f.member)
	return f
}

// beat runs agentID's heartbeat for user now and returns its context.
func (f *mailFixture) beat(agentID string, user id.ID, at int64) string {
	f.t.Helper()
	ctx := context.Background()
	for _, input := range f.pending() {
		f.ack(input["message_id"].(string))
	}
	f.exec("UPDATE agent_wake_runs SET status = 'quiet' WHERE status = 'started'")
	f.exec("UPDATE agent_heartbeats SET next_beat_at = $1 WHERE agent_user_id = $2 AND user_id = $3", at, agentID, user)
	if round, err := f.runner.RunDue(ctx, at); err != nil || round.WakesStarted < 1 {
		f.t.Fatalf("beat: %+v %v", round, err)
	}
	var text string
	if err := f.database.Pool().QueryRowContext(ctx, "SELECT context FROM agent_wake_runs WHERE agent_user_id = $1 "+
		"AND user_id = $2 AND team = 0 ORDER BY started_at DESC LIMIT 1", agentID, user).Scan(&text); err != nil {
		f.t.Fatal(err)
	}
	return text
}

func TestThePersonalPAsBeatListsOnlyTheDriversOwnMailWithoutBulkOrDoubleNudges(t *testing.T) {
	testdb.EachBackendNamed(t, "go_pa_mail_personal_", func(t *testing.T, database *db.Database) {
		f := newMailFixture(t, database)
		ctx := context.Background()
		now := time.Now().UnixMilli()
		hour := time.Hour.Milliseconds()
		quote := f.thread(f.ownerBox, "Quote request", "Carl", now-6*hour, false)
		lead := f.thread(f.ownerBox, "New lead", "Lena", now-hour, false)
		news := f.thread(f.ownerBox, "Weekly news", "Shop", now-6*hour, true)
		promised := f.thread(f.ownerBox, "Invoice question", "Ivan", now-72*hour, false)
		f.message(f.ownerBox, promised, "David", "Thanks, I'll get back to you on Friday.", now-48*hour, true, false)
		answered := f.thread(f.ownerBox, "Lunch", "Leo", now-10*hour, false)
		f.message(f.ownerBox, answered, "David", "Sounds good.", now-9*hour, true, false)
		spam := f.thread(f.ownerBox, "You won", "Spammer", now-6*hour, false)
		f.exec("UPDATE mail_threads SET folder = 'spam' WHERE id = $1", spam)
		rachels := f.thread(f.memberBox, "Rachel private", "Rita", now-6*hour, false)
		shared := f.thread(f.info, "Order question", "Olga", now-6*hour, false)
		f.used(f.owner, now-hour)
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now); err != nil {
			t.Fatal(err)
		}
		f.setThread("idle")

		text := f.beat(f.bot, f.owner, now)
		for _, want := range []id.ID{quote, lead, promised} {
			if !strings.Contains(text, "[mail:"+want.String()+"]") {
				t.Fatalf("missing %v: %s", want, text)
			}
		}
		for _, unwanted := range []id.ID{news, answered, spam, rachels, shared} {
			if strings.Contains(text, unwanted.String()) {
				t.Fatalf("listed %v: %s", unwanted, text)
			}
		}
		if !strings.Contains(text, "/mail/t/"+quote.String()) || !strings.Contains(text, "from Carl <carl@sender.test>") {
			t.Fatalf("quote line: %s", text)
		}

		// The check acted on the quote: it is in the shared log, and no beat lists it again for 12 hours.
		var run string
		_ = database.Pool().QueryRowContext(ctx, "SELECT id FROM agent_wake_runs WHERE user_id = $1 ORDER BY started_at DESC "+
			"LIMIT 1", f.owner).Scan(&run)
		if status, _ := call(t, f.server, "PUT", "/api/internal/agent/wake-runs/"+run+"/triage", approvalSecret,
			map[string]any{"model": "m", "act": true, "tokens": 1, "invalid": false,
				"items": []string{"mail:" + quote.String()}}); status != 204 {
			t.Fatalf("triage: %d", status)
		}
		if n := f.count("SELECT COUNT(*) FROM agent_nudges WHERE item = $1 AND user_id = $2", "mail:"+quote.String(),
			f.owner); n != 1 {
			t.Fatalf("mail nudge: %d", n)
		}
		text = f.beat(f.bot, f.owner, now+hour)
		if strings.Contains(text, quote.String()) || !strings.Contains(text, lead.String()) {
			t.Fatalf("after the nudge: %s", text)
		}

		// "Include my mail" off: no mail at all.
		status, body := call(t, f.server, "PUT", f.ws+"/agent-heartbeats/"+f.bot, f.ownerToken,
			map[string]any{"include_mail": false})
		if status != 200 || body["include_mail"] != false || body["enabled"] != true {
			t.Fatalf("switch: %d %v", status, body)
		}
		if text = f.beat(f.bot, f.owner, now+2*hour); strings.Contains(text, "[mail:") {
			t.Fatalf("mail off: %s", text)
		}
	})
}

func TestTheTeamPAGivesMailOnlyAsTheFallbackPAInThePersonsDM(t *testing.T) {
	testdb.EachBackendNamed(t, "go_pa_mail_fallback_", func(t *testing.T, database *db.Database) {
		f := newMailFixture(t, database)
		ctx := context.Background()
		now := time.Now().UnixMilli()
		hour := time.Hour.Milliseconds()
		davids := f.thread(f.ownerBox, "David private", "Dan", now-6*hour, false)
		rachels := f.thread(f.memberBox, "Rachel private", "Rita", now-6*hour, false)
		shared := f.thread(f.info, "Order question", "Olga", now-6*hour, false)
		f.used(f.owner, now-hour)
		f.used(f.member, now-hour)
		f.setTeamPA(1)
		f.exec("UPDATE agent_team_pa SET next_beat_at = NULL")
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now); err != nil {
			t.Fatal(err)
		}
		f.setThread("idle")
		// Rachel has no ChatGPT: Nora is her personal PA and gives her own mail only.
		text := f.beat(f.nora.String(), f.member, now)
		if !strings.Contains(text, rachels.String()) || strings.Contains(text, davids.String()) ||
			strings.Contains(text, shared.String()) {
			t.Fatalf("nora for rachel: %s", text)
		}
		var conversation, kind string
		var members int64
		_ = database.Pool().QueryRowContext(ctx, "SELECT i.conversation_id, c.kind, (SELECT COUNT(*) FROM chat_members m "+
			"WHERE m.conversation_id = c.id) FROM agent_wake_runs w JOIN agent_inputs i ON i.message_id = w.id "+
			"JOIN chat_conversations c ON c.id = i.conversation_id WHERE w.user_id = $1 ORDER BY w.started_at DESC LIMIT 1",
			f.member).Scan(&conversation, &kind, &members)
		if kind != "dm" || members != 2 {
			t.Fatalf("rachel's beat place: %s %d", kind, members)
		}
		// David also turns Nora's heartbeat on: Donna is his personal PA, so Nora's beat has no mail of his.
		if status, body := call(t, f.server, "PUT", f.ws+"/agent-heartbeats/"+f.nora.String(), f.ownerToken,
			map[string]any{"enabled": true}); status != 200 {
			t.Fatalf("nora for david: %d %v", status, body)
		}
		if text := f.beat(f.nora.String(), f.owner, now+hour); strings.Contains(text, "[mail:") {
			t.Fatalf("nora's beat for david: %s", text)
		}
	})
}

func TestASharedMailboxsMailGoesOnlyToAGroupDMOfItsReaders(t *testing.T) {
	testdb.EachBackendNamed(t, "go_pa_mail_shared_", func(t *testing.T, database *db.Database) {
		f := newMailFixture(t, database)
		ctx := context.Background()
		now := time.Now().UnixMilli()
		hour := time.Hour.Milliseconds()
		order := f.thread(f.info, "Order question", "Olga", now-50*hour, false)
		promo := f.thread(f.info, "Big sale", "Shop", now-6*hour, true)
		davids := f.thread(f.ownerBox, "David private", "Dan", now-6*hour, false)
		// Rachel read the order question and did not answer.
		f.exec("INSERT INTO mail_thread_user_state (thread_id, membership_id, last_read_at) VALUES ($1, $2, $3)", order,
			f.membership(f.member), now-hour)
		f.setTeamPA(1)
		f.setThread("idle")
		for _, input := range f.pending() {
			f.ack(input["message_id"].(string))
		}
		f.exec("UPDATE agent_team_pa SET next_beat_at = $1", now-1000)
		round, err := f.runner.RunDue(ctx, now)
		if err != nil || round.WakesStarted != 2 {
			t.Fatalf("team beat: %+v %v", round, err)
		}
		var teamText, mailText string
		var mailConversation string
		for _, input := range f.pending() {
			wake := input["wake"].(map[string]any)
			switch wake["kind"] {
			case "team":
				teamText = input["body"].(string)
				if input["conversation_id"] != f.general {
					t.Fatalf("team beat place: %v", input)
				}
			case "mail":
				mailText = input["body"].(string)
				mailConversation = input["conversation_id"].(string)
			default:
				t.Fatalf("input: %v", input)
			}
		}
		// The team channel gets no mail; the mail beat lists the shared mailbox only, without bulk mail.
		if strings.Contains(teamText, order.String()) || strings.Contains(teamText, "Order question") {
			t.Fatalf("team channel context: %s", teamText)
		}
		if !strings.Contains(mailText, "[mail:"+order.String()+"]") || !strings.Contains(mailText, "read by member@example.com") ||
			strings.Contains(mailText, promo.String()) || strings.Contains(mailText, davids.String()) {
			t.Fatalf("mail beat context: %s", mailText)
		}
		// Its place: a group DM of David, Rachel and Nora, never the outsider.
		var kind string
		_ = database.Pool().QueryRowContext(ctx, "SELECT kind FROM chat_conversations WHERE id = $1", mailConversation).
			Scan(&kind)
		if kind != "dm" || f.count("SELECT COUNT(*) FROM chat_members WHERE conversation_id = $1", mailConversation) != 3 ||
			f.count("SELECT COUNT(*) FROM chat_members WHERE conversation_id = $1 AND user_id IN ($2, $3, $4)",
				mailConversation, f.owner, f.member, f.nora) != 3 {
			t.Fatalf("mail beat place: %s", kind)
		}
		mailPlace := id.MustParse(mailConversation)
		if problem, err := scheduled.MailTargetProblem(ctx, database.Pool(), f.workspace, f.info, mailPlace); err != nil ||
			problem != "" {
			t.Fatalf("readers' dm: %q %v", problem, err)
		}
		// A channel, or a DM with someone who does not read the mailbox, is refused.
		if problem, _ := scheduled.MailTargetProblem(ctx, database.Pool(), f.workspace, f.info,
			id.MustParse(f.general)); problem == "" {
			t.Fatal("the team channel was allowed")
		}
		status, body := call(t, f.server, "POST", f.ws+"/chat/dms", f.ownerToken, map[string]any{
			"user_ids": []string{f.member.String(), f.outsider.String()}})
		if status != 200 && status != 201 {
			t.Fatalf("dm: %d %v", status, body)
		}
		withOutsider := id.MustParse(body["result"].(map[string]any)["id"].(string))
		if problem, _ := scheduled.MailTargetProblem(ctx, database.Pool(), f.workspace, f.info, withOutsider); problem == "" {
			t.Fatal("a dm with a non-reader was allowed")
		}

		// The mail beat's run cannot post its mail anywhere else.
		f.exec(`UPDATE agent_profiles SET tools = '["send_direct_message","post_in_channel"]' WHERE user_id = $1`, f.nora)
		key := agent.AgentThreadKey(&f.nora, mailPlace)
		if code, _ := call(t, f.server, "PUT", "/api/internal/agent/threads/"+key.String(), approvalSecret, map[string]any{
			"workspace_id": f.workspace, "conversation_id": mailPlace, "root_message_id": nil, "status": "running",
			"driver_user_id": f.owner, "waiting_for_user_id": nil, "agent_user_id": f.nora}); code != 204 {
			t.Fatalf("thread: %d", code)
		}
		status, session := call(t, f.server, "POST", "/api/internal/agent/sessions", approvalSecret, map[string]any{
			"user_id": f.owner, "workspace_id": f.workspace, "agent_user_id": f.nora, "thread_key": key})
		if status != 200 {
			t.Fatalf("session: %d %v", status, session)
		}
		token := session["token"].(string)
		for _, tool := range []struct{ path, name, target string }{
			{"/agent-tools/post", "post_in_channel", "channel"}, {"/agent-tools/message", "send_direct_message", "to"}} {
			status, answer := call(t, f.server, "POST", f.ws+tool.path, token, map[string]any{"tool": tool.name,
				tool.target: f.general, "text": "Order question from Olga", "call_id": id.New().String(),
				"conversation_id": mailPlace, "root_message_id": nil})
			if status != 200 || answer["status"] != "refused" || !strings.Contains(answer["detail"].(string), "readers only") {
				t.Fatalf("%s: %d %v", tool.name, status, answer)
			}
		}
		// Once per mailbox: while the mail beat goes, the next team beat starts no second one.
		f.exec("UPDATE agent_wake_runs SET status = 'quiet' WHERE mailbox_id IS NULL")
		f.exec("UPDATE agent_team_pa SET next_beat_at = $1", now+1000)
		if round, err := f.runner.RunDue(ctx, now+2000); err != nil || round.WakesStarted != 1 {
			t.Fatalf("second team beat: %+v %v", round, err)
		}
	})
}
