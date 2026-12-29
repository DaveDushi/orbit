package agent

// Unit tests of the scope layer, inputs, routes, settings, sandbox and profile rules.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const testWorkspace = "0199c3a0-0000-7000-8000-000000000001"

func wsPath(rest string) string { return "/api/v1/workspaces/" + testWorkspace + rest }

func TestNoGithubRouteIsAllowed(t *testing.T) {
	for _, c := range [][2]string{{"GET", "/projects/abc/github/pulls"}, {"GET", "/projects/abc/github"},
		{"GET", "/github/pulls/acme/repo/1"}, {"POST", "/github/pulls/acme/repo/1/merge"},
		{"DELETE", "/github/pulls/acme/repo/1/branch"}, {"GET", "/github/me"}, {"PUT", "/github/client"}} {
		if Allows(testWorkspace, c[0], wsPath(c[1])) {
			t.Errorf("%s %s allowed", c[0], c[1])
		}
	}
}

func TestWorkRoutesOfItsWorkspaceAreAllowed(t *testing.T) {
	for _, c := range [][2]string{{"GET", "/tasks"}, {"POST", "/tasks"}, {"PATCH", "/tasks/abc"}, {"GET", "/pages/search"},
		{"PATCH", "/pages/abc"}, {"GET", "/pages/abc/files"}, {"GET", "/pages/abc/files/def/content"},
		{"PUT", "/pages/abc/files/def/content"}, {"POST", "/tasks/abc/comments"}, {"GET", "/chat/threads/abc"},
		{"GET", "/chat/files/abc/content"}, {"GET", "/chat/files/abc"}, {"GET", "/chat/conversations/abc/files"},
		{"GET", "/members"}, {"GET", ""}, {"POST", "/agent-memory/team"}, {"GET", "/agent-memory/private/wake"},
		{"GET", "/agent-tools"}, {"POST", "/agent-tools/call"}, {"POST", "/agent-tools/drive"},
		{"POST", "/agent-tools/scheduled"}, {"POST", "/agent-tools/trash"}, {"POST", "/agent-tools/mail"},
		{"DELETE", "/tasks/abc/followers/me"},
		{"DELETE", "/tasks/abc/linked-docs/def"}, {"POST", "/tasks/abc/drive-links"},
		{"DELETE", "/tasks/abc/drive-links/def"}, {"DELETE", "/pages/abc/drive-files/x"}, {"POST", "/pages/abc/restore"},
		{"GET", "/agent-tools/skills/pdf-forms/files/scripts/fill.sh"}, {"GET", "/routines"},
		{"GET", "/scheduled-messages"}} {
		if !Allows(testWorkspace, c[0], wsPath(c[1])) {
			t.Errorf("%s %s refused", c[0], c[1])
		}
	}
}

