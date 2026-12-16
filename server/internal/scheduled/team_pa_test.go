package scheduled_test

// The personal PA and the Team PA (team_pa.go) on both databases: role routing with the fallback, one team beat per
// workspace in the team channel, the shared "who handled it" log, and the handover.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

type teamFixture struct {
	*proactiveFixture
	nora, member id.ID
	memberToken  string
	general      string
}

func newTeamFixture(t *testing.T, database *db.Database) *teamFixture {
	f := &teamFixture{proactiveFixture: newProactiveFixture(t, database)}
	status, card := call(t, f.server, "POST", f.ws+"/agents", f.ownerToken, map[string]any{"name": "Nora", "billing": "workspace",
		"tools": []string{"set_followup", "handover", "search_tasks", "send_direct_message"}, "all_channels": true})
	if status != 200 {
		t.Fatalf("nora: %d %v", status, card)
	}
	f.nora = id.MustParse(card["user_id"].(string))
	f.member = testdb.User(t, database, "member@example.com")
	testdb.Member(t, database, f.workspace, f.member, "member")
	f.memberToken = testdb.Session(t, database, f.member)
	if err := database.Pool().QueryRowContext(context.Background(), "SELECT id FROM chat_conversations WHERE workspace_id = $1 "+
		"AND is_default = 1", f.workspace).Scan(&f.general); err != nil {
		t.Fatalf("general: %v", err)
	}
	f.exec("INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, read_count, joined_at) VALUES ($1, $2, $3, "+
		"'all', 0, $4) ON CONFLICT (conversation_id, user_id) DO NOTHING", f.general, f.owner, f.workspace, timestamp.Now())
	return f
}

func (f *teamFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.database.Pool().ExecContext(context.Background(), query, args...); err != nil {
		f.t.Fatal(err)
	}
}

// used: author gave the default agent work at.
func (f *teamFixture) used(author id.ID, at int64) {
	f.exec("INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, author_id, kind, created_at, "+
		"acked_at) VALUES ($1, $2, $3, $3, $4, 'instruction', $5, $5)", id.New(), f.workspace, f.thread, author, at)
}

// beatsOf is who gives user the default heartbeat now.
func (f *teamFixture) beatsOf(user id.ID) []string {
	f.t.Helper()
	rows, err := f.database.Pool().QueryContext(context.Background(), "SELECT agent_user_id FROM agent_heartbeats "+
		"WHERE user_id = $1 AND enabled = 1 ORDER BY agent_user_id", user)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var agent string
		_ = rows.Scan(&agent)
		switch agent {
		case f.bot:
			out = append(out, "donna")
		case f.nora.String():
			out = append(out, "nora")
		}
	}
	return out
}

func (f *teamFixture) setTeamPA(beats int) map[string]any {
	f.t.Helper()
	status, body := call(f.t, f.server, "PUT", f.ws+"/agent-team-pa", f.ownerToken, map[string]any{
		"agent_user_id": f.nora, "conversation_id": nil, "beats_per_day": beats})
	if status != 200 {
		f.t.Fatalf("team pa: %d %v", status, body)
	}
	return body
}

// task makes an open task in a new project; private: in a private project.
func (f *teamFixture) task(key string, private bool, due *int64, assignee *id.ID) id.ID {
	projectID, statusID, taskID, now := id.New(), id.New(), id.New(), timestamp.Now()
	flag := 0
	if private {
		flag = 1
	}
	f.exec("INSERT INTO projects (id, workspace_id, name, project_key, color, private, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $3, '#112233', $4, $5, $5)", projectID, f.workspace, key, flag, now)
	f.exec("INSERT INTO task_statuses (id, workspace_id, project_id, name, description, color, category, position, "+
		"created_at, updated_at) VALUES ($1, $2, $3, 'Todo', '', '#000000', 'unstarted', 0, $4, $4)", statusID, f.workspace,
		projectID, now)
	f.exec("INSERT INTO tasks (id, workspace_id, project_id, status_id, title, creator_id, due_at, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)", taskID, f.workspace, projectID, statusID, key+" task", f.owner, due, now)
	if assignee != nil {
		var membership string
		_ = f.database.Pool().QueryRowContext(context.Background(), "SELECT id FROM memberships WHERE workspace_id = $1 "+
			"AND user_id = $2", f.workspace, *assignee).Scan(&membership)
		f.exec("INSERT INTO task_assignees (task_id, membership_id, user_id) VALUES ($1, $2, $3)", taskID, membership, *assignee)
	}
	return taskID
}

