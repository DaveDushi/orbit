package chat_test

// fork_receipts_test.go: read receipts (Delivered and Seen) in DMs and group DMs.

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// receiptOf is the receipt of member in u's receipts of conversation (nil when absent).
func (u user) receiptOf(conversation string, member user) (map[string]any, map[string]any) {
	u.w.t.Helper()
	record := u.must(http.StatusOK, "GET", "/chat/conversations/"+conversation+"/receipts", nil)
	for _, item := range objects(record["members"]) {
		if item["user_id"] == member.id.String() {
			return record, item
		}
	}
	return record, nil
}

// receiptSignals is the receipt signals among frames.
func receiptSignals(frames []map[string]any) []map[string]any {
	var out []map[string]any
	for _, frame := range frames {
		if frame["topic"] == chat.ReceiptsTopic {
			out = append(out, lvEvent(frame))
		}
	}
	return out
}

func TestReceiptsDeliveredThenSeenInADm(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		ada := w.join("ada", "member")
		dm := owner.dm(ada)
		ownerSocket, _ := lvClient(owner)
		m1 := owner.send(dm, "hello")["id"].(string)

		record, receipt := owner.receiptOf(dm, ada)
		if record["enabled"] != true || record["seen"] != true || receipt == nil {
			t.Fatalf("receipts of a DM: %v", record)
		}
		if receipt["delivered_message_id"] != nil || receipt["seen_message_id"] != nil {
			t.Fatalf("Sent only, got %v", receipt)
		}
		ownerSocket.drain()

		// Ada's client is connected: delivered.
		ada.must(http.StatusNoContent, "POST", "/chat/delivered", nil)
		if _, receipt = owner.receiptOf(dm, ada); receipt["delivered_message_id"] != m1 || receipt["seen_message_id"] != nil {
			t.Fatalf("delivered: %v", receipt)
		}
		signals := receiptSignals(ownerSocket.drain())
		if len(signals) != 1 || signals[0]["conversation_id"] != dm ||
			signals[0]["receipt"].(map[string]any)["delivered_message_id"] != m1 {
			t.Fatalf("delivered signal: %v", signals)
		}
		// A second call with nothing new moves nothing and signals nothing.
		ada.must(http.StatusNoContent, "POST", "/chat/delivered", nil)
		if signals := receiptSignals(ownerSocket.drain()); len(signals) != 0 {
			t.Fatalf("repeated delivered signalled: %v", signals)
		}

		// Ada reads: seen.
		lvWrite(ada, "POST", "/chat/conversations/"+dm+"/read", nil)
		if _, receipt = owner.receiptOf(dm, ada); receipt["seen_message_id"] != m1 || receipt["seen_at"] == nil {
			t.Fatalf("seen: %v", receipt)
		}
		signals = receiptSignals(ownerSocket.drain())
		if len(signals) != 1 || signals[0]["receipt"].(map[string]any)["seen_message_id"] != m1 {
			t.Fatalf("seen signal: %v", signals)
		}

		// Mark unread moves the read cursor back, never the seen position.
		lvWrite(ada, "POST", "/chat/messages/"+m1+"/unread", nil)
		if _, receipt = owner.receiptOf(dm, ada); receipt["seen_message_id"] != m1 {
			t.Fatalf("seen after mark unread: %v", receipt)
		}

		// A reply sees everything before it, and says so at once.
		m2 := owner.send(dm, "still there?")["id"].(string)
		ownerSocket.drain()
		reply := ada.send(dm, "yes")["id"].(string)
		if _, receipt = owner.receiptOf(dm, ada); receipt["seen_message_id"] != reply || reply < m2 {
			t.Fatalf("seen after a reply: %v", receipt)
		}
		if signals := receiptSignals(ownerSocket.drain()); len(signals) != 1 {
			t.Fatalf("reply signal: %v", signals)
		}
	})
}

func TestReceiptsGroupDmCountsEachMember(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		ada, bob := w.join("ada", "member"), w.join("bob", "member")
		group := owner.dm(ada, bob)
		m1 := owner.send(group, "lunch?")["id"].(string)
		lvWrite(ada, "POST", "/chat/conversations/"+group+"/read", nil)
		bob.must(http.StatusNoContent, "POST", "/chat/delivered", nil)

		record := owner.must(http.StatusOK, "GET", "/chat/conversations/"+group+"/receipts", nil)
		members := objects(record["members"])
		if len(members) != 2 {
			t.Fatalf("members of the group's receipts: %v", members)
		}
		seen := map[string]any{}
		delivered := map[string]any{}
		for _, m := range members {
			seen[m["user_id"].(string)] = m["seen_message_id"]
			delivered[m["user_id"].(string)] = m["delivered_message_id"]
		}
		if seen[ada.id.String()] != m1 || seen[bob.id.String()] != nil || delivered[bob.id.String()] != m1 {
			t.Fatalf("group receipts: seen %v delivered %v", seen, delivered)
		}
		// The caller is never in its own list.
		if _, self := owner.receiptOf(group, owner); self != nil {
			t.Fatalf("own receipt listed")
		}
	})
}

