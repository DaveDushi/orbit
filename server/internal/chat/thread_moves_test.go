package chat_test

// thread_moves_test.go: Move into thread, its Undo, its rules and the related-messages check (thread_moves.go).

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

func moveBody(root string, messages ...map[string]any) map[string]any {
	ids := []string{}
	for _, m := range messages {
		ids = append(ids, m["id"].(string))
	}
	return map[string]any{"root_id": root, "message_ids": ids}
}

func itemIDs(items []any) []string {
	out := []string{}
	for _, item := range items {
		out = append(out, item.(map[string]any)["id"].(string))
	}
	return out
}

func TestMoveIntoThreadKeepsTheMessageAndItsCounters(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		scott := w.join("scott", "member")
		eve := w.join("eve", "member")
		channel := owner.channel("ops", "public", scott, eve)

		mine := owner.send(channel, "We should ship on Friday")
		first := scott.send(channel, "Friday works, <@"+eve.id.String()+"> can you check the build?")
		other := eve.send(channel, "Lunch anyone?")
		second := scott.send(channel, "And the release notes are ready")
		owner.must(http.StatusOK, "PUT", "/chat/messages/"+first["id"].(string)+"/reactions/%F0%9F%91%8D", nil)
		assertCountersExact(t, database, "before the move")

		eveSocket := lvOpen(eve, "")
		eveSocket.hello()
		written := scott.must(http.StatusOK, "POST", "/chat/conversations/"+channel+"/thread-moves",
			moveBody(mine["id"].(string), second, first))
		root := result(written)
		if num(root, "reply_count") != 2 || root["id"] != mine["id"] {
			t.Fatalf("root after the move: %v", root)
		}
		assertCountersExact(t, database, "the move")

		// The main list lost them, the thread has them in their original order, with their reactions and the mark.
		main := owner.must(http.StatusOK, "GET", "/chat/conversations/"+channel+"/messages", nil)
		if ids := itemIDs(main["items"].([]any)); slices.Contains(ids, first["id"].(string)) ||
			slices.Contains(ids, second["id"].(string)) || !slices.Contains(ids, other["id"].(string)) {
			t.Fatalf("main list after the move: %v", ids)
		}
		thread := owner.must(http.StatusOK, "GET", "/chat/threads/"+mine["id"].(string), nil)
		replies := thread["items"].([]any)
		if ids := itemIDs(replies); !slices.Equal(ids, []string{first["id"].(string), second["id"].(string)}) {
			t.Fatalf("thread after the move: %v", ids)
		}
		reply := replies[0].(map[string]any)
		moved, _ := reply["moved"].(map[string]any)
		if reply["author_id"] != scott.id.String() || reply["created_at"] != first["created_at"] ||
			len(reply["reactions"].([]any)) != 1 || moved == nil || moved["by"] != scott.id.String() {
			t.Fatalf("moved message: %v", reply)
		}

		// Everyone's clients get the move: out of the main list, into the thread, the root's new summary.
		var types []string
		for _, frame := range eveSocket.drain() {
			event, _ := frame["event"].(map[string]any)
			if frame["topic"] == "chat" {
				types = append(types, event["type"].(string))
			}
		}
		for _, want := range []string{"message.deleted", "message.created", "message.updated"} {
			if !slices.Contains(types, want) {
				t.Fatalf("eve's events %v lack %s", types, want)
			}
		}

		// The authors follow the thread; the move notified nobody.
		for _, u := range []user{owner, scott} {
			state := u.must(http.StatusOK, "GET", "/chat/threads/"+mine["id"].(string), nil)["state"].(map[string]any)
			if state["following"] != true || num(state, "unread_replies") != 0 {
				t.Fatalf("thread state of %s: %v", u.id, state)
			}
		}
		var pushes int
		if err := database.Pool().QueryRow("SELECT COUNT(*) FROM notifications WHERE chat_thread_root_id = $1",
			mine["id"]).Scan(&pushes); err != nil || pushes != 0 {
			t.Fatalf("notifications of the thread: %d %v", pushes, err)
		}
		var audits int
		if err := database.Pool().QueryRow("SELECT COUNT(*) FROM audit_events WHERE action = 'chat_message.moved_to_thread'").
			Scan(&audits); err != nil || audits != 1 {
			t.Fatalf("audit rows: %d %v", audits, err)
		}

		// Undo puts both back in the main list at their time; the root has no thread again.
		scott.must(http.StatusOK, "POST", "/chat/conversations/"+channel+"/thread-moves/undo",
			map[string]any{"message_ids": []string{first["id"].(string), second["id"].(string)}})
		assertCountersExact(t, database, "the undo")
		main = owner.must(http.StatusOK, "GET", "/chat/conversations/"+channel+"/messages", nil)
		ids := itemIDs(main["items"].([]any))
		if !slices.Equal(ids[len(ids)-4:], []string{mine["id"].(string), first["id"].(string),
			other["id"].(string), second["id"].(string)}) {
			t.Fatalf("main list after the undo: %v", ids)
		}
		for _, item := range main["items"].([]any) {
			m := item.(map[string]any)
			if m["id"] == mine["id"] && num(m, "reply_count") != 0 {
				t.Fatalf("root after the undo: %v", m)
			}
			if m["id"] == first["id"] && m["moved"] != nil {
				t.Fatalf("moved mark after the undo: %v", m)
			}
		}
	})
}

