package push

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// readTags asks the route which of tags are read for the session.
func (f *fixture) readTags(token string, tags ...string) []string {
	f.t.Helper()
	status, body := f.call("POST", "/api/v1/push/notifications/read", token, map[string]any{"tags": tags})
	if status != 200 {
		f.t.Fatalf("read tags %d %v", status, body)
	}
	read := []string{}
	for _, tag := range body.(map[string]any)["read"].([]any) {
		read = append(read, tag.(string))
	}
	return read
}

func TestTheAppLearnsWhichOfItsNotificationsShowWhatIsReadNow(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ada, adaTok := f.member("ada")
		now := timestamp.Now()

		// A conversation with an unread message, and a thread Ada follows with an unread reply.
		general := f.conversation("public", "cleared", map[id.ID]string{ada: "all", f.owner: "all"})
		root := general.message(f.owner, "root")
		f.exec("UPDATE chat_messages SET reply_count = 2 WHERE id = $1", root.ID)
		f.exec("UPDATE chat_conversations SET message_count = 2 WHERE id = $1", general.conversation)
		f.exec("UPDATE chat_members SET read_count = 1 WHERE conversation_id = $1", general.conversation)
		f.exec("INSERT INTO chat_thread_members (root_id, user_id, workspace_id, conversation_id, following, "+
			"read_reply_count) VALUES ($1, $2, $3, $4, 1, 1)", root.ID, ada, f.ws, general.conversation)
		chatTag := "chat:" + general.conversation.String()
		threadTag := chatTag + ":" + root.ID.String()
		// An unread inbox item of Ada's, and the owner's (not Ada's to ask about).
		task := f.task("Ship", false)
		notice := f.notification(ada, "task_assigned", &task)
		owners := f.notification(f.owner, "task_assigned", &task)
		inboxTag, ownersTag := "inbox:"+notice.String(), "inbox:"+owners.String()
		// A mail thread in the Inbox of a mailbox Ada reads, unread.
		mailbox, thread := id.New(), id.New()
		f.exec("INSERT INTO mailboxes (id, workspace_id, kind, name, status, created_at, updated_at) "+
			"VALUES ($1, $2, 'shared', 'Box', 'active', $3, $3)", mailbox, f.ws, now)
		f.exec("INSERT INTO mail_threads (id, workspace_id, mailbox_id, subject, folder, last_message_at, created_at, "+
			"updated_at) VALUES ($1, $2, $3, 'Hi', 'inbox', 100, $4, $4)", thread, f.ws, mailbox, now)
		mailTag := "mail:" + thread.String()
		// A live huddle in the conversation that Ada has not answered.
		huddle := id.New()
		f.exec("INSERT INTO huddles (id, workspace_id, conversation_id, started_by, started_at, usage_at) "+
			"VALUES ($1, $2, $3, $4, $5, $5)", huddle, f.ws, general.conversation, f.owner, now)
		huddleTag := "huddle:" + general.conversation.String()

		all := []string{chatTag, threadTag, inboxTag, ownersTag, mailTag, huddleTag, "test", "chat:nope", "other:" + id.New().String()}
		// The owner's inbox item reads as read for Ada: it is not hers, so her phone may drop it.
		if got := f.readTags(adaTok, all...); !slices.Equal(got, []string{ownersTag}) {
			t.Fatalf("nothing read yet: %v", got)
		}

		f.exec("UPDATE chat_members SET read_count = 2 WHERE conversation_id = $1 AND user_id = $2", general.conversation, ada)
		f.exec("UPDATE chat_thread_members SET read_reply_count = 2 WHERE root_id = $1", root.ID)
		f.exec("UPDATE notifications SET read_at = 1 WHERE id = $1", notice)
		f.exec("INSERT INTO mail_thread_user_state (thread_id, membership_id, last_read_at, starred) "+
			"SELECT $1, id, 100, 0 FROM memberships WHERE workspace_id = $2 AND user_id = $3", thread, f.ws, ada)
		// The huddle still waits for an answer: a read conversation does not clear its ring while it is live.
		if got := f.readTags(adaTok, all...); !slices.Equal(got, []string{chatTag, threadTag, inboxTag, ownersTag, mailTag}) {
			t.Fatalf("read: %v", got)
		}
		// Declined: answered. A huddle that ended unanswered stays until the conversation is read.
		f.exec("INSERT INTO huddle_invites (huddle_id, workspace_id, user_id, invited_by, state, ring_until, created_at) "+
			"VALUES ($1, $2, $3, $4, 'declined', 1, 1)", huddle, f.ws, ada, f.owner)
		if got := f.readTags(adaTok, huddleTag); !slices.Equal(got, []string{huddleTag}) {
			t.Fatalf("declined: %v", got)
		}
		f.exec("DELETE FROM huddles WHERE id = $1", huddle)
		f.exec("UPDATE chat_conversations SET message_count = 3 WHERE id = $1", general.conversation)
		if got := f.readTags(adaTok, huddleTag); len(got) != 0 {
			t.Fatalf("missed and unseen: %v", got)
		}
		f.exec("UPDATE chat_members SET read_count = 3 WHERE conversation_id = $1 AND user_id = $2", general.conversation, ada)
		if got := f.readTags(adaTok, huddleTag); !slices.Equal(got, []string{huddleTag}) {
			t.Fatalf("missed, seen: %v", got)
		}

		// A new message is unread again; a mail moved out of the Inbox is done.
		f.exec("UPDATE chat_conversations SET message_count = 4 WHERE id = $1", general.conversation)
		f.exec("UPDATE mail_threads SET last_message_at = 200 WHERE id = $1", thread)
		if got := f.readTags(adaTok, chatTag, mailTag); len(got) != 0 {
			t.Fatalf("new messages: %v", got)
		}
		f.exec("UPDATE mail_threads SET folder = 'archive' WHERE id = $1", thread)
		if got := f.readTags(adaTok, mailTag); !slices.Equal(got, []string{mailTag}) {
			t.Fatalf("archived: %v", got)
		}

		tags := make([]string, MaxReadTags+1)
		if status, _ := f.call("POST", "/api/v1/push/notifications/read", adaTok, map[string]any{"tags": tags}); status != 422 {
			t.Fatalf("too many: %d", status)
		}
		if status, _ := f.call("POST", "/api/v1/push/notifications/read", "", map[string]any{"tags": []string{}}); status != 401 {
			t.Fatalf("signed out: %d", status)
		}
	})
}

