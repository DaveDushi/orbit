package agent_test

// Settings → Agentic → Agents for a member: only the agents they may use, with a short description and whether each
// can run for them now (run_status), and nothing that is only for owners and admins or for other people.

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestMembersSeeWhatTheirAgentsDoAndWhetherTheyCanRun(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agent_member_view_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		store := chat.NewStore(database)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey})
		agent.Register(router, service)
		server := httptest.NewServer(router)
		t.Cleanup(server.Close)
		c := client{t, server}
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		call := func(method, path, token string, body any, want int) map[string]any {
			t.Helper()
			status, answer := c.call(method, path, token, body)
			if status != want {
				t.Fatalf("%s %s: %d %v", method, path, status, answer)
			}
			return answer
		}

		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		ownerToken := testdb.Session(t, database, owner)
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspace, member, "member")
		memberToken := testdb.Session(t, database, member)
		ws := "/api/v1/workspaces/" + workspace.String()
		base := ws + "/agents"

		// #leadership is private (the owner only), #blog public.
		channel := func(name, kind string) string {
			return call("POST", ws+"/chat/conversations", ownerToken, map[string]any{"name": name, "kind": kind}, 200)["result"].(map[string]any)["id"].(string)
		}
		leadership, blog := channel("leadership", "private"), channel("blog", "public")

		// A summary is one line of at most 140 characters, for owners and admins only.
		long := make([]byte, agent.MaxSummaryChars+1)
		for i := range long {
			long[i] = 'a'
		}
		call("POST", base, ownerToken, map[string]any{"name": "Arthur", "summary": string(long)}, 422)
		call("POST", base, ownerToken, map[string]any{"name": "Arthur", "summary": "two\nlines"}, 422)
		arthur := call("POST", base, ownerToken, map[string]any{"name": "Arthur", "summary": "  Finds facts in Docs.  ",
			"channel_ids": []string{leadership, blog}}, 200)
		if arthur["summary"] != "Finds facts in Docs." {
			t.Fatalf("summary: %v", arthur["summary"])
		}
		arthurID := arthur["id"].(string)
		call("PATCH", base+"/"+arthurID, memberToken, map[string]any{"summary": "Mine now"}, 403)
		ledger := call("POST", base, ownerToken, map[string]any{"name": "Ledger", "billing": "workspace"}, 200)
		call("POST", base, ownerToken, map[string]any{"name": "Vault", "selected_users_only": true}, 200)
		call("PATCH", base+"/default", ownerToken, map[string]any{"summary": "Helps with anything in Orbit."}, 200)

		list := func(token string) (map[string]any, map[string]map[string]any) {
			t.Helper()
			body := call("GET", base, token, nil, 200)
			byName := map[string]map[string]any{}
			for _, raw := range body["agents"].([]any) {
				card := raw.(map[string]any)
				byName[card["name"].(string)] = card
			}
			return body, byName
		}
		status := func(token, name string) string {
			t.Helper()
			body, byName := list(token)
			if name == "" {
				return body["default_agent"].(map[string]any)["run_status"].(string)
			}
			value, _ := byName[name]["run_status"].(string)
			return value
		}

		// The member: Arthur and Ledger (not Vault), no access lists, only the channels they may know.
		body, cards := list(memberToken)
		if body["can_manage"] != false || len(cards) != 2 || cards["Vault"] != nil {
			t.Fatalf("member list: %v", body)
		}
		card := cards["Arthur"]
		if card["summary"] != "Finds facts in Docs." || len(card["user_ids"].([]any)) != 0 ||
			len(card["integration_ids"].([]any)) != 0 {
			t.Fatalf("member card: %v", card)
		}
		if channels := card["channels"].([]any); len(channels) != 1 || channels[0].(map[string]any)["name"] != "blog" {
			t.Fatalf("member channels: %v", channels)
		}
		if body["default_agent"].(map[string]any)["summary"] != "Helps with anything in Orbit." {
			t.Fatalf("default summary: %v", body["default_agent"])
		}
		// The owner sees everything: three agents, Vault's access list, both channels.
		_, cards = list(ownerToken)
		if len(cards) != 3 || len(cards["Vault"]["user_ids"].([]any)) != 1 || len(cards["Arthur"]["channels"].([]any)) != 2 {
			t.Fatalf("owner list: %v", cards)
		}

		// Personal billing: the viewer's own ChatGPT sign-in decides, per person.
		if got := status(memberToken, "Arthur"); got != agent.RunNeedsSignIn {
			t.Fatalf("no sign-in: %s", got)
		}
		now := timestamp.Now()
		exec("INSERT INTO agent_credentials (user_id, sealed, created_at, updated_at) VALUES ($1, $2, $3, $3)", member,
			[]byte("sealed"), now)
		if got, owners := status(memberToken, "Arthur"), status(ownerToken, "Arthur"); got != agent.RunReady ||
			owners != agent.RunNeedsSignIn {
			t.Fatalf("signed in: member %s, owner %s", got, owners)
		}
		if got := status(memberToken, ""); got != agent.RunReady {
			t.Fatalf("default agent: %s", got)
		}
		exec("UPDATE agent_credentials SET invalid_at = $1 WHERE user_id = $2", now, member)
		if got := status(memberToken, "Arthur"); got != agent.RunNeedsSignIn {
			t.Fatalf("invalid sign-in: %s", got)
		}

		// Workspace billing: no key, a key, then the month's budget used up.
		if got := status(memberToken, "Ledger"); got != agent.RunNoWorkspaceKey {
			t.Fatalf("no key: %s", got)
		}
		call("PUT", ws+"/agent/model-access", ownerToken, map[string]any{"api_key": "sk-ant-api03-" + string(long[:90]),
			"model": "claude-sonnet-5-5", "budget_usd": 1}, 200)
		if got := status(memberToken, "Ledger"); got != agent.RunWorkspace {
			t.Fatalf("key: %s", got)
		}
		month := time.Now().UTC().Format("2006-01")
		exec("INSERT INTO agent_model_usage (workspace_id, month, agent_user_id, user_id, provider, model, cost_micros) "+
			"VALUES ($1, $2, $3, $4, 'anthropic', 'claude-sonnet-5-5', 2000000)", workspace, month, ledger["user_id"], owner)
		if got := status(memberToken, "Ledger"); got != agent.RunBudgetSpent {
			t.Fatalf("budget: %s", got)
		}

		// The agent's own monthly tokens.
		exec("UPDATE agent_credentials SET invalid_at = NULL WHERE user_id = $1", member)
		exec("INSERT INTO agent_sandbox_settings (agent_user_id, workspace_id, model_tokens_month, updated_at) "+
			"VALUES ($1, $2, 10, $3)", arthur["user_id"], workspace, now)
		exec("INSERT INTO agent_sandbox_usage (agent_user_id, month, model_tokens) VALUES ($1, $2, 10)",
			arthur["user_id"], month)
		if got := status(memberToken, "Arthur"); got != agent.RunBudgetSpent {
			t.Fatalf("tokens: %s", got)
		}

		// Clearing the summary stores none.
		call("PATCH", base+"/"+arthurID, ownerToken, map[string]any{"summary": ""}, 200)
		var summary *string
		if err := database.Pool().QueryRowContext(ctx, "SELECT summary FROM agent_profiles WHERE id = $1", arthurID).
			Scan(&summary); err != nil || summary != nil {
			t.Fatalf("cleared summary: %v %v", summary, err)
		}
	})
}
