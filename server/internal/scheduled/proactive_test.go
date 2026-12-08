package scheduled_test

// Follow-ups that the agent sets for itself and heartbeats (proactive.go), on both databases: the agent's tools, the
// person's settings, and the runner (time zone, working hours, caps, no loops, the quiet path).

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/scheduled"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

type proactiveFixture struct {
	*approvalFixture
	runner    *scheduled.Runner
	workspace id.ID
	bot       string
}

func newProactiveFixture(t *testing.T, database *db.Database) *proactiveFixture {
	ctx := context.Background()
	router := httpx.NewRouter()
	auth := session.NewAuthenticator(database, session.SecureCookies())
	chatStore := chat.NewStore(database)
	chat.Register(router, auth, chatStore, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
	service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1",
		Secret: approvalSecret}, Auth: auth, Chat: chatStore})
	agent.Register(router, service)
	store := scheduled.NewStore(database, chatStore)
	runner := scheduled.NewRunner(store, service)
	scheduled.Register(router, auth, store, runner, service)
	server := httptest.NewServer(agent.ScopeLayer(database)(router))
	t.Cleanup(server.Close)

	f := &proactiveFixture{approvalFixture: &approvalFixture{t: t, database: database, server: server}, runner: runner}
	f.owner = testdb.User(t, database, "owner@example.com")
	f.workspace = testdb.Workspace(t, database, f.owner, "Acme")
	f.ws = "/api/v1/workspaces/" + f.workspace.String()
	f.ownerToken = testdb.Session(t, database, f.owner)
	if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_credentials (user_id, sealed, account_id, "+
		"created_at, updated_at) VALUES ($1, $2, NULL, $3, $3)", f.owner, []byte{1, 2, 3}, timestamp.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Pool().ExecContext(ctx, "UPDATE users SET timezone = 'America/New_York' WHERE id = $1",
		f.owner); err != nil {
		t.Fatal(err)
	}
	status, body := call(t, server, "GET", "/api/internal/agent/inputs?wait=0", approvalSecret, nil)
	if status != 200 {
		t.Fatalf("inputs: %d %v", status, body)
	}
	f.bot = body["bot_user_id"].(string)
	status, body = call(t, server, "POST", f.ws+"/chat/dms", f.ownerToken, map[string]any{"user_ids": []string{f.bot}})
	if status != 200 && status != 201 {
		t.Fatalf("dm: %d %v", status, body)
	}
	f.thread = body["result"].(map[string]any)["id"].(string)
	f.setThread("running")
	status, body = call(t, server, "POST", "/api/internal/agent/sessions", approvalSecret,
		map[string]any{"user_id": f.owner, "workspace_id": f.workspace, "thread_key": f.thread})
	if status != 200 {
		t.Fatalf("session: %d %v", status, body)
	}
	f.agentToken = body["token"].(string)
	return f
}

func (f *proactiveFixture) setThread(status string) {
	f.t.Helper()
	if code, _ := call(f.t, f.server, "PUT", "/api/internal/agent/threads/"+f.thread, approvalSecret, map[string]any{
		"workspace_id": f.workspace, "conversation_id": f.thread, "root_message_id": nil, "status": status,
		"driver_user_id": f.owner, "waiting_for_user_id": nil}); code != 204 {
		f.t.Fatalf("thread: %d", code)
	}
}

// pending is the sidecar's queue of inputs.
func (f *proactiveFixture) pending() []map[string]any {
	f.t.Helper()
	status, body := call(f.t, f.server, "GET", "/api/internal/agent/inputs?wait=0", approvalSecret, nil)
	if status != 200 {
		f.t.Fatalf("inputs: %d %v", status, body)
	}
	var out []map[string]any
	for _, input := range body["inputs"].([]any) {
		out = append(out, input.(map[string]any))
	}
	return out
}

func (f *proactiveFixture) ack(messageID string) {
	f.t.Helper()
	if status, _ := call(f.t, f.server, "POST", "/api/internal/agent/inputs/"+messageID+"/ack", approvalSecret,
		nil); status != 204 && status != 200 {
		f.t.Fatalf("ack: %d", status)
	}
}