func TestEachPersonGetsPersonalNudgesFromOnePAAndTheTeamPAIsTheFallback(t *testing.T) {
	testdb.EachBackendNamed(t, "go_team_pa_routing_", func(t *testing.T, database *db.Database) {
		f := newTeamFixture(t, database)
		ctx := context.Background()
		now := time.Now().UnixMilli()
		f.used(f.owner, now-time.Hour.Milliseconds())
		f.used(f.member, now-time.Hour.Milliseconds())

		// Members may read the setting, not change it; Donna cannot be the Team PA.
		if status, body := call(t, f.server, "GET", f.ws+"/agent-team-pa", f.memberToken, nil); status != 200 ||
			body["agent_user_id"] != nil || body["can_edit"] != false {
			t.Fatalf("member read: %d %v", status, body)
		}
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-team-pa", f.memberToken, map[string]any{
			"agent_user_id": f.nora, "beats_per_day": 1}); status != 403 {
			t.Fatalf("member set: %d", status)
		}
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-team-pa", f.ownerToken, map[string]any{
			"agent_user_id": f.bot, "beats_per_day": 1}); status != 422 {
			t.Fatalf("donna as team pa: %d", status)
		}
		// Without a Team PA, the member (no ChatGPT) gets no personal nudges: Donna cannot run for them.
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(f.beatsOf(f.owner), ","); got != "donna" {
			t.Fatalf("owner: %q", got)
		}
		if got := f.beatsOf(f.member); len(got) != 0 {
			t.Fatalf("member without a team pa: %v", got)
		}
		// With Nora as the Team PA, the member gets theirs from Nora; the owner still only from Donna.
		pa := f.setTeamPA(2)
		if pa["conversation_id"] != nil || pa["beats_per_day"] != float64(2) || pa["next_beat_at"] == nil {
			t.Fatalf("team pa: %v", pa)
		}
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now+60_000); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(f.beatsOf(f.owner), ","); got != "donna" {
			t.Fatalf("owner with a team pa: %q", got)
		}
		if got := strings.Join(f.beatsOf(f.member), ","); got != "nora" {
			t.Fatalf("member fallback: %q", got)
		}
		_, view := call(t, f.server, "GET", f.ws+"/agent-heartbeats", f.memberToken, nil)
		for _, item := range view["heartbeats"].([]any) {
			beat := item.(map[string]any)
			if beat["agent_user_id"] == f.nora.String() && (beat["personal"] != true || beat["team_pa"] != true) {
				t.Fatalf("member's view of nora: %v", beat)
			}
		}
		// The member connects ChatGPT: Donna takes over, Nora's personal beat for them goes off.
		f.exec("INSERT INTO agent_credentials (user_id, sealed, account_id, created_at, updated_at) VALUES ($1, $2, NULL, $3, $3)",
			f.member, []byte{1}, timestamp.Now())
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now+120_000); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(f.beatsOf(f.member), ","); got != "donna" {
			t.Fatalf("member with chatgpt: %q", got)
		}
		// An admin switches Donna's heartbeat off: the Team PA gives everyone their nudges, still one each.
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-heartbeat-defaults/"+f.bot, f.ownerToken,
			map[string]any{"enabled": false}); status != 204 {
			t.Fatalf("donna off: %d", status)
		}
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now+180_000); err != nil {
			t.Fatal(err)
		}
		for _, user := range []id.ID{f.owner, f.member} {
			if got := strings.Join(f.beatsOf(user), ","); got != "nora" {
				t.Fatalf("%v with donna off: %q", user, got)
			}
		}
	})
}

