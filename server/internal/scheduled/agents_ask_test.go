package scheduled_test

// Agents ask each other (docs/agent.md, "Agents ask each other"): an agent's send_direct_message to another Orbit agent
// is a handover to it, for the same driver; the self check, the depth and rate caps, "Who can use this agent", and the
// agents list that list_members shows, on both databases.

import (
	"context"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestOrbitAgentsAskEachOtherThroughAHandover(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agents_ask_", func(t *testing.T, database *db.Database) {
		f := newTeamFixture(t, database)
		ctx := context.Background()
		message := func(token, conversation, to, text string) map[string]any {
			t.Helper()
			status, body := call(t, f.server, "POST", f.ws+"/agent-tools/message", token, map[string]any{
				"tool": "send_direct_message", "to": to, "text": text, "call_id": id.New().String(),
				"conversation_id": conversation, "root_message_id": nil})
			if status != 200 {
				t.Fatalf("message %s: %d %v", to, status, body)
			}
			return body
		}
		refused := func(body map[string]any, why string) {
			t.Helper()
			if body["status"] != "refused" || !strings.Contains(body["detail"].(string), why) {
				t.Fatalf("want refused %q: %v", why, body)
			}
		}
		handovers := func(receiver string) []int64 {
			t.Helper()
			rows, err := database.Pool().QueryContext(ctx, "SELECT handover_depth FROM agent_followups WHERE agent_user_id = $1 "+
				"AND handover_depth > 0 ORDER BY created_at, id", receiver)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var out []int64
			for rows.Next() {
				var depth int64
				_ = rows.Scan(&depth)
				out = append(out, depth)
			}
			return out
		}
		var donnaName string
		_ = database.Pool().QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", f.bot).Scan(&donnaName)

		// Donna → Nora: a handover, no approval, Nora's own job in its DM with the driver.
		got := message(f.agentToken, f.thread, "@Nora", "Please onboard yourself: read the projects and brief David.")
		result, _ := got["result"].(map[string]any)
		if got["status"] != "ok" || result["kind"] != "handover" || result["handed_over_to"] != "Nora" ||
			!strings.HasPrefix(result["place"].(string), "the DM with") {
			t.Fatalf("donna → nora: %v", got)
		}
		if depths := handovers(f.nora.String()); len(depths) != 1 || depths[0] != 1 {
			t.Fatalf("nora's handover: %v", depths)
		}
		if n := f.count("SELECT COUNT(*) FROM agent_drive_approvals"); n != 0 {
			t.Fatalf("a handover asked for approval: %d", n)
		}
		var note string
		_ = database.Pool().QueryRowContext(ctx, "SELECT note FROM agent_followups WHERE agent_user_id = $1", f.nora).Scan(&note)
		if !strings.HasPrefix(note, donnaName+" handed this job over to you") || !strings.Contains(note, "onboard yourself") {
			t.Fatalf("note: %q", note)
		}
		// Itself: "That is you" (by name and by id).
		refused(message(f.agentToken, f.thread, f.bot, "hi"), "That is you")
		refused(message(f.agentToken, f.thread, donnaName, "hi"), "That is you")

		// Nora → Donna, from Nora's run in its DM with the driver: Donna is another agent, not Nora.
		noraDM := id.MustParse(noraDMOf(t, f))
		noraKey := agent.AgentThreadKey(&f.nora, noraDM)
		if code, _ := call(t, f.server, "PUT", "/api/internal/agent/threads/"+noraKey.String(), approvalSecret, map[string]any{
			"workspace_id": f.workspace, "conversation_id": noraDM, "root_message_id": nil, "status": "running",
			"driver_user_id": f.owner, "waiting_for_user_id": nil, "agent_user_id": f.nora}); code != 204 {
			t.Fatalf("nora thread: %d", code)
		}
		status, session := call(t, f.server, "POST", "/api/internal/agent/sessions", approvalSecret, map[string]any{
			"user_id": f.owner, "workspace_id": f.workspace, "thread_key": noraKey, "agent_user_id": f.nora})
		if status != 200 {
			t.Fatalf("nora session: %d %v", status, session)
		}
		noraToken := session["token"].(string)
		refused(message(noraToken, noraDM.String(), "Nora", "hi"), "That is you")
		// Nora is working on Donna's handover (depth 1): its handover to Donna is depth 2.
		var followup string
		_ = database.Pool().QueryRowContext(ctx, "SELECT id FROM agent_followups WHERE agent_user_id = $1", f.nora).Scan(&followup)
		run := id.New()
		f.exec("INSERT INTO agent_wake_runs (id, workspace_id, agent_user_id, user_id, kind, followup_id, context, status, "+
			"started_at) VALUES ($1, $2, $3, $4, 'followup', $5, '', 'started', $6)", run, f.workspace, f.nora, f.owner,
			followup, timestamp.Now())
		got = message(noraToken, noraDM.String(), donnaName, "Onboard Nora: walk it through the projects.")
		if got["status"] != "ok" || got["result"].(map[string]any)["handed_over_to"] != donnaName {
			t.Fatalf("nora → donna: %v", got)
		}
		if depths := handovers(f.bot); len(depths) != 1 || depths[0] != 2 {
			t.Fatalf("donna's handover: %v", depths)
		}
		// Donna works on that depth-2 handover: it cannot hand the job on (no loops).
		var donnaJob string
		_ = database.Pool().QueryRowContext(ctx, "SELECT id FROM agent_followups WHERE agent_user_id = $1", f.bot).Scan(&donnaJob)
		f.exec("UPDATE agent_followups SET thread_key = $1 WHERE id = $2", f.thread, donnaJob)
		f.exec("INSERT INTO agent_wake_runs (id, workspace_id, agent_user_id, user_id, kind, followup_id, context, status, "+
			"started_at) VALUES ($1, $2, $3, $4, 'followup', $5, '', 'started', $6)", id.New(), f.workspace, f.bot, f.owner,
			donnaJob, timestamp.Now())
		refused(message(f.agentToken, f.thread, "Nora", "back to you"), "already handed over twice")
		refused(f.tool("handover", map[string]any{"to": "Nora", "title": "x", "note": "y"}), "already handed over twice")
		f.exec("UPDATE agent_wake_runs SET status = 'messaged'")

		// The handover tool with to: any Orbit agent the driver may use; an unknown name is refused.
		if got := f.tool("handover", map[string]any{"to": "Nora", "title": "Deploy checklist", "note": "Make it."}); got["status"] != "ok" {
			t.Fatalf("handover to: %v", got)
		}
		refused(f.tool("handover", map[string]any{"to": "Zed", "title": "x", "note": "y"}), "No Orbit agent")
		refused(f.tool("handover", map[string]any{"to": donnaName, "title": "x", "note": "y"}), "That is you")

		// "Who can use this agent": Nora only for others now, so Donna cannot reach it for this driver.
		f.exec("UPDATE agent_profiles SET selected_users_only = 1 WHERE user_id = $1", f.nora)
		f.exec("DELETE FROM agent_profile_users WHERE agent_id IN (SELECT id FROM agent_profiles WHERE user_id = $1)", f.nora)
		refused(message(f.agentToken, f.thread, "Nora", "hi"), "No member of this workspace is named")
		refused(f.tool("handover", map[string]any{"to": "Nora", "title": "x", "note": "y"}), "No Orbit agent")
		f.exec("UPDATE agent_profiles SET selected_users_only = 0 WHERE user_id = $1", f.nora)

		// The rate cap: at most MaxHandoversPerHour for one person per hour.
		for i := 0; i < 10; i++ {
			f.exec("INSERT INTO agent_followups (id, workspace_id, agent_user_id, user_id, conversation_id, thread_key, title, "+
				"note, time_zone, status, created_at, updated_at, handover_depth) VALUES ($1, $2, $3, $4, $5, $5, 'x', 'y', 'UTC', "+
				"'done', $6, $6, 1)", id.New(), f.workspace, f.nora, f.owner, f.thread, timestamp.Now())
		}
		refused(message(f.agentToken, f.thread, "Nora", "one more"), "in the last hour")
	})
}