func TestTheAgentSetsListsChangesAndCancelsItsOwnFollowups(t *testing.T) {
	testdb.EachBackendNamed(t, "go_followups_", func(t *testing.T, database *db.Database) {
		f := newProactiveFixture(t, database)
		inTwoHours := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)

		// No approval: the follow-up is set at once.
		set := f.tool("set_followup", map[string]any{"title": "Quote to Rachel",
			"note": "Rachel got the quote on Monday. Check if she answered; if not, draft a friendly nudge.", "at": inTwoHours})
		if set["status"] != "ok" {
			t.Fatalf("set: %v", set)
		}
		record := set["result"].(map[string]any)
		followupID := record["id"].(string)
		if record["time_zone"] != "America/New_York" || record["schedule"] != nil || record["next_run_at"] == nil ||
			record["place"] != "the DM with Donna" && !strings.HasPrefix(record["place"].(string), "the DM with") {
			t.Fatalf("record: %v", record)
		}
		if n := f.count("SELECT COUNT(*) FROM agent_drive_approvals"); n != 0 {
			t.Fatalf("a follow-up asked for approval: %d", n)
		}
		// Too soon, both times, and a bad cron are refused.
		for _, args := range []map[string]any{
			{"title": "Soon", "note": "x", "at": time.Now().Add(5 * time.Minute).UTC().Format(time.RFC3339)},
			{"title": "Both", "note": "x", "at": inTwoHours, "schedule": "0 9 * * 1"},
			{"title": "Often", "note": "x", "schedule": "*/5 * * * *"},
		} {
			if got := f.tool("set_followup", args); got["status"] != "refused" {
				t.Fatalf("%v: %v", args, got)
			}
		}
		recurring := f.tool("set_followup", map[string]any{"title": "Weekly review",
			"note": "Review open tasks of project X", "schedule": "0 9 * * 1"})
		if recurring["status"] != "ok" || recurring["result"].(map[string]any)["schedule"] != "0 9 * * 1" {
			t.Fatalf("recurring: %v", recurring)
		}

		listed := f.tool("list_followups", map[string]any{})
		if list := listed["result"].(map[string]any)["followups"].([]any); len(list) != 2 {
			t.Fatalf("list: %v", listed)
		}
		if heartbeat := listed["result"].(map[string]any)["heartbeat"].(map[string]any); heartbeat["enabled"] != false {
			t.Fatalf("the heartbeat is off by default: %v", heartbeat)
		}
		changed := f.tool("update_followup", map[string]any{"followup_id": followupID, "note": "Rachel answered: wait."})
		if changed["status"] != "ok" || changed["result"].(map[string]any)["note"] != "Rachel answered: wait." {
			t.Fatalf("change: %v", changed)
		}
		// The person sees it in Settings and cancels it there; then the agent finds it no more.
		status, mine := call(t, f.server, "GET", f.ws+"/agent-followups", f.ownerToken, nil)
		if status != 200 || len(mine["followups"].([]any)) != 2 {
			t.Fatalf("settings list: %d %v", status, mine)
		}
		if status, _ := call(t, f.server, "DELETE", f.ws+"/agent-followups/"+followupID, f.ownerToken, nil); status != 204 {
			t.Fatalf("cancel: %d", status)
		}
		if got := f.tool("update_followup", map[string]any{"followup_id": followupID, "cancel": true}); got["status"] != "refused" {
			t.Fatalf("cancelled twice: %v", got)
		}
		// An agent session cannot use the person's routes to write.
		if status, _ := call(t, f.server, "DELETE", f.ws+"/agent-followups/"+recurring["result"].(map[string]any)["id"].(string),
			f.agentToken, nil); status != 403 && status != 404 {
			t.Fatalf("agent session deleted through the person's route: %d", status)
		}

		// Outside a run it drives, the agent sets nothing.
		f.setThread("idle")
		status, body := call(t, f.server, "POST", f.ws+"/agent-tools/scheduled", f.agentToken, map[string]any{
			"tool": "set_followup", "arguments": map[string]any{"title": "x", "note": "y", "at": inTwoHours},
			"conversation_id": f.thread, "root_message_id": nil})
		if status != 403 {
			t.Fatalf("idle thread: %d %v", status, body)
		}
		f.setThread("running")

		// The cap of active follow-ups per agent and person.
		ctx := context.Background()
		for i := 0; i < scheduled.MaxFollowupsPerAgent-1; i++ {
			if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_followups (id, workspace_id, agent_user_id, "+
				"user_id, conversation_id, thread_key, title, note, time_zone, status, next_run_at, created_at, updated_at) "+
				"VALUES ($1, $2, $3, $4, $5, $5, 'filler', 'filler', 'UTC', 'active', $6, $6, $6)", id.New(), f.workspace,
				f.bot, f.owner, f.thread, time.Now().Add(time.Hour).UnixMilli()); err != nil {
				t.Fatal(err)
			}
		}
		if got := f.tool("set_followup", map[string]any{"title": "One more", "note": "x", "at": inTwoHours}); got["status"] != "refused" ||
			!strings.Contains(got["detail"].(string), "50 open follow-ups") {
			t.Fatalf("cap: %v", got)
		}
	})
}

