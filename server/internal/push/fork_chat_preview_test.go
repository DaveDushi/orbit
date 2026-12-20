package push

// Fork: a chat push shows readable text: no Markdown marks, a label for a card, and no push at all for a message
// with nothing to show (an agent's empty answer with only its activity showed on the iPhone as an empty alert).

import (
	"context"
	"testing"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

func TestAChatPushShowsPlainTextAndNeverAnEmptyAlert(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		ada, adaTok := f.member("ada")
		endpoint := "https://fcm.googleapis.com/fcm/send/" + ada.String()
		f.subscribe(adaTok, endpoint)
		dm := f.conversation("dm", "", map[id.ID]string{f.owner: "all", ada: "all"})
		// The message of ada's one inbox item of the DM.
		inboxItem := func() string {
			t.Helper()
			var message string
			if err := database.Pool().QueryRowContext(ctx, "SELECT chat_message_id FROM notifications "+
				"WHERE recipient_user_id = $1", ada).Scan(&message); err != nil {
				t.Fatal(err)
			}
			return message
		}
		body := func(message *chat.MessageRecord) any {
			t.Helper()
			if err := f.push.ChatMessageNow(ctx, message); err != nil {
				t.Fatal(err)
			}
			payload := f.pushedTo(endpoint, f.sender.take())
			if payload == nil {
				return nil
			}
			return payload["body"]
		}

		markdown := dm.message(f.owner, "⚡ **Amazon exceptions**\n\n## Done\n- moved [#6953](https://example.com/6953) to `WTI`")
		if got := body(markdown); got != "⚡ Amazon exceptions Done moved #6953 to WTI" {
			t.Fatalf("the Markdown message's push: %v", got)
		}
		if got := body(dm.message(f.owner, "#general is busy")); got != "#general is busy" {
			t.Fatalf("a line that starts with a channel name: %v", got)
		}

		activity := []chat.MessageBlock{{Value: chat.ActivityBlock{Status: "done"}}}
		card := dm.message(f.owner, "")
		card.Blocks = &[]chat.MessageBlock{activity[0], {Value: chat.UiBlock{}}}
		if got := body(card); got != "Sent a card" {
			t.Fatalf("a card's push: %v", got)
		}

		for _, text := range []string{"", "  **  **  "} {
			empty := dm.message(f.owner, text)
			empty.Blocks = &activity
			if got := body(empty); got != nil {
				t.Fatalf("a message with nothing to show was pushed: %q", got)
			}
		}
		if inboxItem() != card.ID.String() {
			t.Fatal("a message with nothing to show moved the inbox item")
		}
	})
}
