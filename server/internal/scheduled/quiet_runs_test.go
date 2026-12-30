package scheduled_test

// A routine run with nothing to report (the sidecar reports `quiet`) leaves no message and no unread count: its
// header goes away. A run with a real report, and a test run, keep theirs. On both databases.

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestQuietRoutineRunsLeaveNoMessageAndNoUnread(t *testing.T) {
	testdb.EachBackendNamed(t, "go_quiet_runs_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := newApprovalFixture(t, database)
		pool := database.Pool()
		status, routine := call(t, f.server, "POST", f.ws+"/routines", f.ownerToken, map[string]any{"name": "Exceptions",
			"prompt": "Check the Amazon exceptions", "schedule": "0 9 * * *", "time_zone": "UTC"})
		if status != 200 {
			t.Fatalf("routine: %d %v", status, routine)
		}
		routineID := routine["id"].(string)
		// The owner's unread count in the conversation the routine posts to (its DM with the agent).
		unread := func() int64 {
			return f.count("SELECT c.message_count - m.read_count FROM chat_conversations c JOIN chat_members m ON "+
				"m.conversation_id = c.id AND m.user_id = $1 JOIN agent_routines r ON r.conversation_id = c.id "+
				"WHERE r.id = $2", f.owner, routineID)
		}
		// header is the newest run of the routine and its header message (nil once it is gone).
		header := func() (string, *string) {
			t.Helper()
			var runID string
			var message sql.NullString
			if err := pool.QueryRowContext(ctx, "SELECT id, message_id FROM agent_routine_runs WHERE routine_id = $1 "+
				"ORDER BY started_at DESC, id DESC LIMIT 1", routineID).Scan(&runID, &message); err != nil {
				t.Fatal(err)
			}
			if !message.Valid {
				return runID, nil
			}
			return runID, &message.String
		}
		finish := func(runID string, report map[string]any) {
			t.Helper()
			if status, body := call(t, f.server, "PUT", "/api/internal/agent/routine-runs/"+runID, approvalSecret,
				report); status != 204 {
				t.Fatalf("finish: %d %v", status, body)
			}
		}
		messages := func(id string) int64 { return f.count("SELECT COUNT(*) FROM chat_messages WHERE id = $1", id) }
		due := func() {
			t.Helper()
			if _, err := pool.ExecContext(ctx, "UPDATE agent_routines SET next_run_at = $1 WHERE id = $2",
				time.Now().UnixMilli()-1000, routineID); err != nil {
				t.Fatal(err)
			}
			if _, err := f.runner.RunDue(ctx, time.Now().UnixMilli()); err != nil {
				t.Fatal(err)
			}
		}
		before := unread()

		// A scheduled run that answers [quiet]: the header (posted silent before the run) is deleted, the unread
		// count is back, and neither the run nor the routine links to a message.
		due()
		runID, message := header()
		if message == nil || messages(*message) != 1 || unread() != before+1 {
			t.Fatalf("no header before the report: %v %d", message, unread())
		}
		quietMessage := *message
		finish(runID, map[string]any{"status": "done", "output": "[quiet]", "tool_calls": []any{}, "quiet": true})
		if messages(quietMessage) != 0 || unread() != before {
			t.Fatalf("the quiet run left its header: %d, unread %d", messages(quietMessage), unread()-before)
		}
		if _, message := header(); message != nil {
			t.Fatalf("the run still links to %s", *message)
		}
		if f.count("SELECT COUNT(*) FROM agent_routines WHERE id = $1 AND last_run_message_id IS NOT NULL", routineID) != 0 {
			t.Fatal("the routine still links to the deleted header")
		}
		if f.count("SELECT COUNT(*) FROM agent_routine_runs WHERE id = $1 AND status = 'done' AND output = '[quiet]'", runID) != 1 {
			t.Fatal("the quiet run is not recorded as done")
		}

		// A run with a real report keeps its header (the sidecar wrote the report into it).
		due()
		loudRun, loud := header()
		finish(loudRun, map[string]any{"status": "done", "output": "2 orders wait for WTI", "tool_calls": []any{}})
		if loud == nil || messages(*loud) != 1 || unread() != before+1 {
			t.Fatalf("the report's header is gone: %v, unread %d", loud, unread()-before)
		}

		// A failed run reported as quiet keeps its header: failures are for the person.
		due()
		failedRun, failed := header()
		finish(failedRun, map[string]any{"status": "failed", "error": "stopped", "tool_calls": []any{}, "quiet": true})
		if failed == nil || messages(*failed) != 1 {
			t.Fatal("a failed run lost its header")
		}

		// A trigger event's run that answers [quiet]: the same.
		const secret = "generic-secret-0123456789abcdef"
		status, made := call(t, f.server, "POST", f.ws+"/routines/"+routineID+"/triggers", f.ownerToken,
			map[string]any{"name": "Shopify exceptions", "verify": "shopify", "secret": secret})
		if status != 200 {
			t.Fatalf("trigger: %d %v", status, made)
		}
		body := `{"id":5}`
		if status, answer := f.deliver(made["url"].(string), body, shopify(secret, body, "q1",
			"fulfillment_orders/hold_released")); status != 200 || answer["status"] != "accepted" {
			t.Fatalf("deliver: %d %v", status, answer)
		}
		mark := unread()
		if round, err := f.runner.RunDue(ctx, time.Now().UnixMilli()); err != nil || round.EventsStarted != 1 {
			t.Fatalf("round: %+v %v", round, err)
		}
		eventRun, eventHeader := header()
		if eventHeader == nil || unread() != mark+1 {
			t.Fatal("no event header")
		}
		var text string
		if err := pool.QueryRowContext(ctx, "SELECT body FROM chat_messages WHERE id = $1", *eventHeader).Scan(&text); err != nil ||
			!strings.Contains(text, "⚡") {
			t.Fatalf("event header: %q %v", text, err)
		}
		finish(eventRun, map[string]any{"status": "done", "output": "[quiet]", "tool_calls": []any{}, "quiet": true})
		if messages(*eventHeader) != 0 || unread() != mark {
			t.Fatalf("the quiet event run left its header: unread %d", unread()-mark)
		}

		// A test run shows its answer as it is: its header stays even when reported quiet.
		if status, body := call(t, f.server, "POST", f.ws+"/routines/"+routineID+"/test", f.ownerToken, nil); status != 200 {
			t.Fatalf("test run: %d %v", status, body)
		}
		testRun, testHeader := header()
		finish(testRun, map[string]any{"status": "done", "output": "[quiet]", "tool_calls": []any{}, "quiet": true})
		if testHeader == nil || messages(*testHeader) != 1 {
			t.Fatal("the test run lost its header")
		}
	})
}
