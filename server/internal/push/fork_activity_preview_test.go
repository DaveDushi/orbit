package push

// Fork (UX audit 2026-12-28): an Activity item of a chat message shows the start of the message, only while the
// recipient may read it under the chat rules: not once they blocked its author, the message is deleted, or they left
// the private channel (also not on the item that mark-read returns, which skips the list's filters).

import (
	"context"
	"fmt"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

func TestAChatItemPreviewsItsMessageOnlyWhileTheRecipientReadsIt(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		ada, _ := f.member("ada")
		store := tasks.NewStore(database)
		preview := func(what string) *string {
			t.Helper()
			page, err := store.NotificationsWith(ctx, f.ws, ada, false, true, false, nil, 50)
			if err != nil || len(page.Items) == 0 {
				t.Fatalf("%s: %+v %v", what, page, err)
			}
			return page.Items[0].ChatPreview
		}
		expect := func(what string, got *string, want string) {
			t.Helper()
			text := "<nil>"
			if got != nil {
				text = *got
			}
			if text != want {
				t.Fatalf("%s: %q, want %q", what, text, want)
			}
		}

		dm := f.conversation("dm", "", map[id.ID]string{f.owner: "all", ada: "all"})
		body := fmt.Sprintf("hello <@%s> **there**", ada)
		message := dm.message(f.owner, body, ada)
		if err := f.push.ChatMessageNow(ctx, message); err != nil {
			t.Fatal(err)
		}
		expect("a DM", preview("a DM"), body)

		f.exec("INSERT INTO user_blocks (blocker_id, blocked_id, created_at) VALUES ($1, $2, $3)", ada, f.owner, timestamp.Now())
		expect("a blocked author", preview("a blocked author"), "<nil>")
		f.exec("DELETE FROM user_blocks WHERE blocker_id = $1", ada)
		f.exec("UPDATE chat_messages SET deleted_at = $1 WHERE id = $2", timestamp.Now(), message.ID)
		expect("a deleted message", preview("a deleted message"), "<nil>")

		secret := f.conversation("private", "secret", map[id.ID]string{f.owner: "all", ada: "mentions"})
		mention := secret.message(f.owner, fmt.Sprintf("<@%s> the plan", ada), ada)
		if err := f.push.ChatMessageNow(ctx, mention); err != nil {
			t.Fatal(err)
		}
		expect("a private channel's mention", preview("a private channel's mention"), fmt.Sprintf("<@%s> the plan", ada))
		var itemID id.ID
		if err := database.Pool().QueryRowContext(ctx, "SELECT id FROM notifications WHERE recipient_user_id = $1 "+
			"AND chat_message_id = $2", ada, mention.ID).Scan(&itemID); err != nil {
			t.Fatal(err)
		}
		f.exec("DELETE FROM chat_members WHERE conversation_id = $1 AND user_id = $2", secret.conversation, ada)
		read, err := store.MarkNotificationRead(ctx, f.ws, ada, itemID, timestamp.Now())
		if err != nil {
			t.Fatal(err)
		}
		expect("mark-read after leaving the channel", read.ChatPreview, "<nil>")
	})
}
