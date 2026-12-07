package scheduled_test

// Routines and reminders over HTTP and through the runner, on both databases.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func call(t *testing.T, server *httptest.Server, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	request, _ := http.NewRequest(method, server.URL+path, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(response.Body).Decode(&out)
	return response.StatusCode, out
}

func TestRoutinesAndReminders(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s7b_sched_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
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
		base := "/api/v1/workspaces/" + workspace.String()

		if status, body := call(t, server, "POST", base+"/routines", token, map[string]any{"name": "Daily",
			"prompt": "Summarize", "schedule": "*/5 * * * *", "time_zone": "UTC"}); status != 422 ||
			body["detail"] != "A routine can run at most every 15 minutes." {
			t.Fatalf("too often: %d %v", status, body)
		}
		status, routine := call(t, server, "POST", base+"/routines", token, map[string]any{"name": "Daily",
			"prompt": "Summarize the day", "schedule": "0  9 * * *", "time_zone": "UTC"})
		if status != 200 || routine["schedule"] != "0 9 * * *" || routine["status"] != "active" ||
			routine["next_run_at"] == nil || routine["conversation_kind"] != "dm" || routine["can_edit"] != true {
			t.Fatalf("create: %d %v", status, routine)
		}
		routineID := routine["id"].(string)
		if status, list := call(t, server, "GET", base+"/routines", token, nil); status != 200 ||
			len(list["routines"].([]any)) != 1 {
			t.Fatalf("list: %d %v", status, list)
		}
		if status, paused := call(t, server, "PATCH", base+"/routines/"+routineID, token,
			map[string]any{"status": "paused"}); status != 200 || paused["status"] != "paused" || paused["next_run_at"] != nil {
			t.Fatalf("pause: %d %v", status, paused)
		}
		if status, active := call(t, server, "PATCH", base+"/routines/"+routineID, token,
			map[string]any{"status": "active"}); status != 200 || active["status"] != "active" {
			t.Fatalf("resume: %d %v", status, active)
		}

		// A reminder, due in two minutes; the runner sends it as the agent in the owner's DM.
		sendAt := time.Now().Add(2 * time.Minute).UTC()
		status, reminder := call(t, server, "POST", base+"/scheduled-messages", token, map[string]any{"kind": "reminder",
			"body": "Call Dana", "send_at": sendAt.Format(time.RFC3339)})
		if status != 200 || reminder["status"] != "scheduled" || reminder["kind"] != "reminder" {
			t.Fatalf("reminder: %d %v", status, reminder)
		}
		// The routine is due too, but its creator has no ChatGPT sign-in: the run is skipped.
		if _, err := database.Pool().ExecContext(ctx, "UPDATE agent_routines SET next_run_at = $1 WHERE id = $2",
			sendAt.UnixMilli(), routineID); err != nil {
			t.Fatal(err)
		}
		round, err := runner.RunDue(ctx, sendAt.UnixMilli()+1)
		if err != nil {
			t.Fatal(err)
		}
		if round.MessagesSent != 1 || round.RoutinesSkipped != 1 {
			t.Fatalf("round: %+v", round)
		}
		var body string
		if err := database.Pool().QueryRowContext(ctx, "SELECT body FROM chat_messages WHERE author_id = $1 "+
			"AND nonce = $2", bot, "scheduled:"+reminder["id"].(string)).Scan(&body); err != nil || body != "⏰ Reminder: Call Dana" {
			t.Fatalf("reminder message: %q %v", body, err)
		}
		status, runs := call(t, server, "GET", base+"/routines/"+routineID+"/runs", token, nil)
		list := runs["runs"].([]any)
		if status != 200 || len(list) != 1 || list[0].(map[string]any)["status"] != "skipped" {
			t.Fatalf("runs: %d %v", status, runs)
		}
		if status, _ := call(t, server, "DELETE", base+"/routines/"+routineID, token, nil); status != 204 {
			t.Fatalf("delete: %d", status)
		}
	})
}