func TestAccountAccessAndAdminRoutesAreRefused(t *testing.T) {
	for _, c := range [][2]string{{"POST", "/api-tokens"}, {"GET", "/api-tokens"}, {"GET", "/mail/threads"},
		{"POST", "/mail/drafts/abc/send"}, {"POST", "/mail/domains"},
		{"DELETE", "/databases/abc/properties/def"}, {"DELETE", "/databases/abc/views/def"},
		{"POST", "/databases/abc/rows/trash"}, {"GET", "/agent-skills"}, {"POST", "/agent-skills/install"},
		{"PATCH", "/agent-skills/abc"}, {"GET", "/audit"}, {"POST", "/invitations"}, {"PATCH", "/members/abc"},
		{"DELETE", "/members/abc"}, {"PUT", "/members/abc/custom-role"}, {"GET", "/roles"}, {"POST", "/roles"},
		{"PATCH", "/roles/abc"}, {"GET", "/project-grants"}, {"PUT", "/project-grants"},
		{"DELETE", "/project-grants/abc/def"}, {"POST", "/transfer-ownership"}, {"PUT", "/storage/bucket"},
		{"POST", "/imports/notion"}, {"POST", "/exports"}, {"GET", "/exports/abc/download"}, {"PATCH", ""},
		{"DELETE", ""}, {"GET", "/agent"}, {"PUT", "/agent"}, {"DELETE", "/agent-memory/team/memories/3"},
		{"DELETE", "/agent-memory/private/summaries/0-1"}, {"GET", "/agent-integrations"},
		{"POST", "/agent-integrations/abc/test"}, {"GET", "/apps"}, {"GET", "/apps/demo/frame"},
		{"GET", "/workspace-apps"}, {"POST", "/workspace-apps/abc/rotate-secret"}, {"GET", "/agents"},
		{"POST", "/agents"}, {"PATCH", "/agents/abc"}, {"GET", "/bots"}, {"POST", "/bots/abc/secret"},
		{"POST", "/chat/files"}, {"GET", "/chat/files"}, {"PUT", "/chat/files/abc/content"},
		{"GET", "/chat/files//content"}, {"GET", "/chat/files/abc/def/content"}, {"GET", "/chat/filesabc/content"},
		{"GET", "/chat/files/abc/preview"}, {"DELETE", "/chat/files/abc"}, {"GET", "/drive/nodes"},
		{"POST", "/drive/nodes/abc/trash"}, {"POST", "/drive/nodes/abc/shares"}, {"DELETE", "/drive/nodes/abc"},
		{"POST", "/drive/trash/empty"}, {"POST", "/routines"}, {"POST", "/scheduled-messages"},
		{"PATCH", "/routines/abc"}, {"DELETE", "/routines/abc"}, {"POST", "/routines/abc"},
		{"PATCH", "/scheduled-messages/abc"}, {"DELETE", "/scheduled-messages/abc"}, {"DELETE", "/pages/abc"},
		{"DELETE", "/pages/abc/permanent"}, {"POST", "/pages/trash/empty"}, {"DELETE", "/tasks/abc"},
		{"DELETE", "/tasks/abc/permanent"}, {"POST", "/tasks/trash/empty"}, {"DELETE", "/projects/abc"},
		{"DELETE", "/projects/abc/permanent"}, {"PUT", "/projects/abc/icon"}, {"DELETE", "/projects/abc/icon"}} {
		if Allows(testWorkspace, c[0], wsPath(c[1])) {
			t.Errorf("%s %s allowed", c[0], c[1])
		}
	}
	for _, other := range []string{"/api/v1/auth/me", "/api/v1/auth/password", "/api/v1/admin/users",
		"/api/v1/admin/agent", "/api/v1/admin/agent/model", "/api/v1/workspaces",
		"/api/v1/workspaces/0199c3a0-0000-7000-8000-000000000002/tasks",
		"/api/v1/workspaces/0199c3a0-0000-7000-8000-0000000000012/tasks", "/api/internal/agent/inputs", "/mcp",
		"/api/public/v1/me", "/api/public/v1/workspaces/0199c3a0-0000-7000-8000-000000000001/tasks/trash"} {
		if Allows(testWorkspace, http.MethodGet, other) {
			t.Errorf("GET %s allowed", other)
		}
	}
}

func TestADryRunReadsAndReachesOnlyTheAgentToolRoutes(t *testing.T) {
	for _, c := range [][2]string{{"GET", "/tasks"}, {"GET", "/chat/search"}, {"POST", "/agent-tools/call"},
		{"POST", "/agent-tools/drive"}, {"POST", "/agent-tools/scheduled"}, {"POST", "/agent-tools/shopify-image"},
		{"POST", "/agent-tools/trash"}, {"POST", "/agent-tools/mail"}, {"POST", "/databases/abc/query"},
		{"POST", "/databases/abc/agent-query"}} {
		if !DryAllows(c[0], wsPath(c[1])) {
			t.Errorf("%s %s refused", c[0], c[1])
		}
	}
	for _, c := range [][2]string{{"POST", "/tasks"}, {"PATCH", "/tasks/abc"}, {"POST", "/tasks/abc/comments"},
		{"PUT", "/tasks/abc/followers/me"}, {"POST", "/pages"}, {"PATCH", "/pages/abc"},
		{"PUT", "/pages/abc/files/def/content"}, {"POST", "/pages/abc/drive-files"},
		{"POST", "/chat/conversations/abc/messages"}, {"POST", "/agent-memory/team"},
		{"POST", "/agent-memory/team/summaries"}, {"DELETE", "/pages/abc/drive-files/x"},
		{"POST", "/databases/abc/agent-rows"}, {"PATCH", "/databases/abc/agent-rows/def"},
		{"POST", "/databases/abc/rows"}, {"POST", "/pages/query"}} {
		if DryAllows(c[0], wsPath(c[1])) {
			t.Errorf("%s %s allowed", c[0], c[1])
		}
	}
}