func TestReceiptsPrivacyBothWays(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		ada := w.join("ada", "member")
		dm := owner.dm(ada)
		if got := ada.must(http.StatusOK, "GET", "/chat/read-receipts", nil); got["enabled"] != true {
			t.Fatalf("default setting: %v", got)
		}
		ada.must(http.StatusOK, "PUT", "/chat/read-receipts", map[string]any{"enabled": false})
		if got := ada.must(http.StatusOK, "GET", "/chat/read-receipts", nil); got["enabled"] != false {
			t.Fatalf("setting off: %v", got)
		}

		// Ada with receipts off: her read is not recorded, delivered still is.
		ownerSocket, _ := lvClient(owner)
		m1 := owner.send(dm, "hi")["id"].(string)
		ownerSocket.drain()
		ada.must(http.StatusNoContent, "POST", "/chat/delivered", nil)
		lvWrite(ada, "POST", "/chat/conversations/"+dm+"/read", nil)
		ada.send(dm, "hello")
		if _, receipt := owner.receiptOf(dm, ada); receipt["seen_message_id"] != nil || receipt["delivered_message_id"] != m1 {
			t.Fatalf("receipt of a member with receipts off: %v", receipt)
		}
		for _, signal := range receiptSignals(ownerSocket.drain()) {
			if signal["receipt"].(map[string]any)["seen_message_id"] != nil {
				t.Fatalf("seen signalled for a member with receipts off: %v", signal)
			}
		}

		// The owner reads; Ada does not see it while her receipts are off.
		lvWrite(owner, "POST", "/chat/conversations/"+dm+"/read", nil)
		record, receipt := ada.receiptOf(dm, owner)
		if record["seen"] != false || receipt["seen_message_id"] != nil {
			t.Fatalf("receipts of a member with receipts off: %v", record)
		}

		// On again: she sees the owner's seen position, and her next read counts.
		ada.must(http.StatusOK, "PUT", "/chat/read-receipts", map[string]any{"enabled": true})
		if record, receipt = ada.receiptOf(dm, owner); record["seen"] != true || receipt["seen_message_id"] == nil {
			t.Fatalf("receipts after turning them on: %v", record)
		}
		m3 := owner.send(dm, "again")["id"].(string)
		lvWrite(ada, "POST", "/chat/conversations/"+dm+"/read", nil)
		if _, receipt = owner.receiptOf(dm, ada); receipt["seen_message_id"] != m3 {
			t.Fatalf("seen after turning receipts on: %v", receipt)
		}
	})
}

func TestReceiptsOffInChannelsAndForOutsiders(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		ada, bob := w.join("ada", "member"), w.join("bob", "member")
		channel := owner.channel("team", "private", ada)
		owner.send(channel, "hi team")
		lvWrite(ada, "POST", "/chat/conversations/"+channel+"/read", nil)
		ada.must(http.StatusNoContent, "POST", "/chat/delivered", nil)
		record := owner.must(http.StatusOK, "GET", "/chat/conversations/"+channel+"/receipts", nil)
		if record["enabled"] != false || len(record["members"].([]any)) != 0 {
			t.Fatalf("receipts of a channel: %v", record)
		}
		var positions int
		if err := database.Pool().QueryRowContext(context.Background(),
			"SELECT COUNT(*) FROM chat_members WHERE conversation_id = $1 AND (seen_message_id IS NOT NULL "+
				"OR delivered_message_id IS NOT NULL)", channel).Scan(&positions); err != nil || positions != 0 {
			t.Fatalf("positions recorded in a channel: %d %v", positions, err)
		}

		// The self DM has none either.
		self := owner.dm()
		if record := owner.must(http.StatusOK, "GET", "/chat/conversations/"+self+"/receipts", nil); record["enabled"] != false {
			t.Fatalf("receipts of the self DM: %v", record)
		}

		// Only members read a DM's receipts.
		dm := owner.dm(ada)
		bobSocket, _ := lvClient(bob)
		owner.send(dm, "secret")
		lvWrite(ada, "POST", "/chat/conversations/"+dm+"/read", nil)
		if status, _ := bob.call("GET", "/chat/conversations/"+dm+"/receipts", nil); status != http.StatusNotFound &&
			status != http.StatusForbidden {
			t.Fatalf("outsider read a DM's receipts: %d", status)
		}
		if signals := receiptSignals(bobSocket.drain()); len(signals) != 0 {
			t.Fatalf("outsider got receipt signals: %v", signals)
		}
	})
}

func TestReceiptsAgentSeesWhenItTakesTheMessage(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		agent := w.join("agent", "member")
		dm := owner.dm(agent)
		ownerSocket, _ := lvClient(owner)
		m1 := owner.send(dm, "summarize my day")["id"].(string)
		ownerSocket.drain()
		messageID, err := id.Parse(m1)
		if err != nil {
			t.Fatal(err)
		}
		if err := chat.NewStore(database).SeenByAgent(context.Background(), agent.id, messageID); err != nil {
			t.Fatal(err)
		}
		if _, receipt := owner.receiptOf(dm, agent); receipt["seen_message_id"] != m1 {
			t.Fatalf("agent's receipt: %v", receipt)
		}
		frame, _ := ownerSocket.next(2 * time.Second)
		if frame == nil || frame["topic"] != chat.ReceiptsTopic {
			t.Fatalf("agent seen signal: %v", frame)
		}
		// In a channel it records nothing.
		channel := owner.channel("ops", "public", agent)
		posted := owner.send(channel, "hi")["id"].(string)
		postedID, _ := id.Parse(posted)
		if err := chat.NewStore(database).SeenByAgent(context.Background(), agent.id, postedID); err != nil {
			t.Fatal(err)
		}
		var seen *string
		if err := database.Pool().QueryRowContext(context.Background(),
			"SELECT seen_message_id FROM chat_members WHERE conversation_id = $1 AND user_id = $2", channel,
			agent.id).Scan(&seen); err != nil || seen != nil {
			t.Fatalf("agent seen in a channel: %v %v", seen, err)
		}
	})
}