func TestTheAgentsListMarksOrbitAndExternalAgentsAndTheirRoles(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agents_list_", func(t *testing.T, database *db.Database) {
		f := newTeamFixture(t, database)
		f.setTeamPA(1)
		cody := testdb.User(t, database, "cody@example.com")
		testdb.Member(t, database, f.workspace, cody, "member")
		f.exec("INSERT INTO agent_profiles (id, workspace_id, user_id, created_at, updated_at, kind, scopes, allow_dms) "+
			"VALUES ($1, $2, $3, $4, $4, 'external', 'chat:read', 0)", id.New(), f.workspace, cody, timestamp.Now())
		status, body := call(t, f.server, "GET", f.ws+"/agent-tools/agents", f.agentToken, nil)
		if status != 200 {
			t.Fatalf("agents: %d %v", status, body)
		}
		seen := map[string]string{}
		for _, raw := range body["agents"].([]any) {
			a := raw.(map[string]any)
			role, _ := a["role"].(string)
			seen[a["user_id"].(string)] = a["kind"].(string) + "/" + role + "/" + map[bool]string{true: "ask", false: "no"}[a["can_ask"] == true]
		}
		if seen[f.bot] != "internal/personal_pa/ask" || seen[f.nora.String()] != "internal/team_pa/ask" ||
			seen[cody.String()] != "external//no" || len(seen) != 3 {
			t.Fatalf("agents: %v", seen)
		}
		// A person's session (not an agent run) may not read it.
		if status, _ := call(t, f.server, "GET", f.ws+"/agent-tools/agents", f.ownerToken, nil); status != 403 {
			t.Fatalf("person: %d", status)
		}
	})
}