func TestACustomAgentReachesOnlyItsToolsRoutes(t *testing.T) {
	tasksOnly := []string{"search_tasks"}
	if !ToolsAllow(tasksOnly, "GET", "tasks") || !ToolsAllow(tasksOnly, "GET", "") || !ToolsAllow(tasksOnly, "GET", "members") {
		t.Fatal("task reads and the workspace are refused")
	}
	if ToolsAllow(tasksOnly, "POST", "tasks") || ToolsAllow(tasksOnly, "GET", "pages") ||
		ToolsAllow(tasksOnly, "GET", "routines") || ToolsAllow(tasksOnly, "GET", "unknown") {
		t.Fatal("a route of another tool is allowed")
	}
	if !ToolsAllow([]string{"add_database_row"}, "POST", "databases/x/agent-rows") ||
		ToolsAllow([]string{"add_database_row"}, "PATCH", "databases/x/agent-rows/y") {
		t.Fatal("database rows")
	}
	if !ToolsAllow(nil, "POST", "agent-tools/jobs/plan") || !ToolsAllow(nil, "GET", "agent-tools/skills/a/files/b") {
		t.Fatal("jobs and skills are for every agent")
	}
	tools, err := CheckedTools([]string{"memory_note", "search_tasks"})
	if err != nil || strings.Join(tools, ",") != "search_tasks,memory_note,memory_summarize" {
		t.Fatalf("checked tools %v %v", tools, err)
	}
	if _, err := CheckedTools([]string{"nope"}); err == nil {
		t.Fatal("an unknown tool passes")
	}
	if !DriveToolAllowed([]string{"view_image"}, "drive_fetch") || DriveToolAllowed([]string{"drive_list"}, "drive_fetch") {
		t.Fatal("drive tools")
	}
}

func TestTheRefusalNamesDirectMessagesOnlyWhenTheCardAllowsThem(t *testing.T) {
	channels := []string{"dev", "ops"}
	if text := refusalText("random", channels, true); !strings.HasPrefix(text,
		"I can't help in #random: I work only in #dev, #ops and in direct messages. Ask me here, or ask an owner") {
		t.Fatal(text)
	}
	without := refusalText("random", channels, false)
	if !strings.HasPrefix(without, "I can't help in #random: I work only in #dev, #ops. Ask an owner") ||
		strings.Contains(without, "direct messages") {
		t.Fatal(without)
	}
	if !strings.Contains(refusalText("random", nil, true), "I work only in direct messages. Ask me here") ||
		!strings.Contains(refusalText("random", nil, false), "I do not work in any channel yet. Ask an owner") {
		t.Fatal("no channels")
	}
}

func TestPlainRepliesCountOnlyWhileTheAgentWaitsOrFromTheDriver(t *testing.T) {
	driver, teammate := id.New(), id.New()
	waiting := &threadState{status: threadWaiting, driver: &driver}
	running := &threadState{status: threadRunning, driver: &driver}
	idle := &threadState{status: threadIdle, driver: &driver}
	for _, thread := range []*threadState{nil, idle, waiting, running} {
		if classify(true, thread, teammate) != kindInstruction {
			t.Fatal("a mention is always an instruction")
		}
	}
	if classify(false, waiting, teammate) != kindAnswer || classify(false, waiting, driver) != kindAnswer ||
		classify(false, running, driver) != kindSteer || classify(false, running, teammate) != "" ||
		classify(false, idle, driver) != "" || classify(false, nil, driver) != "" {
		t.Fatal("classify")
	}
}

// A custom agent's thread key is stored, so its derivation must never change.
func TestACustomAgentsThreadKeyIsStable(t *testing.T) {
	agent := id.MustParse("0199c3a0-0000-7000-8000-000000000001")
	base := id.MustParse("0199c3a0-0000-7000-8000-000000000002")
	if got := AgentThreadKey(&agent, base).String(); got != "8a958182-836b-7c95-93f2-02dc3e5fd446" {
		t.Fatal(got)
	}
	if AgentThreadKey(nil, base) != base {
		t.Fatal("the default agent keeps the key")
	}
}

func TestATypedYesIsOnlyAYes(t *testing.T) {
	for _, yes := range []string{"yes", "Yes!", "<@0199c3a0-0000-7000-8000-000000000001> allow it", "ok.", "**Go ahead**",
		"yes, please", "👍 yes"} {
		if !IsTypedYes(yes) {
			t.Errorf("%q is no yes", yes)
		}
	}
	for _, no := range []string{"yes but only for github.com", "no", "allow it and run it again", ""} {
		if IsTypedYes(no) {
			t.Errorf("%q is a yes", no)
		}
	}
}