func TestMoveIntoThreadRules(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		scott := w.join("scott", "member")
		eve := w.join("eve", "member")
		mallory := w.join("mallory", "member")
		channel := owner.channel("ops", "public", scott, eve, mallory)
		secret := owner.channel("secret", "private", scott)

		root := scott.send(channel, "Root")
		byEve := eve.send(channel, "Eve's message")
		byOwner := owner.send(channel, "Owner's message")
		withThread := eve.send(channel, "Has a thread")
		eve.send(channel, "A reply", map[string]any{"thread_root_id": withThread["id"]})
		reply := eve.send(channel, "Another reply", map[string]any{"thread_root_id": root["id"]})
		elsewhere := owner.send(secret, "In another conversation")
		path := "/chat/conversations/" + channel + "/thread-moves"

		// Neither author and no manager: refused.
		mallory.must(http.StatusForbidden, "POST", path, moveBody(root["id"].(string), byEve))
		// A message of another conversation, also one the caller can read: not found here (IDOR).
		scott.must(http.StatusNotFound, "POST", path, moveBody(root["id"].(string), elsewhere))
		mallory.must(http.StatusNotFound, "POST", "/chat/conversations/"+secret+"/thread-moves",
			moveBody(elsewhere["id"].(string), byEve))
		// A message with its own thread, a reply, the root itself: refused.
		scott.must(http.StatusConflict, "POST", path, moveBody(root["id"].(string), withThread))
		scott.must(http.StatusConflict, "POST", path, moveBody(withThread["id"].(string), reply))
		scott.must(http.StatusConflict, "POST", path, moveBody(root["id"].(string), root))
		// A system row (the pin) cannot move.
		scott.must(http.StatusOK, "PUT", "/chat/messages/"+byEve["id"].(string)+"/pin", map[string]any{"pinned": true})
		pins := scott.must(http.StatusOK, "GET", "/chat/conversations/"+channel+"/messages", nil)["items"].([]any)
		pinRow := pins[len(pins)-1].(map[string]any)
		if pinRow["kind"] != "pin" {
			t.Fatalf("last row is not the pin: %v", pinRow)
		}
		scott.must(http.StatusConflict, "POST", path, moveBody(root["id"].(string), pinRow))
		// Bad bodies.
		scott.must(http.StatusUnprocessableEntity, "POST", path, map[string]any{"root_id": root["id"], "message_ids": []string{}})
		scott.must(http.StatusUnprocessableEntity, "POST", path, map[string]any{"root_id": root["id"],
			"message_ids": []string{byEve["id"].(string), byEve["id"].(string)}})
		// A refused message refuses the whole move.
		scott.must(http.StatusConflict, "POST", path, moveBody(root["id"].(string), byEve, withThread))
		if thread := scott.must(http.StatusOK, "GET", "/chat/threads/"+root["id"].(string), nil); len(thread["items"].([]any)) != 1 {
			t.Fatalf("a refused move moved something: %v", thread["items"])
		}

		// The root's author moves anyone's message; the moved message's author moves it under anyone's; the owner
		// (a manager) moves any. Dropping on a reply means its root.
		scott.must(http.StatusOK, "POST", path, moveBody(reply["id"].(string), byEve))
		byMallory := mallory.send(channel, "Mallory's")
		mallory.must(http.StatusOK, "POST", path, moveBody(root["id"].(string), byMallory))
		// Scott follows the thread (its root's author); Mallory's later message is unread for him, not for her.
		if state := scott.must(http.StatusOK, "GET", "/chat/threads/"+root["id"].(string), nil)["state"].(map[string]any); num(state, "unread_replies") != 1 {
			t.Fatalf("scott's thread state: %v", state)
		}
		if state := mallory.must(http.StatusOK, "GET", "/chat/threads/"+root["id"].(string), nil)["state"].(map[string]any); num(state, "unread_replies") != 0 {
			t.Fatalf("mallory's thread state: %v", state)
		}
		owner.must(http.StatusOK, "POST", path, moveBody(withThread["id"].(string), byOwner))
		assertCountersExact(t, database, "the moves")

		// Undo: only moved messages, only by the same people.
		mallory.must(http.StatusForbidden, "POST", path+"/undo", map[string]any{"message_ids": []string{byEve["id"].(string)}})
		scott.must(http.StatusConflict, "POST", path+"/undo", map[string]any{"message_ids": []string{reply["id"].(string)}})
		eve.must(http.StatusOK, "POST", path+"/undo", map[string]any{"message_ids": []string{byEve["id"].(string)}})
		assertCountersExact(t, database, "the undo")

		// An archived channel moves nothing.
		owner.must(http.StatusOK, "POST", "/chat/conversations/"+channel+"/archive", map[string]any{"archived": true})
		owner.must(http.StatusForbidden, "POST", path, moveBody(root["id"].(string), byEve))
	})
}