func TestTheTeamBeatRunsPerWorkspaceInTheTeamChannelWithTeamItemsOnly(t *testing.T) {
	testdb.EachBackendNamed(t, "go_team_beat_", func(t *testing.T, database *db.Database) {
		f := newTeamFixture(t, database)
		ctx := context.Background()
		now := time.Now().UnixMilli()
		overdue := now - time.Hour.Milliseconds()
		public := f.task("OPS", false, &overdue, nil)
		private := f.task("HR", true, &overdue, nil)
		f.setTeamPA(1)
		f.setThread("idle")
		for _, input := range f.pending() {
			f.ack(input["message_id"].(string))
		}
		f.exec("UPDATE agent_team_pa SET next_beat_at = $1", now-1000)
		round, err := f.runner.RunDue(ctx, now)
		if err != nil || round.WakesStarted != 1 {
			t.Fatalf("team beat: %+v %v", round, err)
		}
		inputs := f.pending()
		if len(inputs) != 1 {
			t.Fatalf("inputs: %v", inputs)
		}
		input := inputs[0]
		wake := input["wake"].(map[string]any)
		body := input["body"].(string)
		if wake["kind"] != "team" || input["conversation_id"] != f.general || input["root_message_id"] != nil ||
			input["author_id"] != f.owner.String() || input["team_pa"].(map[string]any)["name"] != "Nora" {
			t.Fatalf("input: %v", input)
		}
		if !strings.HasPrefix(body, "Team heartbeat:") || !strings.Contains(body, "[task:"+public.String()+"]") ||
			strings.Contains(body, private.String()) {
			t.Fatalf("team context: %s", body)
		}
		// Once per workspace: the next round starts nothing; the next beat is the next workday at 9.
		if round, err := f.runner.RunDue(ctx, now+60_000); err != nil || round.WakesStarted != 0 {
			t.Fatalf("again: %+v %v", round, err)
		}
		var next int64
		_ = database.Pool().QueryRowContext(ctx, "SELECT next_beat_at FROM agent_team_pa").Scan(&next)
		if zone, _ := time.LoadLocation("America/New_York"); time.UnixMilli(next).In(zone).Hour() != 9 {
			t.Fatalf("next team beat: %v", time.UnixMilli(next).In(zone))
		}
		// The team beat's check acted on the task: it is in the shared log for the team.
		if status, _ := call(t, f.server, "PUT", "/api/internal/agent/wake-runs/"+wake["run_id"].(string)+"/triage",
			approvalSecret, map[string]any{"model": "claude-haiku-5-5", "act": true, "tokens": 10, "invalid": false,
				"items": []string{"task:" + public.String(), "not-an-item"}}); status != 204 {
			t.Fatalf("triage: %d", status)
		}
		if n := f.count("SELECT COUNT(*) FROM agent_nudges WHERE item = $1 AND user_id IS NULL AND source = 'team'",
			"task:"+public.String()); n != 1 {
			t.Fatalf("team nudge: %d", n)
		}
		if n := f.count("SELECT COUNT(*) FROM agent_nudges"); n != 1 {
			t.Fatalf("a bad item was logged: %d", n)
		}
	})
}

func TestAnItemAnotherAgentHandledStaysOutOfTheBeatForTwelveHours(t *testing.T) {
	testdb.EachBackendNamed(t, "go_team_dedupe_", func(t *testing.T, database *db.Database) {
		f := newTeamFixture(t, database)
		ctx := context.Background()
		now := time.Now().UnixMilli()
		overdue := now - time.Hour.Milliseconds()
		task := f.task("ENG", false, &overdue, &f.owner)
		f.used(f.owner, now-time.Hour.Milliseconds())
		f.setTeamPA(1)
		// Nora (the Team PA) nudged the owner about the task an hour ago.
		f.exec("INSERT INTO agent_nudges (id, workspace_id, agent_user_id, user_id, item, source, created_at) "+
			"VALUES ($1, $2, $3, $4, $5, 'team', $6)", id.New(), f.workspace, f.nora, f.owner, "task:"+task.String(), now-time.Hour.Milliseconds())
		if _, err := f.runner.SyncDefaultHeartbeats(ctx, now); err != nil {
			t.Fatal(err)
		}
		f.setThread("idle")
		beatContext := func(at int64) string {
			t.Helper()
			for _, input := range f.pending() {
				f.ack(input["message_id"].(string))
			}
			f.exec("UPDATE agent_wake_runs SET status = 'quiet' WHERE status = 'started'")
			f.exec("UPDATE agent_heartbeats SET next_beat_at = $1 WHERE agent_user_id = $2 AND user_id = $3", at, f.bot, f.owner)
			if round, err := f.runner.RunDue(ctx, at); err != nil || round.WakesStarted < 1 {
				t.Fatalf("beat: %+v %v", round, err)
			}
			var text string
			if err := database.Pool().QueryRowContext(ctx, "SELECT context FROM agent_wake_runs WHERE agent_user_id = $1 "+
				"AND user_id = $2 AND team = 0 ORDER BY started_at DESC LIMIT 1", f.bot, f.owner).Scan(&text); err != nil {
				t.Fatal(err)
			}
			return text
		}
		tag := "[task:" + task.String() + "]"
		// Within 12 hours: Donna's beat leaves the task out of its lists and names who handled it.
		text := beatContext(now)
		handled := strings.Index(text, "Handled lately by another agent")
		if handled < 0 || strings.Contains(text[:handled], tag) || !strings.Contains(text[handled:], tag+" by Nora") {
			t.Fatalf("within 12 h: %s", text)
		}
		// After 12 hours the task comes back.
		text = beatContext(now + 13*time.Hour.Milliseconds())
		if !strings.Contains(text, tag+" ENG-") || strings.Contains(text, "Handled lately by another agent") {
			t.Fatalf("after 12 h: %s", text)
		}
	})
}

