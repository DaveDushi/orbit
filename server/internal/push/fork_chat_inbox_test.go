package push

// Fork: every chat message that notifies a member also lists it in the member's inbox (one item for each DM or
// thread, a mention as its own item), and a reply in a thread is titled and tagged as one.

import (
	"context"
	"fmt"
	"testing"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/tasks"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestAChatMessageThatNotifiesListsOneInboxItem(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		ada, adaTok := f.member("ada")
		bob, bobTok := f.member("bob")
		guest := testdb.User(t, database, "guest@example.com")
		testdb.Member(t, database, f.ws, guest, "guest")
		endpoint := func(userID id.ID) string { return "https://fcm.googleapis.com/fcm/send/" + userID.String() }
		f.subscribe(adaTok, endpoint(ada))
		f.subscribe(bobTok, endpoint(bob))
		send := func(message *chat.MessageRecord) []sent {
			t.Helper()
			if err := f.push.ChatMessageNow(ctx, message); err != nil {
				t.Fatal(err)
			}
			return f.sender.take()
		}
		// "kind message root read" of a user's inbox items, oldest first.
		items := func(userID id.ID) []string {
			t.Helper()
			rows, err := database.Pool().QueryContext(ctx, "SELECT kind, chat_message_id, "+
				"COALESCE(chat_thread_root_id, '-'), CASE WHEN read_at IS NULL THEN 0 ELSE 1 END, "+
				"CASE WHEN pushed_at IS NULL THEN 0 ELSE 1 END FROM notifications "+
				"WHERE recipient_user_id = $1 ORDER BY created_at, id", userID)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			out := []string{}
			for rows.Next() {
				var kind, message, root string
				var read, pushed int64
				if err := rows.Scan(&kind, &message, &root, &read, &pushed); err != nil {
					t.Fatal(err)
				}
				if pushed != 1 {
					t.Fatalf("an inbox item of a chat message waits for the inbox push: %s %s", kind, message)
				}
				out = append(out, fmt.Sprintf("%s %s %s %d", kind, message, root, read))
			}
			return out
		}
		equal := func(what string, got []string, want ...string) {
			t.Helper()
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("%s: %v, want %v", what, got, want)
			}
		}

		// A DM: one item, which each new message moves up and makes unread again.
		dm := f.conversation("dm", "", map[id.ID]string{f.owner: "all", ada: "all"})
		first := dm.message(f.owner, "first")
		send(first)
		equal("the DM's item", items(ada), fmt.Sprintf("chat_message %s - 0", first.ID))
		f.exec("UPDATE notifications SET read_at = 1 WHERE recipient_user_id = $1", ada)
		second := dm.message(f.owner, "second")
		send(second)
		equal("the DM's item after a second message", items(ada), fmt.Sprintf("chat_message %s - 0", second.ID))
		equal("the author's items", items(f.owner))

		// A channel: a plain message lists nothing (bob gets every message pushed: "all"); a mention is its own item.
		general := f.conversation("public", "town", map[id.ID]string{f.owner: "mentions", ada: "mentions", bob: "all",
			guest: "mentions"})
		if sent := send(general.message(f.owner, "hello")); len(sent) != 1 {
			t.Fatalf("plain: %v", sent)
		}
		equal("bob after a plain message", items(bob))
		mention := general.message(f.owner, fmt.Sprintf("<@%s> <@%s>", ada, guest), ada, guest)
		send(mention)
		equal("ada after a mention", items(ada)[1:], fmt.Sprintf("chat_mentioned %s - 0", mention.ID))
		equal("a guest has no inbox", items(guest))

		// A reply in a thread ada follows: one item for the thread, opened at the thread; titled and tagged as a
		// thread's. Bob is mentioned in it and does not follow: a mention item in the thread.
		root := general.message(ada, "root")
		f.exec("INSERT INTO chat_thread_members (root_id, user_id, workspace_id, conversation_id, following) "+
			"VALUES ($1, $2, $3, $4, 1)", root.ID, ada, f.ws, general.conversation)
		reply := general.message(f.owner, fmt.Sprintf("<@%s> reply", bob), bob)
		reply.ThreadRootID = &root.ID
		sent := send(reply)
		thread := fmt.Sprintf("chat:%s:%s", general.conversation, root.ID)
		if payload := f.pushedTo(endpoint(ada), sent); payload["title"] != "Owner in #town · thread" || payload["tag"] != thread {
			t.Fatalf("the thread's push: %v", sent)
		}
		equal("ada after the reply", items(ada)[2:], fmt.Sprintf("chat_message %s %s 0", reply.ID, root.ID))
		equal("bob after the reply", items(bob), fmt.Sprintf("chat_mentioned %s %s 0", reply.ID, root.ID))
		again := general.message(f.owner, "again")
		again.ThreadRootID = &root.ID
		send(again)
		equal("ada after a second reply", items(ada)[2:], fmt.Sprintf("chat_message %s %s 0", again.ID, root.ID))

		// Muted: no push, no item.
		f.exec("UPDATE chat_members SET notify = 'muted' WHERE user_id = $1 AND conversation_id = $2", ada, dm.conversation)
		send(dm.message(f.owner, "third"))
		equal("ada's DM item while muted", items(ada)[:1], fmt.Sprintf("chat_message %s - 0", second.ID))

		// The list has them only for a client that asks (an iPhone app built before them would show an unknown kind);
		// the thread item names its thread.
		store := tasks.NewStore(database)
		older, err := store.Notifications(ctx, f.ws, ada, false, nil, 50)
		if err != nil || len(older.Items) != 1 || older.Items[0].Kind != "chat_mentioned" {
			t.Fatalf("the list without chat_messages: %+v %v", older, err)
		}
		newer, err := store.NotificationsWith(ctx, f.ws, ada, false, true, false, nil, 50)
		if err != nil || len(newer.Items) != 3 || newer.Items[0].ChatThreadRootID == nil || *newer.Items[0].ChatThreadRootID != root.ID {
			t.Fatalf("the list with chat_messages: %+v %v", newer, err)
		}

		// The items were pushed with the message: the inbox pass sends nothing more.
		if _, err := f.push.PushInbox(ctx); err != nil {
			t.Fatal(err)
		}
		if sent := f.sender.take(); len(sent) != 0 {
			t.Fatalf("the inbox pass pushed again: %v", sent)
		}
	})
}