func TestADueFollowupWakesTheAgentQuietlyInItsThread(t *testing.T) {
	testdb.EachBackendNamed(t, "go_followup_wake_", func(t *testing.T, database *db.Database) {
		f := newProactiveFixture(t, database)
		ctx := context.Background()
		set := f.tool("set_followup", map[string]any{"title": "Deploy check", "note": "Check whether ENG-12 is done.",
			"at": time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)})
		followupID := set["result"].(map[string]any)["id"].(string)
		f.setThread("idle")
		for _, input := range f.pending() {
			f.ack(input["message_id"].(string))
		}
		messagesBefore := f.count("SELECT COUNT(*) FROM chat_messages")

		due := time.Now().Add(2*time.Hour + time.Minute).UnixMilli()
		round, err := f.runner.RunDue(ctx, due)
		if err != nil {
			t.Fatal(err)
		}
		if round.WakesStarted != 1 {
			t.Fatalf("round: %+v", round)
		}
		// Orbit posts nothing itself: the agent decides whether to say something.
		if n := f.count("SELECT COUNT(*) FROM chat_messages"); n != messagesBefore {
			t.Fatalf("messages: %d → %d", messagesBefore, n)
		}
		inputs := f.pending()
		if len(inputs) != 1 {
			t.Fatalf("inputs: %v", inputs)
		}
		input := inputs[0]
		wake, _ := input["wake"].(map[string]any)
		if wake == nil || wake["kind"] != "followup" || wake["followup_id"] != followupID || wake["title"] != "Deploy check" ||
			input["thread_key"] != f.thread || input["root_message_id"] != nil || input["author_id"] != f.owner.String() ||
			!strings.Contains(input["body"].(string), "Check whether ENG-12 is done.") {
			t.Fatalf("input: %v", input)
		}
		// A one-time follow-up is done after its run; a second round starts nothing.
		var status string
		if err := database.Pool().QueryRowContext(ctx, "SELECT status FROM agent_followups WHERE id = $1", followupID).
			Scan(&status); err != nil || status != "done" {
			t.Fatalf("status: %q %v", status, err)
		}
		if round, err := f.runner.RunDue(ctx, due+60_000); err != nil || round.WakesStarted != 0 {
			t.Fatalf("again: %+v %v", round, err)
		}
		// The quiet path: the sidecar reports that it said nothing.
		if status, _ := call(t, f.server, "PUT", "/api/internal/agent/wake-runs/"+wake["run_id"].(string), approvalSecret,
			map[string]any{"status": "quiet"}); status != 204 {
			t.Fatalf("finish: %d", status)
		}
		if n := f.count("SELECT COUNT(*) FROM agent_wake_runs WHERE status = 'quiet' AND finished_at IS NOT NULL"); n != 1 {
			t.Fatalf("quiet runs: %d", n)
		}
		if status, _ := call(t, f.server, "PUT", "/api/internal/agent/wake-runs/"+wake["run_id"].(string), f.ownerToken,
			map[string]any{"status": "quiet"}); status != 401 && status != 403 {
			t.Fatalf("a person reported a wake run: %d", status)
		}
	})
}

