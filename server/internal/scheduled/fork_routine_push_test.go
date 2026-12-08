package scheduled_test

// Fork: a routine run's "is starting" header is posted without a push: the run's answer edits it and notifies, so a
// routine gives one notification, with its result. A reminder notifies when it is sent.

import (
	"context"
	"net/http/httptest"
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

func TestARoutinesHeaderIsPostedWithoutAPush(t *testing.T) {
	testdb.EachBackendNamed(t, "go_fork_routine_push_", func(t *testing.T, database *db.Database) {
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
		// The owner signed in with ChatGPT: the run starts.
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_credentials (user_id, sealed, created_at, updated_at) "+
			"VALUES ($1, $2, 1, 1)", owner, []byte{1}); err != nil {
			t.Fatal(err)
		}
		base := "/api/v1/workspaces/" + workspace.String()
		status, routine := call(t, server, "POST", base+"/routines", token, map[string]any{"name": "Daily",
			"prompt": "Summarize the day", "schedule": "0 9 * * *", "time_zone": "UTC"})
		if status != 200 {
			t.Fatalf("create: %d %v", status, routine)
		}
		sendAt := time.Now().Add(2 * time.Minute).UTC()
		if status, reminder := call(t, server, "POST", base+"/scheduled-messages", token, map[string]any{"kind": "reminder",
			"body": "Call Dana", "send_at": sendAt.Format(time.RFC3339)}); status != 200 {
			t.Fatalf("reminder: %d %v", status, reminder)
		}
		if _, err := database.Pool().ExecContext(ctx, "UPDATE agent_routines SET next_run_at = $1 WHERE id = $2",
			sendAt.UnixMilli(), routine["id"]); err != nil {
			t.Fatal(err)
		}
		round, err := runner.RunDue(ctx, sendAt.UnixMilli()+1)
		if err != nil {
			t.Fatal(err)
		}
		if round.MessagesSent != 1 || round.RoutinesStarted != 1 {
			t.Fatalf("round: %+v", round)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(pushed) != 1 || pushed[0] != "⏰ Reminder: Call Dana" {
			t.Fatalf("pushed: %q", pushed)
		}
	})
}
