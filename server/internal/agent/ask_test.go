package agent_test

// The Ask bar's agent (ask.go): the default choice and a person's own choice, per workspace.

import (
	"context"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestPickAskAgent(t *testing.T) {
	donna := func(billing string, ready bool) agent.AskAgent {
		return agent.AskAgent{UserID: "donna", Default: true, Billing: billing, Ready: ready}
	}
	custom := func(name, billing string, ready bool) agent.AskAgent {
		return agent.AskAgent{UserID: name, Billing: billing, Ready: ready}
	}
	choice := func(value string) *string { return &value }
	for _, tc := range []struct {
		name   string
		agents []agent.AskAgent
		choice *string
		want   string
	}{
		{"with ChatGPT: today's default", []agent.AskAgent{donna("personal", true), custom("writer", "workspace", true)}, nil, "donna"},
		{"no ChatGPT: the workspace agent, no setup", []agent.AskAgent{donna("personal", false), custom("helper", "personal", false), custom("writer", "workspace", true)}, nil, "writer"},
		{"the default agent paid by the workspace", []agent.AskAgent{donna("workspace", true), custom("writer", "workspace", true)}, nil, "donna"},
		{"own choice wins", []agent.AskAgent{donna("personal", true), custom("writer", "workspace", true)}, choice("writer"), "writer"},
		{"a choice that cannot run falls back", []agent.AskAgent{donna("personal", true), custom("writer", "workspace", false)}, choice("writer"), "donna"},
		{"budget used and no ChatGPT: none", []agent.AskAgent{donna("personal", false), custom("writer", "workspace", false)}, nil, ""},
		{"only a personal custom agent can run", []agent.AskAgent{donna("workspace", false), custom("helper", "personal", true)}, nil, "helper"},
	} {
		got := agent.PickAskAgent(tc.agents, tc.choice)
		if (got == nil && tc.want != "") || (got != nil && *got != tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAskBarAgent(t *testing.T) {
	testdb.EachBackendNamed(t, "go_ask_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		store := chat.NewStore(database)
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey})
		agent.Register(router, service)
		c := client{t, httptestServer(t, router)}

		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		ownerToken := testdb.Session(t, database, owner)
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspace, member, "member")
		memberToken := testdb.Session(t, database, member)
		other := testdb.Workspace(t, database, owner, "Other")
		ws := "/api/v1/workspaces/" + workspace.String()

		// No ChatGPT, no workspace agent: no agent for the bar.
		status, view := c.call("GET", ws+"/agent/ask", memberToken, nil)
		if status != 200 || view["agent"] != nil || len(view["agents"].([]any)) != 1 {
			t.Fatalf("nothing can run: %d %v", status, view)
		}
		// A workspace agent with a key: the member's bar uses it without any setup.
		if status, _ := c.call("PUT", ws+"/agent/model-access", ownerToken, map[string]any{"api_key": testKey}); status != 200 {
			t.Fatal("key")
		}
		_, writer := c.call("POST", ws+"/agents", ownerToken, map[string]any{"name": "Writer", "billing": "workspace"})
		_, private := c.call("POST", ws+"/agents", ownerToken, map[string]any{"name": "Secret", "billing": "workspace",
			"selected_users_only": true})
		status, view = c.call("GET", ws+"/agent/ask", memberToken, nil)
		if status != 200 || view["agent"] != writer["user_id"] || view["choice"] != nil {
			t.Fatalf("workspace agent by default: %d %v", status, view)
		}
		for _, item := range view["agents"].([]any) {
			if item.(map[string]any)["user_id"] == private["user_id"] {
				t.Fatal("an agent the member may not use is listed")
			}
		}
		if status, _ := c.call("PUT", ws+"/agent/ask", memberToken, map[string]any{"agent_user_id": private["user_id"]}); status != 422 {
			t.Fatalf("choose an agent one may not use: %d", status)
		}
		// With ChatGPT: the default agent, until the member chooses the workspace agent (per workspace).
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_credentials (user_id, sealed, created_at, updated_at) "+
			"VALUES ($1, $2, 1, 1)", member, []byte("x")); err != nil {
			t.Fatal(err)
		}
		_, view = c.call("GET", ws+"/agent/ask", memberToken, nil)
		defaultAgent := view["agents"].([]any)[0].(map[string]any)
		if defaultAgent["default"] != true || view["agent"] != defaultAgent["user_id"] {
			t.Fatalf("ChatGPT: today's default: %v", view)
		}
		status, view = c.call("PUT", ws+"/agent/ask", memberToken, map[string]any{"agent_user_id": writer["user_id"]})
		if status != 200 || view["agent"] != writer["user_id"] || view["choice"] != writer["user_id"] {
			t.Fatalf("choose: %d %v", status, view)
		}
		testdb.Member(t, database, other, member, "member")
		if _, view := c.call("GET", "/api/v1/workspaces/"+other.String()+"/agent/ask", memberToken, nil); view["agent"] != defaultAgent["user_id"] {
			t.Fatalf("the choice is per workspace: %v", view)
		}
		// The budget used: the choice stays, the bar falls back to the default agent.
		if status, _ := c.call("PUT", ws+"/agent/model-access", ownerToken, map[string]any{"budget_usd": 0}); status != 200 {
			t.Fatal("budget")
		}
		if _, view := c.call("GET", ws+"/agent/ask", memberToken, nil); view["agent"] != defaultAgent["user_id"] ||
			view["choice"] != writer["user_id"] {
			t.Fatalf("budget used: %v", view)
		}
		if status, view := c.call("PUT", ws+"/agent/ask", memberToken, map[string]any{"agent_user_id": nil}); status != 200 || view["choice"] != nil {
			t.Fatalf("automatic again: %d %v", status, view)
		}
	})
}