func TestARecurringFollowupWaitsForItsLastRunAndTheDailyCap(t *testing.T) {
	testdb.EachBackendNamed(t, "go_followup_loop_", func(t *testing.T, database *db.Database) {
		f := newProactiveFixture(t, database)
		ctx := context.Background()
		set := f.tool("set_followup", map[string]any{"title": "Every hour", "note": "Look at the queue.",
			"schedule": "0 * * * *", "time_zone": "UTC"})
		followupID := set["result"].(map[string]any)["id"].(string)
		f.setThread("idle")
		var next int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT next_run_at FROM agent_followups WHERE id = $1",
			followupID).Scan(&next); err != nil {
			t.Fatal(err)
		}
		if round, err := f.runner.RunDue(ctx, next); err != nil || round.WakesStarted != 1 {
			t.Fatalf("first: %+v %v", round, err)
		}
		// The next hour: the first run still goes, so this one is skipped (no pile-up, no loop).
		if round, err := f.runner.RunDue(ctx, next+time.Hour.Milliseconds()); err != nil || round.WakesStarted != 0 ||
			round.WakesSkipped != 1 {
			t.Fatalf("second: %+v %v", round, err)
		}
		if n := f.count("SELECT COUNT(*) FROM agent_followups WHERE id = $1 AND status = 'active' AND last_error LIKE "+
			"'Skipped: its last run%'", followupID); n != 1 {
			t.Fatalf("not skipped: %d", n)
		}
		// The daily cap: with 48 runs in 24 hours, no more.
		if _, err := database.Pool().ExecContext(ctx, "UPDATE agent_wake_runs SET status = 'quiet'"); err != nil {
			t.Fatal(err)
		}
		at := next + 2*time.Hour.Milliseconds()
		for i := 0; i < scheduled.MaxWakeRunsPerDay; i++ {
			if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_wake_runs (id, workspace_id, agent_user_id, "+
				"user_id, kind, context, status, started_at) VALUES ($1, $2, $3, $4, 'followup', 'x', 'quiet', $5)", id.New(),
				f.workspace, f.bot, f.owner, at-1000); err != nil {
				t.Fatal(err)
			}
		}
		if round, err := f.runner.RunDue(ctx, at); err != nil || round.WakesStarted != 0 || round.WakesSkipped != 1 {
			t.Fatalf("cap: %+v %v", round, err)
		}
	})
}