func TestMoveIntoThreadInADmAndUnreadCounts(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		scott := w.join("scott", "member")
		dm := owner.dm(scott)
		mine := owner.send(dm, "Plan for Monday")
		his := scott.send(dm, "I think we need more time")
		// Owner has not read Scott's message: one unread, which the move takes away (it now sits in the thread).
		if num(owner.state(dm), "unread_count") != 1 {
			t.Fatalf("owner's state before: %v", owner.state(dm))
		}
		owner.must(http.StatusOK, "POST", "/chat/conversations/"+dm+"/thread-moves", moveBody(mine["id"].(string), his))
		assertCountersExact(t, database, "the move in the DM")
		if num(owner.state(dm), "unread_count") != 0 {
			t.Fatalf("owner's state after: %v", owner.state(dm))
		}
		// Undo makes it unread in the main list again.
		owner.must(http.StatusOK, "POST", "/chat/conversations/"+dm+"/thread-moves/undo",
			map[string]any{"message_ids": []string{his["id"].(string)}})
		assertCountersExact(t, database, "the undo in the DM")
		if num(owner.state(dm), "unread_count") != 1 {
			t.Fatalf("owner's state after the undo: %v", owner.state(dm))
		}
	})
}

func TestThreadSuggestionsReadOnlyWhatTheCallerMayMove(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		scott := w.join("scott", "member")
		eve := w.join("eve", "member")
		channel := owner.channel("ops", "public", scott, eve)
		secret := eve.channel("secret", "private")

		eve.send(secret, "Secret build plan")
		root := scott.send(channel, "The build is broken")
		ownerOld := owner.send(channel, "Before")
		_ = ownerOld
		related := eve.send(channel, "I can fix the build after lunch")
		unrelated := owner.send(channel, "Who wants pizza")
		card := owner.send(channel, "📝 **Huddle notes** https://orbit.test/chat/huddle-notes/"+id.New().String())

		var seen chat.ThreadSuggestInput
		previous := chat.SuggestThreadMessages
		t.Cleanup(func() { chat.SuggestThreadMessages = previous })
		chat.SuggestThreadMessages = func(_ context.Context, input chat.ThreadSuggestInput) ([]id.ID, error) {
			seen = input
			// The model answers a related candidate, and an id it must not name (the root).
			relatedID, _ := id.Parse(related["id"].(string))
			rootID, _ := id.Parse(root["id"].(string))
			return []id.ID{relatedID, rootID}, nil
		}

		// Scott is the root's author: he may move every message after it, but never a card, and never sees
		// another conversation's messages.
		answer := scott.must(http.StatusOK, "POST", "/chat/threads/"+root["id"].(string)+"/suggestions", nil)
		if answer["available"] != true || !slices.Equal(itemIDs(answer["items"].([]any)), []string{related["id"].(string)}) {
			t.Fatalf("suggestions: %v", answer)
		}
		var candidates []string
		for _, line := range seen.Candidates {
			candidates = append(candidates, line.ID.String())
			if line.Body == "Secret build plan" {
				t.Fatal("the check read a message of another conversation")
			}
		}
		if slices.Contains(candidates, card["id"].(string)) || !slices.Contains(candidates, unrelated["id"].(string)) ||
			slices.Contains(candidates, root["id"].(string)) {
			t.Fatalf("candidates: %v", candidates)
		}
		if len(seen.Thread) != 1 || seen.Thread[0].Author != "scott@example.com" {
			t.Fatalf("thread lines: %+v", seen.Thread)
		}

		// Eve is neither the root's author nor a manager: only her own messages are candidates.
		eve.must(http.StatusOK, "POST", "/chat/threads/"+root["id"].(string)+"/suggestions", nil)
		if len(seen.Candidates) != 1 || seen.Candidates[0].ID.String() != related["id"].(string) {
			t.Fatalf("eve's candidates: %+v", seen.Candidates)
		}

		// A member of another workspace, or of no access to a private channel, learns nothing.
		w.join("mallory", "member").must(http.StatusNotFound, "POST", "/chat/threads/"+eve.send(secret, "x")["id"].(string)+"/suggestions", nil)

		// Without a model: an empty answer that says so.
		chat.SuggestThreadMessages = func(context.Context, chat.ThreadSuggestInput) ([]id.ID, error) {
			return nil, chat.ErrSuggestionsOff
		}
		answer = scott.must(http.StatusOK, "POST", "/chat/threads/"+root["id"].(string)+"/suggestions", nil)
		if answer["available"] != false || len(answer["items"].([]any)) != 0 {
			t.Fatalf("suggestions without a model: %v", answer)
		}
		chat.SuggestThreadMessages = func(context.Context, chat.ThreadSuggestInput) ([]id.ID, error) {
			return nil, errors.New("boom")
		}
		answer = scott.must(http.StatusOK, "POST", "/chat/threads/"+root["id"].(string)+"/suggestions", nil)
		if answer["available"] != false {
			t.Fatalf("suggestions after a failed check: %v", answer)
		}
	})
}