// noraDMOf is the driver's DM with Nora.
func noraDMOf(t *testing.T, f *teamFixture) string {
	t.Helper()
	status, body := call(t, f.server, "POST", f.ws+"/chat/dms", f.ownerToken, map[string]any{"user_ids": []string{f.nora.String()}})
	if status != 200 && status != 201 {
		t.Fatalf("nora dm: %d %v", status, body)
	}
	return body["result"].(map[string]any)["id"].(string)
}

// channelRun starts the default agent's run for the owner in a new thread of #general and returns (root, session
// token).
func channelRun(t *testing.T, f *teamFixture) (string, string) {
	t.Helper()
	status, body := call(t, f.server, "POST", f.ws+"/chat/conversations/"+f.general+"/messages", f.ownerToken,
		map[string]any{"body": "Can someone look at the supplier mailboxes?", "nonce": id.New().String()})
	if status != 200 && status != 201 {
		t.Fatalf("channel message: %d %v", status, body)
	}
	root := body["result"].(map[string]any)["id"].(string)
	if code, _ := call(t, f.server, "PUT", "/api/internal/agent/threads/"+root, approvalSecret, map[string]any{
		"workspace_id": f.workspace, "conversation_id": f.general, "root_message_id": root, "status": "running",
		"driver_user_id": f.owner, "waiting_for_user_id": nil}); code != 204 {
		t.Fatalf("channel thread: %d", code)
	}
	status, session := call(t, f.server, "POST", "/api/internal/agent/sessions", approvalSecret, map[string]any{
		"user_id": f.owner, "workspace_id": f.workspace, "thread_key": root})
	if status != 200 {
		t.Fatalf("channel session: %d %v", status, session)
	}
	return root, session["token"].(string)
}