func TestAPAHandsAJobOverToTheOtherAsItsOwnFollowup(t *testing.T) {
	testdb.EachBackendNamed(t, "go_team_handover_", func(t *testing.T, database *db.Database) {
		f := newTeamFixture(t, database)
		ctx := context.Background()
		// Without a Team PA there is nobody to hand over to.
		if got := f.tool("handover", map[string]any{"title": "x", "note": "y"}); got["status"] != "refused" {
			t.Fatalf("no team pa: %v", got)
		}
		f.setTeamPA(1)
		task := f.task("OPS", false, nil, nil)
		got := f.tool("handover", map[string]any{"title": "Deploy checklist", "note": "The team needs a checklist for Friday's deploy.",
			"item": "task:" + task.String()})
		if got["status"] != "ok" {
			t.Fatalf("handover: %v", got)
		}
		record := got["result"].(map[string]any)
		// From the driver's DM with Donna: Nora answers in the driver's DM with Nora, never the team channel.
		noraDM := noraDMOf(t, f)
		if record["agent_user_id"] != f.nora.String() || !strings.HasPrefix(record["title"].(string), "Handover from ") ||
			record["conversation_id"] != noraDM || record["conversation_id"] == f.general ||
			!strings.Contains(record["note"].(string), "[task:"+task.String()+"]") {
			t.Fatalf("record: %v", record)
		}
		// It is due now: Nora wakes up with it in that DM, as the person who handed it over.
		f.setThread("idle")
		for _, input := range f.pending() {
			f.ack(input["message_id"].(string))
		}
		if round, err := f.runner.RunDue(ctx, time.Now().UnixMilli()+1000); err != nil || round.WakesStarted != 1 {
			t.Fatalf("receiver: %+v %v", round, err)
		}
		inputs := f.pending()
		if len(inputs) != 1 || inputs[0]["agent"].(map[string]any)["user_id"] != f.nora.String() ||
			inputs[0]["wake"].(map[string]any)["kind"] != "followup" || inputs[0]["conversation_id"] != noraDM {
			t.Fatalf("receiver input: %v", inputs)
		}
		// The handover is not "handled": Nora is not told to stay quiet about its own job.
		if n := f.count("SELECT COUNT(*) FROM agent_nudges"); n != 0 {
			t.Fatalf("handover logged as handled: %d", n)
		}
	})
}

func TestTheTeamBeatFollowsTheWorkDaysOfWhoSetIt(t *testing.T) {
	testdb.EachBackendNamed(t, "go_team_work_days_", func(t *testing.T, database *db.Database) {
		f := newTeamFixture(t, database)
		ctx := context.Background()
		f.exec("UPDATE users SET timezone = 'Asia/Jerusalem' WHERE id = $1", f.owner)
		f.setTeamPA(1)
		jerusalem, _ := time.LoadLocation("Asia/Jerusalem")
		thursday := time.Date(2026, 12, 10, 18, 0, 0, 0, jerusalem).UnixMilli()
		f.exec("UPDATE agent_team_pa SET next_beat_at = $1", thursday-1000)
		f.setThread("idle")
		if round, err := f.runner.RunDue(ctx, thursday); err != nil || round.WakesStarted != 1 {
			t.Fatalf("thursday team beat: %+v %v", round, err)
		}
		var next int64
		_ = database.Pool().QueryRowContext(ctx, "SELECT next_beat_at FROM agent_team_pa").Scan(&next)
		if got := time.UnixMilli(next).In(jerusalem); got.Weekday() != time.Sunday || got.Hour() != 9 {
			t.Fatalf("after Thursday: %v", got)
		}
		// The setter changes their work days: the team beat moves with them.
		if status, _ := call(t, f.server, "PUT", f.ws+"/agent-work-days", f.ownerToken, map[string]any{"days": []int{1, 2, 3, 4, 5}}); status != 200 {
			t.Fatalf("days: %d", status)
		}
		_ = database.Pool().QueryRowContext(ctx, "SELECT next_beat_at FROM agent_team_pa").Scan(&next)
		if got := time.UnixMilli(next).In(jerusalem); got.Weekday() == time.Sunday || got.Weekday() == time.Saturday {
			t.Fatalf("after the change: %v", got)
		}
	})
}
