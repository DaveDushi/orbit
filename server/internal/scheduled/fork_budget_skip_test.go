package scheduled_test

// Fork: when the workspace's model budget is used, scheduled runs are skipped without a message or a mention and
// recorded ("Skipped: model budget used"); the owners and admins get one notice for the month; the routine list shows
// the pause; a raised budget lets the next run start, without replaying the missed ones.

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/scheduled"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestAUsedBudgetSkipsScheduledRunsQuietlyWithOneNotice(t *testing.T) {
	testdb.EachBackendNamed(t, "go_fork_budget_skip_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		var mu sync.Mutex
		var pushed []string
		defaultPush := chat.PushChatMessage
		chat.PushChatMessage = func(_ *db.Database, message *chat.MessageRecord) {
			mu.Lock()
			defer mu.Unlock()
			pushed = append(pushed, message.Body)
		}
		t.Cleanup(func() { chat.PushChatMessage = defaultPush })
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		chatStore := chat.NewStore(database)
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1",
			Secret: "0123456789abcdef0123456789abcdef-test"}, Auth: auth, Chat: chatStore})
		store := scheduled.NewStore(database, chatStore)
		runner := scheduled.NewRunner(store, service)
		scheduled.Register(router, auth, store, runner, service)
		server := httptest.NewServer(router)
		t.Cleanup(server.Close)
		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		token := testdb.Session(t, database, owner)
		bot, err := agent.EnsureBot(ctx, database)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := agent.JoinWorkspaces(ctx, database, bot); err != nil {
			t.Fatal(err)
		}
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatal(err)
			}
		}
		// The workspace pays for the default agent, with a $1 budget that is used this month.
		monthKey := time.Now().UTC().Format("2006-01")
		exec("INSERT INTO agent_default_profiles (workspace_id, billing, updated_at) VALUES ($1, 'workspace', 1) "+
			"ON CONFLICT (workspace_id) DO UPDATE SET billing = 'workspace'", workspace)
		exec("INSERT INTO agent_model_keys (workspace_id, provider, sealed, last4, model, budget_micros, updated_at) "+
			"VALUES ($1, 'anthropic', $2, 'abcd', 'claude-sonnet-5-6', 1000000, 1)", workspace, []byte{1})
		exec("INSERT INTO agent_model_usage (workspace_id, month, agent_user_id, user_id, provider, model, requests, "+
			"cost_micros) VALUES ($1, $2, $3, $4, 'anthropic', 'claude-sonnet-5-6', 1, 1000000)", workspace, monthKey,
			bot, owner)

		base := "/api/v1/workspaces/" + workspace.String()
		status, routine := call(t, server, "POST", base+"/routines", token, map[string]any{"name": "Daily",
			"prompt": "Summarize the day", "schedule": "0 9 * * *", "time_zone": "UTC"})
		if status != 200 {
			t.Fatalf("create: %d %v", status, routine)
		}
		routineID := routine["id"].(string)
		botMessages := func() []string {
			t.Helper()
			rows, err := database.Pool().QueryContext(ctx, "SELECT body FROM chat_messages WHERE author_id = $1 "+
				"ORDER BY created_at, id", bot)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var bodies []string
			for rows.Next() {
				var body string
				if err := rows.Scan(&body); err != nil {
					t.Fatal(err)
				}
				bodies = append(bodies, body)
			}
			return bodies
		}
		before := len(botMessages())

		// Two due runs on two days: both skipped and recorded; one notice in all.
		day := time.Now().Add(2 * time.Minute).UTC()
		for range 2 {
			exec("UPDATE agent_routines SET next_run_at = $1 WHERE id = $2", day.UnixMilli(), routineID)
			round, err := runner.RunDue(ctx, day.UnixMilli()+1)
			if err != nil {
				t.Fatal(err)
			}
			if round.RoutinesSkipped != 1 || round.RoutinesStarted != 0 {
				t.Fatalf("round: %+v", round)
			}
			day = day.Add(24 * time.Hour)
		}
		var skipped int
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_routine_runs WHERE routine_id = $1 "+
			"AND status = 'skipped' AND error = $2", routineID, scheduled.BudgetSkipped).Scan(&skipped); err != nil {
			t.Fatal(err)
		}
		if skipped != 2 {
			t.Fatalf("skipped runs: %d", skipped)
		}
		messages := botMessages()[before:]
		if len(messages) != 1 || !strings.Contains(messages[0], "paused until") ||
			!strings.Contains(messages[0], "/settings/agentic/models)") || strings.Contains(messages[0], "<@") {
			t.Fatalf("messages: %q", messages)
		}
		mu.Lock()
		if len(pushed) != 1 || pushed[0] != messages[0] {
			t.Fatalf("pushed: %q", pushed)
		}
		mu.Unlock()

		// The list shows the pause until the 1st of next month.
		_, list := call(t, server, "GET", base+"/routines", token, nil)
		listed := list["routines"].([]any)[0].(map[string]any)
		if until, ok := listed["limit_paused_until"].(float64); !ok ||
			int64(until) != agent.NextMonthStart(time.Now().UnixMilli()) || listed["status"] != "active" {
			t.Fatalf("listed: %v", listed)
		}

		// Usage of another month does not count: a new month runs again.
		if block, err := agent.ScheduledBlock(ctx, database.Pool(), workspace, bot, owner); err != nil ||
			block != agent.BlockBudget {
			t.Fatalf("block: %q %v", block, err)
		}
		exec("UPDATE agent_model_usage SET month = '2000-01' WHERE workspace_id = $1", workspace)
		if block, err := agent.ScheduledBlock(ctx, database.Pool(), workspace, bot, owner); err != nil || block != "" {
			t.Fatalf("new month: %q %v", block, err)
		}
		exec("UPDATE agent_model_usage SET month = $1 WHERE workspace_id = $2", monthKey, workspace)

		// A raised budget: the next run starts, once (the missed days are not replayed), and the list shows no pause.
		exec("UPDATE agent_model_keys SET budget_micros = 5000000 WHERE workspace_id = $1", workspace)
		exec("UPDATE agent_routines SET next_run_at = $1 WHERE id = $2", day.UnixMilli(), routineID)
		round, err := runner.RunDue(ctx, day.Add(3*24*time.Hour).UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		if round.RoutinesStarted != 1 || round.RoutinesSkipped != 0 {
			t.Fatalf("resumed round: %+v", round)
		}
		_, list = call(t, server, "GET", base+"/routines", token, nil)
		if listed := list["routines"].([]any)[0].(map[string]any); listed["limit_paused_until"] != nil {
			t.Fatalf("still paused: %v", listed)
		}
	})
}
