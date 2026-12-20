package push

// Fork: the notices a tab held go to the other browsers only when the user left the tab (Held). The iPhones got
// each one when it came, so Held never pushes to an iPhone again, and a huddle's ring is never pushed late. A chat
// message with nothing to show is not held either (it notifies nobody).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestANoticeAnActiveTabHeldGoesToTheOtherBrowsersWhenTheUserLeftTheTab(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		phones := &fakeDevices{}
		f.push.SetDeviceSender(phones)
		owner := f.owner
		other := testdb.Session(t, database, owner)
		f.subscribe(f.ownerTok, "https://fcm.googleapis.com/fcm/send/this-browser")
		f.subscribe(other, "https://fcm.googleapis.com/fcm/send/other-browser")
		f.device(other, strings.Repeat("ab", 32))
		var thisSession id.ID
		if err := database.Pool().QueryRow("SELECT session_id FROM push_subscriptions WHERE endpoint LIKE '%this-browser'").
			Scan(&thisSession); err != nil {
			t.Fatal(err)
		}
		hub := live.Of(database)
		tab := hub.Connect(f.ws, owner, false, live.DefaultStatus())
		defer hub.Disconnect(f.ws, tab.ID, owner)
		before := time.Now()
		if err := f.push.Notify(ctx, owner, DirectMessages, testNotice()); err != nil {
			t.Fatal(err)
		}
		if len(f.sender.take()) != 0 || len(phones.take()) != 1 {
			t.Fatal("a browser push while a tab is active, or no iPhone push")
		}
		// The user left the tab after the notice came: the tab gives it back once.
		if held := hub.TakeHeld(f.ws, tab.ID, time.Now()); len(held) != 0 {
			t.Fatalf("a notice from before the user left: %s", held)
		}
		if err := f.push.Notify(ctx, owner, DirectMessages, testNotice()); err != nil {
			t.Fatal(err)
		}
		phones.take()
		held := hub.TakeHeld(f.ws, tab.ID, before)
		if len(held) != 1 || len(hub.TakeHeld(f.ws, tab.ID, before)) != 0 {
			t.Fatalf("held %s", held)
		}
		if err := f.push.Held(ctx, owner, thisSession, held); err != nil {
			t.Fatal(err)
		}
		sent := f.sender.take()
		if len(sent) != 1 || !strings.Contains(sent[0].endpoint, "other-browser") || sent[0].payload["url"] != "/chat/1" {
			t.Fatalf("sent %v", sent)
		}
		// The iPhone got it when it came: not again.
		if got := phones.take(); len(got) != 0 {
			t.Fatalf("iPhone pushed twice: %v", got)
		}
		f.exec("INSERT INTO user_status (user_id, presence, updated_at) VALUES ($1, 'dnd', 1)", owner)
		if err := f.push.Held(ctx, owner, thisSession, held); err != nil || len(f.sender.take()) != 0 {
			t.Fatalf("pushed during do not disturb: %v", err)
		}
	})
}

func TestAHeldRingAndAnEmptyMessageAreNotPushedLate(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		phones := &fakeCallPhones{}
		f.push.SetDeviceSender(phones)
		ada, adaTok := f.member("ada")
		f.subscribe(testdb.Session(t, database, ada), "https://fcm.googleapis.com/fcm/send/ada-other")
		f.device(adaTok, strings.Repeat("a1", 32))
		f.call("POST", "/api/v1/push/voip-devices", adaTok, map[string]any{"token": strings.Repeat("a2", 32)})
		adaSession := f.sessionOf(ada)
		dm := f.conversation("dm", "", map[id.ID]string{f.owner: "all", ada: "all"})
		hub := live.Of(database)
		tab := hub.Connect(f.ws, ada, false, live.DefaultStatus())
		defer hub.Disconnect(f.ws, tab.ID, ada)
		before := time.Now()

		// A ring while ada is at the tab: the tab holds it, Held does not push it.
		call := HuddleCall{WorkspaceID: f.ws, ConversationID: dm.conversation, HuddleID: id.New(), FromUserID: f.owner,
			UserIDs: []id.ID{ada}, Until: time.Now().Add(30 * time.Second)}
		if err := f.push.HuddleRingNow(ctx, call); err != nil {
			t.Fatal(err)
		}
		phones.takeCalls()
		phones.take()
		f.sender.take()
		held := hub.TakeHeld(f.ws, tab.ID, before)
		if len(held) != 1 {
			t.Fatalf("held %s", held)
		}
		if err := f.push.Held(ctx, ada, adaSession, held); err != nil {
			t.Fatal(err)
		}
		if len(f.sender.take()) != 0 || len(phones.take()) != 0 || len(phones.takeCalls()) != 0 {
			t.Fatal("a ring pushed late")
		}

		// A message with nothing to show notifies nobody, so no tab holds it.
		if err := f.push.ChatMessageNow(ctx, dm.message(f.owner, "")); err != nil {
			t.Fatal(err)
		}
		if held := hub.TakeHeld(f.ws, tab.ID, before); len(held) != 0 {
			t.Fatalf("held an empty message: %s", held)
		}
		if err := f.push.ChatMessageNow(ctx, dm.message(f.owner, "Hello")); err != nil {
			t.Fatal(err)
		}
		if held := hub.TakeHeld(f.ws, tab.ID, before); len(held) != 1 {
			t.Fatalf("a message with text not held: %s", held)
		}
	})
}