func TestTheHeartbeatFollowsTheWorkingHoursInThePersonsZone(t *testing.T) {
	testdb.EachBackendNamed(t, "go_heartbeat_", func(t *testing.T, database *db.Database) {
		f := newProactiveFixture(t, database)
		ctx := context.Background()
		status, body := call(t, f.server, "GET", f.ws+"/agent-heartbeats", f.ownerToken, nil)
		list, _ := body["heartbeats"].([]any)
		if status != 200 || len(list) != 1 {
			t.Fatalf("list: %d %v", status, body)
		}
		beat := list[0].(map[string]any)
		if beat["enabled"] != false || beat["every_hours"] != float64(3) || beat["start_hour"] != float64(9) ||
			beat["end_hour"] != float64(15) || beat["beats_per_day"] != float64(3) || beat["time_zone"] != "America/New_York" {
			t.Fatalf("defaults: %v", beat)
		}
		path := f.ws + "/agent-heartbeats/" + f.bot
		for _, bad := range []map[string]any{{"every_hours": 1, "start_hour": 0, "end_hour": 23},
			{"start_hour": 17, "end_hour": 9}, {"every_hours": 0}, {"time_zone": "Mars/Base"}} {
			if status, body := call(t, f.server, "PUT", path, f.ownerToken, bad); status != 422 {
				t.Fatalf("%v: %d %v", bad, status, body)
			}
		}
		status, saved := call(t, f.server, "PUT", path, f.ownerToken, map[string]any{"enabled": true})
		if status != 200 || saved["enabled"] != true || saved["next_beat_at"] == nil {
			t.Fatalf("on: %d %v", status, saved)
		}
		zone, _ := time.LoadLocation("America/New_York")
		next := time.UnixMilli(int64(saved["next_beat_at"].(float64))).In(zone)
		if next.Minute() != 0 || (next.Hour() != 9 && next.Hour() != 12 && next.Hour() != 15) ||
			next.Weekday() == time.Saturday || next.Weekday() == time.Sunday {
			t.Fatalf("next beat: %v", next)
		}
		// The beat: a quiet run in the person's DM with the agent, with the context pack.
		f.setThread("idle")
		for _, input := range f.pending() {
			f.ack(input["message_id"].(string))
		}
		messagesBefore := f.count("SELECT COUNT(*) FROM chat_messages")
		round, err := f.runner.RunDue(ctx, next.UnixMilli())
		if err != nil || round.WakesStarted != 1 {
			t.Fatalf("beat: %+v %v", round, err)
		}
		if n := f.count("SELECT COUNT(*) FROM chat_messages"); n != messagesBefore {
			t.Fatalf("a beat posted: %d → %d", messagesBefore, n)
		}
		inputs := f.pending()
		if len(inputs) != 1 {
			t.Fatalf("inputs: %v", inputs)
		}
		wake := inputs[0]["wake"].(map[string]any)
		if wake["kind"] != "heartbeat" || inputs[0]["conversation_id"] != f.thread || inputs[0]["root_message_id"] != nil ||
			!strings.HasPrefix(inputs[0]["body"].(string), "Heartbeat: your regular check-in for") {
			t.Fatalf("beat input: %v", inputs[0])
		}
		// The next beat is later the same day or on the next weekday, at a working hour.
		var after int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT next_beat_at FROM agent_heartbeats WHERE user_id = $1",
			f.owner).Scan(&after); err != nil {
			t.Fatal(err)
		}
		if local := time.UnixMilli(after).In(zone); after <= next.UnixMilli() || local.Hour() < 9 || local.Hour() > 15 {
			t.Fatalf("after: %v", local)
		}
		// While that beat still runs (within the hour), the next one is skipped; a quiet report ends it.
		if _, err := database.Pool().ExecContext(ctx, "UPDATE agent_heartbeats SET next_beat_at = $1",
			next.UnixMilli()+30*60*1000); err != nil {
			t.Fatal(err)
		}
		if round, err := f.runner.RunDue(ctx, next.UnixMilli()+30*60*1000); err != nil || round.WakesStarted != 0 || round.WakesSkipped != 1 {
			t.Fatalf("busy: %+v %v", round, err)
		}
		if status, _ := call(t, f.server, "PUT", "/api/internal/agent/wake-runs/"+wake["run_id"].(string), approvalSecret,
			map[string]any{"status": "quiet"}); status != 204 {
			t.Fatalf("finish: %d", status)
		}
		status, body = call(t, f.server, "GET", f.ws+"/agent-heartbeats", f.ownerToken, nil)
		if got := body["heartbeats"].([]any)[0].(map[string]any); status != 200 || got["last_outcome"] != "quiet" {
			t.Fatalf("outcome: %v", got)
		}
		// Without a ChatGPT sign-in the beat is skipped, not run; switched off, nothing is due.
		if _, err := database.Pool().ExecContext(ctx, "DELETE FROM agent_credentials"); err != nil {
			t.Fatal(err)
		}
		var due int64
		_ = database.Pool().QueryRowContext(ctx, "SELECT next_beat_at FROM agent_heartbeats").Scan(&due)
		if round, err := f.runner.RunDue(ctx, due); err != nil || round.WakesStarted != 0 || round.WakesSkipped != 1 {
			t.Fatalf("not connected: %+v %v", round, err)
		}
		// The agent switches it off in chat ("stop checking in").
		f.setThread("running")
		if got := f.tool("set_heartbeat", map[string]any{"enabled": false}); got["status"] != "ok" ||
			got["result"].(map[string]any)["next_beat_at"] != nil {
			t.Fatalf("off: %v", got)
		}
		if round, err := f.runner.RunDue(ctx, due+30*24*time.Hour.Milliseconds()); err != nil || round.WakesStarted != 0 {
			t.Fatalf("off round: %+v %v", round, err)
		}
	})
}