func TestNamesAndInstructions(t *testing.T) {
	for raw, want := range map[string]string{"  Ada Bot ": "Ada Bot", "Zoë-2.0": "Zoë-2.0", "O'Brien_AI": "O'Brien_AI"} {
		if got, err := CheckedName(raw); err != nil || got != want {
			t.Errorf("%q: %q %v", raw, got, err)
		}
	}
	for _, refused := range []string{"", " ", "A", strings.Repeat("a", 41), "@Bot", "-Bot", "Bot <b>", "Bot\nTwo",
		"Two  spaces", "Bot@home", "#bot"} {
		if _, err := CheckedName(refused); err == nil {
			t.Errorf("%q passes", refused)
		}
	}
	if !SameName("Ada Bot", " ada BOT ") || !SameName("ÉLAN", "élan") || SameName("Ada", "Ada Bot") {
		t.Fatal("same name")
	}
	if text, _ := CheckedTeamInstructions("  Use British English.\r\nBe brief.  "); text != "Use British English.\nBe brief." {
		t.Fatal(text)
	}
	if _, err := CheckedTeamInstructions(strings.Repeat("é", 4000)); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckedTeamInstructions(strings.Repeat("a", 4001)); err == nil {
		t.Fatal("4001 passes")
	}
	if _, err := CheckedTeamInstructions("bell\a"); err == nil {
		t.Fatal("control passes")
	}
}

func TestMonthIsUTC(t *testing.T) {
	if month(1_798_761_599_999) != "2026-12" || month(1_798_761_600_000) != "2027-01" {
		t.Fatal(month(1_798_761_600_000))
	}
}

// Fork: a huddle is a call between people. An agent session reads who is in one, and nothing more: the join
// answers with TURN credentials.
func TestHuddleRoutesAreReadOnlyForAnAgentSession(t *testing.T) {
	for _, c := range [][2]string{{"POST", "/chat/conversations/abc/huddle"}, {"POST", "/chat/huddles/abc/publish"},
		{"POST", "/chat/huddles/abc/subscribe"}, {"POST", "/chat/huddles/abc/renegotiate"},
		{"POST", "/chat/huddles/abc/unpublish"}, {"POST", "/chat/huddles/abc/unsubscribe"},
		{"POST", "/chat/huddles/abc/state"}, {"POST", "/chat/huddles/abc/heartbeat"}, {"POST", "/chat/huddles/abc/leave"},
		{"POST", "/chat/huddles/abc/join"}, {"POST", "/chat/huddles/abc/invite"}, {"POST", "/chat/huddles/abc/decline"},
		{"POST", "/chat/huddles/abc/ringing"}} {
		if Allows(testWorkspace, c[0], wsPath(c[1])) {
			t.Errorf("%s %s allowed", c[0], c[1])
		}
	}
	if !Allows(testWorkspace, http.MethodGet, wsPath("/chat/huddles")) {
		t.Error("GET /chat/huddles refused")
	}
	for _, id := range []string{"join_chat_huddle", "publish_chat_huddle_tracks", "subscribe_chat_huddle_tracks",
		"renegotiate_chat_huddle", "restart_chat_huddle", "unpublish_chat_huddle_tracks", "unsubscribe_chat_huddle_tracks",
		"set_chat_huddle_state", "heartbeat_chat_huddle", "leave_chat_huddle", "join_chat_huddle_by_id",
		"invite_to_chat_huddle", "decline_chat_huddle", "ring_chat_huddle", "save_huddle_settings",
		"remove_huddle_settings", "huddle_settings"} {
		if op := APICatalog().Operation(id); op == nil || op.Kind != APIDenied {
			t.Errorf("orbit_api operation %s: %+v, want denied", id, op)
		}
	}
	if op := APICatalog().Operation("list_chat_huddles"); op == nil || op.Kind != APIRead {
		t.Errorf("orbit_api operation list_chat_huddles: %+v, want a read", op)
	}
}

func TestAgentSessionsNeverDecideSuggestedEdits(t *testing.T) {
	for _, verb := range []string{"accept", "reject"} {
		if Allows(testWorkspace, "POST", wsPath("/pages/abc/threads/def/suggestions/ghi/"+verb)) {
			t.Errorf("%s allowed", verb)
		}
	}
	if !Allows(testWorkspace, "POST", wsPath("/pages/abc/threads/def/comments")) {
		t.Error("comments refused")
	}
}
