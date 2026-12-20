package chat_test

// Fork: the notices a tab held go to PushHeld when the user leaves the tab (an activity frame with absent_ms) and
// is at no other tab; while another tab is active, nothing goes.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

func TestHeldNoticesGoWhenTheUserLeftTheLastActiveTab(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		type pushed struct {
			userID, sessionID id.ID
			events            []json.RawMessage
		}
		calls := make(chan pushed, 4)
		before := chat.PushHeld
		chat.PushHeld = func(_ *db.Database, userID, sessionID id.ID, events []json.RawMessage) {
			calls <- pushed{userID, sessionID, events}
		}
		t.Cleanup(func() { chat.PushHeld = before })
		var session id.ID
		if err := database.Pool().QueryRow("SELECT id FROM sessions WHERE user_id = $1", owner.id).Scan(&session); err != nil {
			t.Fatal(err)
		}

		a, b := lvOpen(owner, ""), lvOpen(owner, "")
		a.hello()
		b.hello()
		hub := live.Of(w.database)
		if !hub.SignalActiveAndHold(owner.id, "notify", map[string]any{"n": 1}) {
			t.Fatal("no active tab")
		}
		a.drain()
		b.drain()
		// Tab a goes away; tab b is still active: nothing goes.
		a.send(map[string]any{"type": "activity", "idle": false, "away": true, "absent_ms": 60_000})
		select {
		case got := <-calls:
			t.Fatalf("pushed while another tab is active: %+v", got)
		case <-time.After(500 * time.Millisecond):
		}
		// Only tab b is active now: it holds the second one too. It goes idle: both go, once.
		hub.SignalActiveAndHold(owner.id, "notify", map[string]any{"n": 2})
		b.send(map[string]any{"type": "activity", "idle": true, "away": false, "absent_ms": 60_000})
		select {
		case got := <-calls:
			if got.userID != owner.id || got.sessionID != session || len(got.events) != 2 ||
				string(got.events[0]) != `{"n":1}` || string(got.events[1]) != `{"n":2}` {
				t.Fatalf("pushed %+v", got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("nothing pushed after the user left the last active tab")
		}
		// Without absent_ms (an older client), nothing goes.
		b.send(map[string]any{"type": "activity", "idle": false, "away": false})
		hub.SignalActiveAndHold(owner.id, "notify", map[string]any{"n": 3})
		b.send(map[string]any{"type": "activity", "idle": true, "away": false})
		select {
		case got := <-calls:
			t.Fatalf("pushed without absent_ms: %+v", got)
		case <-time.After(500 * time.Millisecond):
		}
	})
}