func TestAReadElsewhereSendsTheIphonesABackgroundPushWithTheReadTags(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		phones := &fakeDevices{}
		f.push.SetDeviceSender(phones)
		phone := strings.Repeat("ab", 32)
		f.device(f.ownerTok, phone)
		one := f.conversation("public", "one", map[id.ID]string{f.owner: "all"})
		two := f.conversation("public", "two", map[id.ID]string{f.owner: "all"})
		f.exec("UPDATE chat_conversations SET message_count = 1")
		for _, c := range []chatFixture{one, two} {
			notice := testNotice()
			notice.Tag = "chat:" + c.conversation.String()
			if err := f.push.Notify(ctx, f.owner, DirectMessages, notice); err != nil {
				t.Fatal(err)
			}
		}
		if len(phones.take()) != 2 {
			t.Fatal("no alerts")
		}
		// Nothing read: no background push.
		if err := f.push.clearRead(ctx, f.owner); err != nil || len(phones.takeCleared()) != 0 {
			t.Fatalf("nothing read: %v", err)
		}
		f.exec("UPDATE chat_members SET read_count = 1 WHERE conversation_id = $1", one.conversation)
		if err := f.push.clearRead(ctx, f.owner); err != nil {
			t.Fatal(err)
		}
		got := phones.takeCleared()
		if len(got) != 1 || got[0].token != phone || got[0].user != f.owner ||
			!slices.Equal(got[0].tags, []string{"chat:" + one.conversation.String()}) {
			t.Fatalf("cleared %v", got)
		}
		// Sent once: the next read of something else does not name it again.
		if err := f.push.clearRead(ctx, f.owner); err != nil || len(phones.takeCleared()) != 0 {
			t.Fatalf("again: %v", err)
		}
	})
}

func TestTheBackgroundPushHasNoAlertSoundOrBadge(t *testing.T) {
	user := id.New()
	var payload map[string]any
	if err := json.Unmarshal(ClearedPayload(user, []string{"chat:1"}), &payload); err != nil {
		t.Fatal(err)
	}
	aps := payload["aps"].(map[string]any)
	if len(aps) != 1 || aps["content-available"] != float64(1) || payload["user_id"] != user.String() ||
		payload["cleared"].([]any)[0] != "chat:1" {
		t.Fatalf("payload %v", payload)
	}
}
