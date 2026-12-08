package chat_test

// Fork: a send tried again notifies once, and a thread's inbox items are read with the thread, not with the channel.

import (
	"net/http"
	"sync"
	"testing"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

func TestASendTriedAgainWithItsNonceIsPushedOnce(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		var mu sync.Mutex
		pushed := map[string]int{}
		defaultPush := chat.PushChatMessage
		chat.PushChatMessage = func(_ *db.Database, message *chat.MessageRecord) {
			mu.Lock()
			defer mu.Unlock()
			pushed[message.ID.String()]++
		}
		t.Cleanup(func() { chat.PushChatMessage = defaultPush })
		w, owner := newWorld(t, database)
		general := a2General(owner)
		request := map[string]any{"body": "hello", "nonce": "retry-1"}
		first := result(owner.must(http.StatusOK, "POST", "/chat/conversations/"+general+"/messages", request))
		again := result(owner.must(http.StatusOK, "POST", "/chat/conversations/"+general+"/messages", request))
		a2Equal(t, "the same message", again["id"], first["id"])
		a2Equal(t, "pushes", pushed[first["id"].(string)], 1)

		// The agent's send (a sidecar that tries again after a lost answer) too.
		agentChat := chat.NewAgentChat(chat.NewStore(database))
		input := chat.SendInput{ConversationID: id.MustParse(general), Body: "answer", Nonce: "agent:1"}
		sent, err := agentChat.Send(t.Context(), w.workspace, owner.id, input, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := agentChat.Send(t.Context(), w.workspace, owner.id, input, true); err != nil {
			t.Fatal(err)
		}
		a2Equal(t, "agent pushes", pushed[sent.ID.String()], 1)
	})
}

func TestAThreadsInboxItemsAreReadWithTheThreadNotWithTheChannel(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		ada := w.join("ada", "member")
		general := a2General(owner)
		root := owner.send(general, "root")["id"].(string)
		reply := owner.send(general, "reply", map[string]any{"thread_root_id": root})["id"].(string)
		main := owner.send(general, "main")["id"].(string)
		now := timestamp.Now()
		item := func(kind, message string, rootID any) {
			a2Exec(t, database, "INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_user_id, kind, "+
				"chat_conversation_id, chat_message_id, chat_thread_root_id, dedupe_key, created_at, pushed_at) "+
				"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)", id.New(), w.workspace, ada.id, owner.id, kind,
				general, message, rootID, id.New().String(), now)
		}
		item("chat_message", reply, root)
		item("chat_mentioned", main, nil)
		unread := func() int64 {
			return a2Scalar(t, database, "SELECT count(*) FROM notifications WHERE recipient_user_id = $1 AND read_at IS NULL", ada.id)
		}
		// The channel's read clears its own mention, not the reply that shows only in the thread.
		ada.must(http.StatusOK, "POST", "/chat/conversations/"+general+"/read", nil)
		a2Equal(t, "unread after the channel's read", unread(), int64(1))
		ada.must(http.StatusOK, "POST", "/chat/threads/"+root+"/read", nil)
		a2Equal(t, "unread after the thread's read", unread(), int64(0))
	})
}