func TestTheHeartbeatSchedule(t *testing.T) {
	monFri, sunThu := []int{1, 2, 3, 4, 5}, []int{0, 1, 2, 3, 4}
	cases := map[string]string{
		scheduled.HeartbeatSchedule(3, 9, 15, monFri):                    "0 9-15/3 * * 1,2,3,4,5",
		scheduled.HeartbeatSchedule(1, 9, 9, []int{0, 1, 2, 3, 4, 5, 6}): "0 9 * * 0,1,2,3,4,5,6",
	}
	for got, want := range cases {
		if got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	// 9, 12 and 15 o'clock in Berlin on a Monday, nothing on Saturday.
	schedule, err := scheduled.ParseSchedule(scheduled.HeartbeatSchedule(3, 9, 16, monFri), "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	zone, _ := time.LoadLocation("Europe/Berlin")
	at := time.Date(2026, 12, 5, 20, 0, 0, 0, zone) // Saturday evening
	var hours []int
	for i := 0; i < 4; i++ {
		next, ok := schedule.NextAfter(at.UnixMilli())
		if !ok {
			t.Fatal("no next beat")
		}
		at = time.UnixMilli(next).In(zone)
		if at.Weekday() != time.Monday && i < 3 {
			t.Fatalf("beat on %v", at)
		}
		hours = append(hours, at.Hour())
	}
	if hours[0] != 9 || hours[1] != 12 || hours[2] != 15 || hours[3] != 9 {
		t.Fatalf("hours: %v", hours)
	}
	// Sun–Thu in Jerusalem: after Thursday evening the next beat is Sunday 9:00, never Friday or Saturday.
	jerusalem, _ := time.LoadLocation("Asia/Jerusalem")
	schedule, err = scheduled.ParseSchedule(scheduled.HeartbeatSchedule(3, 9, 15, sunThu), "Asia/Jerusalem")
	if err != nil {
		t.Fatal(err)
	}
	next, _ := schedule.NextAfter(time.Date(2026, 12, 10, 18, 0, 0, 0, jerusalem).UnixMilli()) // Thursday
	if got := time.UnixMilli(next).In(jerusalem); got.Weekday() != time.Sunday || got.Hour() != 9 {
		t.Fatalf("after Thursday in Jerusalem: %v", got)
	}
}

func TestTheDefaultWorkDaysFollowTheTimeZone(t *testing.T) {
	for zone, want := range map[string]string{
		"Asia/Jerusalem": "Sun–Thu", "Asia/Riyadh": "Sun–Thu", "Asia/Kuwait": "Sun–Thu", "Asia/Qatar": "Sun–Thu",
		"Asia/Bahrain": "Sun–Thu", "Asia/Muscat": "Sun–Thu", "Asia/Dubai": "Mon–Fri", "Europe/Berlin": "Mon–Fri",
		"UTC": "Mon–Fri", "America/New_York": "Mon–Fri",
	} {
		if got := scheduled.DaysText(scheduled.DefaultWorkDays(zone)); got != want {
			t.Fatalf("%s: %s, want %s", zone, got, want)
		}
	}
	if got := scheduled.DaysText([]int{1, 3, 5}); got != "Mon, Wed, Fri" {
		t.Fatalf("list: %s", got)
	}
}

func TestAPersonsWorkDaysMoveTheirBeatsAndTheirChoiceWins(t *testing.T) {
	testdb.EachBackendNamed(t, "go_work_days_", func(t *testing.T, database *db.Database) {
		f := newProactiveFixture(t, database)
		ctx := context.Background()
		if _, err := database.Pool().ExecContext(ctx, "UPDATE users SET timezone = 'Asia/Jerusalem' WHERE id = $1",
			f.owner); err != nil {
			t.Fatal(err)
		}
		status, days := call(t, f.server, "GET", f.ws+"/agent-work-days", f.ownerToken, nil)
		if status != 200 || days["text"] != "Sun–Thu" || days["is_default"] != true {
			t.Fatalf("default: %d %v", status, days)
		}
		// The heartbeat on: its next beat is a Sunday–Thursday morning in Jerusalem.
		status, beat := call(t, f.server, "PUT", f.ws+"/agent-heartbeats/"+f.bot, f.ownerToken, map[string]any{"enabled": true})
		if status != 200 || beat["work_days_text"] != "Sun–Thu" {
			t.Fatalf("on: %d %v", status, beat)
		}
		jerusalem, _ := time.LoadLocation("Asia/Jerusalem")
		weekday := func() time.Weekday {
			var next int64
			_ = database.Pool().QueryRowContext(ctx, "SELECT next_beat_at FROM agent_heartbeats WHERE user_id = $1", f.owner).Scan(&next)
			return time.UnixMilli(next).In(jerusalem).Weekday()
		}
		if day := weekday(); day == time.Friday || day == time.Saturday {
			t.Fatalf("beat on %v", day)
		}
		// A Sunday beat runs: the runner starts it on Sunday 9:00 in Jerusalem.
		sunday := time.Date(2026, 12, 13, 9, 0, 0, 0, jerusalem).UnixMilli()
		if _, err := database.Pool().ExecContext(ctx, "UPDATE agent_heartbeats SET next_beat_at = $1", sunday); err != nil {
			t.Fatal(err)
		}
		f.setThread("idle")
		if round, err := f.runner.RunDue(ctx, sunday); err != nil || round.WakesStarted != 1 {
			t.Fatalf("sunday beat: %+v %v", round, err)
		}
		var next int64
		_ = database.Pool().QueryRowContext(ctx, "SELECT next_beat_at FROM agent_heartbeats WHERE user_id = $1", f.owner).Scan(&next)
		if got := time.UnixMilli(next).In(jerusalem); got.Weekday() != time.Sunday || got.Hour() != 12 {
			t.Fatalf("after the Sunday 9:00 beat: %v", got)
		}
		// Their own choice wins: Monday, Wednesday, Friday only; the next beat moves at once.
		status, days = call(t, f.server, "PUT", f.ws+"/agent-work-days", f.ownerToken, map[string]any{"days": []int{5, 1, 3, 3}})
		if status != 200 || days["text"] != "Mon, Wed, Fri" || days["is_default"] != false {
			t.Fatalf("choice: %d %v", status, days)
		}
		if day := weekday(); day != time.Monday && day != time.Wednesday && day != time.Friday {
			t.Fatalf("beat after the choice on %v", day)
		}
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-work-days", f.ownerToken, map[string]any{"days": []int{}}); status != 422 {
			t.Fatalf("no days: %d", status)
		}
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-work-days", f.ownerToken, map[string]any{"days": []int{7}}); status != 422 {
			t.Fatalf("day 7: %d", status)
		}
		// The agent sets them in chat ("I work Sunday to Thursday"), and null goes back to the zone's default.
		f.setThread("running")
		if got := f.tool("set_heartbeat", map[string]any{"work_days": []int{0, 1, 2, 3, 4}}); got["status"] != "ok" ||
			got["result"].(map[string]any)["work_days_text"] != "Sun–Thu" {
			t.Fatalf("tool: %v", got)
		}
		if status, days = call(t, f.server, "PUT", f.ws+"/agent-work-days", f.ownerToken, map[string]any{"days": nil}); status != 200 ||
			days["is_default"] != true {
			t.Fatalf("reset: %d %v", status, days)
		}
		// An agent session may read them, not write them through the person's route.
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-work-days", f.agentToken, map[string]any{"days": []int{1}}); status != 403 {
			t.Fatalf("agent session wrote work days: %d", status)
		}
	})
}