// A handover answers the driver where they asked: from a channel thread in that thread, from a DM in the driver's DM
// with the receiver; never in the Team PA's team channel (2026-12-16: Nora answered a DM's mailbox job in #general).
func TestAHandoverAnswersTheDriverWhereTheyAskedNeverTheTeamChannel(t *testing.T) {
	testdb.EachBackendNamed(t, "go_handover_place_", func(t *testing.T, database *db.Database) {
		f := newTeamFixture(t, database)
		ctx := context.Background()
		f.setTeamPA(1)
		place := func(followup string) (string, *string, string) {
			t.Helper()
			var conversation, key string
			var root *string
			if err := database.Pool().QueryRowContext(ctx, "SELECT conversation_id, root_message_id, thread_key "+
				"FROM agent_followups WHERE id = $1", followup).Scan(&conversation, &root, &key); err != nil {
				t.Fatal(err)
			}
			return conversation, root, key
		}
		// From the driver's DM with Donna, also by send_direct_message: the driver's DM with Nora.
		status, got := call(t, f.server, "POST", f.ws+"/agent-tools/message", f.agentToken, map[string]any{
			"tool": "send_direct_message", "to": "Nora", "text": "Create product.team@mail.wellrox.com.",
			"call_id": id.New().String(), "conversation_id": f.thread, "root_message_id": nil})
		if status != 200 || got["status"] != "ok" {
			t.Fatalf("dm handover: %d %v", status, got)
		}
		noraDM := noraDMOf(t, f)
		conversation, root, key := place(got["result"].(map[string]any)["followup_id"].(string))
		if conversation != noraDM || root != nil || key != agent.AgentThreadKey(&f.nora, id.MustParse(noraDM)).String() {
			t.Fatalf("from a DM: %s %v %s", conversation, root, key)
		}

		// From a thread of a channel the driver is in: that thread, Nora joins the channel.
		threadRoot, token := channelRun(t, f)
		status, got = call(t, f.server, "POST", f.ws+"/agent-tools/scheduled", token, map[string]any{
			"tool": "handover", "arguments": map[string]any{"to": "Nora", "title": "Mailboxes", "note": "Check them."},
			"conversation_id": f.general, "root_message_id": threadRoot})
		if status != 200 || got["status"] != "ok" {
			t.Fatalf("thread handover: %d %v", status, got)
		}
		conversation, root, key = place(got["result"].(map[string]any)["id"].(string))
		if conversation != f.general || root == nil || *root != threadRoot ||
			key != agent.AgentThreadKey(&f.nora, id.MustParse(threadRoot)).String() {
			t.Fatalf("from a thread: %s %v %s", conversation, root, key)
		}
		if n := f.count("SELECT COUNT(*) FROM chat_members WHERE conversation_id = $1 AND user_id = $2", f.general, f.nora); n != 1 {
			t.Fatalf("nora joined: %d", n)
		}
		// No follow-up of any handover sits at the team channel's top level.
		if n := f.count("SELECT COUNT(*) FROM agent_followups WHERE handover_depth > 0 AND conversation_id = $1 "+
			"AND root_message_id IS NULL", f.general); n != 0 {
			t.Fatalf("team channel follow-ups: %d", n)
		}
	})
}

// From a run in a channel thread, the agent can message its own driver: the text goes into their private DM with the
// agent, never into the thread ("Orbit won't let me message you from this thread", 2026-12-16).
func TestTheAgentMessagesItsDriverPrivatelyFromAChannelRun(t *testing.T) {
	testdb.EachBackendNamed(t, "go_message_driver_", func(t *testing.T, database *db.Database) {
		f := newTeamFixture(t, database)
		ctx := context.Background()
		message := func(token, conversation string, root *string, text string) map[string]any {
			t.Helper()
			status, body := call(t, f.server, "POST", f.ws+"/agent-tools/message", token, map[string]any{
				"tool": "send_direct_message", "to": f.owner.String(), "text": text, "call_id": id.New().String(),
				"conversation_id": conversation, "root_message_id": root})
			if status != 200 {
				t.Fatalf("message: %d %v", status, body)
			}
			return body
		}
		threadRoot, token := channelRun(t, f)
		got := message(token, f.general, &threadRoot, "Supplier mailbox: 3 unread mails from Acme.")
		result, _ := got["result"].(map[string]any)
		if got["status"] != "ok" || result["conversation_id"] != f.thread || result["kind"] != "driver" {
			t.Fatalf("to the driver: %v", got)
		}
		var author, conversation string
		if err := database.Pool().QueryRowContext(ctx, "SELECT author_id, conversation_id FROM chat_messages WHERE id = $1",
			result["message_id"]).Scan(&author, &conversation); err != nil {
			t.Fatal(err)
		}
		if author != f.bot || conversation != f.thread {
			t.Fatalf("posted: %s in %s", author, conversation)
		}
		if n := f.count("SELECT COUNT(*) FROM chat_messages WHERE conversation_id = $1 AND body LIKE '%Acme%'", f.general); n != 0 {
			t.Fatalf("private text in the channel: %d", n)
		}
		if n := f.count("SELECT COUNT(*) FROM agent_drive_approvals"); n != 0 {
			t.Fatalf("asked for approval: %d", n)
		}
		// In the driver's DM with the agent itself: answer there.
		got = message(f.agentToken, f.thread, nil, "hi")
		if got["status"] != "refused" || !strings.Contains(got["detail"].(string), "answer them here") {
			t.Fatalf("in the DM: %v", got)
		}
	})
}