func TestTheHeartbeatIsOnByDefaultForPeopleWhoUseTheAgent(t *testing.T) {
	testdb.EachBackendNamed(t, "go_heartbeat_default_", func(t *testing.T, database *db.Database) {
		f := newProactiveFixture(t, database)
		ctx := context.Background()
		now := time.Now().UnixMilli()
		day := 24 * time.Hour.Milliseconds()
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, f.workspace, member, "member")
		memberToken := testdb.Session(t, database, member)
		// The default agent is their personal PA only while it can run for them: their ChatGPT.
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_credentials (user_id, sealed, account_id, "+
			"created_at, updated_at) VALUES ($1, $2, NULL, $3, $3)", member, []byte{1}, timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		quiet := testdb.User(t, database, "quiet@example.com")
		testdb.Member(t, database, f.workspace, quiet, "member")
		input := func(author id.ID, at int64) id.ID {
			messageID := id.New()
			if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, "+
				"thread_key, author_id, kind, created_at, acked_at) VALUES ($1, $2, $3, $3, $4, 'instruction', $5, $5)",
				messageID, f.workspace, f.thread, author, at); err != nil {
				t.Fatal(err)
			}
			return messageID
		}
		input(f.owner, now-day)
		input(member, now-2*day)
		input(quiet, now-20*day) // inactive: older than 14 days
		// A wake-up's input is not use: it must not keep the heartbeat on by itself.
		wakeInput := input(quiet, now-day)
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_wake_runs (id, workspace_id, agent_user_id, user_id, "+
			"kind, context, status, started_at) VALUES ($1, $2, $3, $4, 'heartbeat', 'x', 'quiet', $5)", wakeInput,
			f.workspace, f.bot, quiet, now-day); err != nil {
			t.Fatal(err)
		}
		state := func(user id.ID) (bool, string, bool) {
			var enabled int64
			var source string
			err := database.Pool().QueryRowContext(ctx, "SELECT enabled, source FROM agent_heartbeats WHERE user_id = $1",
				user).Scan(&enabled, &source)
			if err != nil {
				return false, "", false
			}
			return enabled == 1, source, true
		}

		// Before the runner writes rows, Settings already shows the default rule.
		_, body := call(t, f.server, "GET", f.ws+"/agent-heartbeats", memberToken, nil)
		if beat := body["heartbeats"].([]any)[0].(map[string]any); beat["enabled"] != true || beat["source"] != "default" ||
			beat["default_on"] != true || beat["can_set_default"] != false {
			t.Fatalf("member's default view: %v", beat)
		}
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now); err != nil {
			t.Fatal(err)
		}
		for user, want := range map[id.ID]bool{f.owner: true, member: true} {
			if on, source, ok := state(user); !ok || on != want || source != "default" {
				t.Fatalf("%v: %v %q %v", user, on, source, ok)
			}
		}
		if _, _, ok := state(quiet); ok {
			t.Fatal("an inactive person got a heartbeat")
		}
		var next int64
		_ = database.Pool().QueryRowContext(ctx, "SELECT next_beat_at FROM agent_heartbeats WHERE user_id = $1", f.owner).Scan(&next)
		if zone, _ := time.LoadLocation("America/New_York"); time.UnixMilli(next).In(zone).Hour() < 9 {
			t.Fatalf("not in working hours: %v", time.UnixMilli(next).In(zone))
		}

		// The person's own "off" wins over the default, also after the next sync.
		if status, body := call(t, f.server, "PUT", f.ws+"/agent-heartbeats/"+f.bot, f.ownerToken,
			map[string]any{"enabled": false}); status != 200 || body["source"] != "user" || body["enabled"] != false {
			t.Fatalf("off: %d %v", status, body)
		}
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now+time.Minute.Milliseconds()); err != nil {
			t.Fatal(err)
		}
		if on, source, _ := state(f.owner); on || source != "user" {
			t.Fatalf("the person's off was overridden: %v %q", on, source)
		}

		// Owners and admins switch the agent's default off: default rows go off at once; members may not.
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-heartbeat-defaults/"+f.bot, memberToken,
			map[string]any{"enabled": false}); status != 403 {
			t.Fatalf("member default switch: %d", status)
		}
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-heartbeat-defaults/"+f.bot, f.ownerToken,
			map[string]any{"enabled": false}); status != 204 {
			t.Fatalf("default off: %d", status)
		}
		if on, _, _ := state(member); on {
			t.Fatal("the default stayed on after the admin switched it off")
		}
		_, _ = f.runner.SyncDefaultHeartbeats(ctx, now+2*time.Minute.Milliseconds())
		if on, _, _ := state(member); on {
			t.Fatal("the sync switched it on again")
		}
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-heartbeat-defaults/"+f.bot, f.ownerToken,
			map[string]any{"enabled": true}); status != 204 {
			t.Fatalf("default on: %d", status)
		}
		_, _ = f.runner.SyncDefaultHeartbeats(ctx, now+3*time.Minute.Milliseconds())
		if on, _, _ := state(member); !on {
			t.Fatal("the default did not come back")
		}
		// The member stops using the agent for 14 days: the default goes off.
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now+13*day); err != nil {
			t.Fatal(err)
		}
		if on, _, _ := state(member); on {
			t.Fatal("an inactive person kept the default heartbeat")
		}
	})
}

func TestTheSidecarLogsABeatsTriageWithoutContent(t *testing.T) {
	testdb.EachBackendNamed(t, "go_heartbeat_triage_", func(t *testing.T, database *db.Database) {
		f := newProactiveFixture(t, database)
		runID := id.New()
		if _, err := database.Pool().ExecContext(context.Background(), "INSERT INTO agent_wake_runs (id, workspace_id, "+
			"agent_user_id, user_id, kind, context, status, started_at) VALUES ($1, $2, $3, $4, 'heartbeat', 'x', 'started', 1)",
			runID, f.workspace, f.bot, f.owner); err != nil {
			t.Fatal(err)
		}
		if status, _ := call(t, f.server, "PUT", "/api/internal/agent/wake-runs/"+runID.String()+"/triage", approvalSecret,
			map[string]any{"model": "claude-haiku-5-5", "act": false, "tokens": 812, "invalid": true}); status != 204 {
			t.Fatalf("triage: %d", status)
		}
		if n := f.count("SELECT COUNT(*) FROM agent_wake_runs WHERE triage_model = 'claude-haiku-5-5' AND triage_act = 0 " +
			"AND triage_tokens = 812 AND triage_invalid = 1"); n != 1 {
			t.Fatalf("triage row: %d", n)
		}
		if status, _ := call(t, f.server, "PUT", "/api/internal/agent/wake-runs/"+runID.String()+"/triage", f.ownerToken,
			map[string]any{"model": "x", "act": true, "tokens": 1, "invalid": false}); status != 401 && status != 403 {
			t.Fatalf("a person logged a triage: %d", status)
		}
	})
}
