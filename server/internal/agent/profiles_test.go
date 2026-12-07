package agent_test

// The agent cards over HTTP (Rust agent/profiles.rs): create, list for an owner and for a member, update with a
// rename (new @handle), access lists, delete.

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestSlugIsLowercaseASCIIWithSingleHyphens(t *testing.T) {
	for name, want := range map[string]string{
		"Research Bot":                      "research-bot",
		"  Donna!! (v2) ":                   "donna-v2",
		"Zoë's helper":                      "zo-s-helper",
		"日本":                                "agent",
		"abcdefghijklmnopqrstuvwxyz abcd x": "abcdefghijklmnopqrstuvwxyz-abcd",
	} {
		if got := agent.Slug(name); got != want {
			t.Errorf("Slug(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestIntegrationAccess(t *testing.T) {
	defaultAgent := agent.IntegrationAccess{Default: true, List: []string{"tiktok"}}
	if defaultAgent.Allows("tiktok") || !defaultAgent.Allows("shopify") || !defaultAgent.Allows("added-later") {
		t.Fatal("default agent: new integrations are on, its off list is off")
	}
	custom := agent.IntegrationAccess{List: []string{"shopify"}}
	if !custom.Allows("shopify") || custom.Allows("tiktok") || custom.Allows("added-later") {
		t.Fatal("custom agent: only its list")
	}
}

func TestAgentCards(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s7b_cards_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		store := chat.NewStore(database)
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey})
		agent.Register(router, service)
		server := httptestServer(t, router)
		c := client{t, server}

		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		ownerToken := testdb.Session(t, database, owner)
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspace, member, "member")
		memberToken := testdb.Session(t, database, member)
		outsider := testdb.Session(t, database, testdb.User(t, database, "out@example.com"))
		base := "/api/v1/workspaces/" + workspace.String() + "/agents"

		if status, _ := c.call("GET", base, outsider, nil); status != 404 {
			t.Fatalf("outsider: %d", status)
		}
		if status, body := c.call("POST", base, memberToken, map[string]any{"name": "Helper"}); status != 403 ||
			body["detail"] != "Only owners and admins can manage agents." {
			t.Fatalf("member create: %d %v", status, body)
		}
		if status, body := c.call("POST", base, ownerToken, map[string]any{"name": "x"}); status != 422 {
			t.Fatalf("short name: %d %v", status, body)
		}
		if status, body := c.call("POST", base, ownerToken, map[string]any{"name": "Helper", "unknown": 1}); status != 400 {
			t.Fatalf("unknown field: %d %v", status, body)
		}
		status, card := c.call("POST", base, ownerToken, map[string]any{"name": "Research Bot",
			"tools": []string{"memory_note", "read_page"}, "selected_users_only": true})
		if status != 200 || card["name"] != "Research Bot" || card["answer_level"] != "normal" ||
			card["kind"] != "internal" || card["usable"] != true || card["selected_users_only"] != true {
			t.Fatalf("create: %d %v", status, card)
		}
		if tools := card["tools"].([]any); len(tools) != 3 || tools[0] != "read_page" || tools[2] != "memory_summarize" {
			t.Fatalf("tools: %v", tools)
		}
		if users := card["user_ids"].([]any); len(users) != 1 || users[0] != owner.String() {
			t.Fatalf("users: %v", users)
		}
		agentID := card["id"].(string)
		userID := card["user_id"].(string)
		var email string
		if err := database.Pool().QueryRowContext(ctx, "SELECT email FROM users WHERE id = $1", userID).Scan(&email); err != nil ||
			email != "research-bot@agents.orbit.invalid" {
			t.Fatalf("handle: %q %v", email, err)
		}
		// The same name again is taken (any case).
		if status, body := c.call("POST", base, ownerToken, map[string]any{"name": "research bot"}); status != 409 ||
			body["code"] != "agent_name_taken" {
			t.Fatalf("taken: %d %v", status, body)
		}

		// The owner sees it with its access list; the member, not on the list, does not see it.
		status, list := c.call("GET", base, ownerToken, nil)
		if status != 200 || list["can_manage"] != true || len(list["agents"].([]any)) != 1 ||
			list["max_agents"] != float64(agent.MaxAgents) || list["default_agent"].(map[string]any)["name"] != agent.BotName {
			t.Fatalf("owner list: %d %v", status, list)
		}
		status, list = c.call("GET", base, memberToken, nil)
		if status != 200 || list["can_manage"] != false || len(list["agents"].([]any)) != 0 {
			t.Fatalf("member list: %d %v", status, list)
		}

		// Everyone may use it now; the member sees it without the list. A rename gives a new handle.
		status, card = c.call("PATCH", base+"/"+agentID, ownerToken, map[string]any{"name": "Scout",
			"selected_users_only": false, "model": nil, "answer_level": "short"})
		if status != 200 || card["name"] != "Scout" || card["answer_level"] != "short" || card["model"] != nil {
			t.Fatalf("update: %d %v", status, card)
		}
		if err := database.Pool().QueryRowContext(ctx, "SELECT email FROM users WHERE id = $1", userID).Scan(&email); err != nil ||
			email != "scout@agents.orbit.invalid" {
			t.Fatalf("new handle: %q %v", email, err)
		}
		status, list = c.call("GET", base, memberToken, nil)
		agents := list["agents"].([]any)
		if status != 200 || len(agents) != 1 || len(agents[0].(map[string]any)["user_ids"].([]any)) != 0 {
			t.Fatalf("member list after: %d %v", status, list)
		}
		// A list with nobody is refused.
		if status, body := c.call("PATCH", base+"/"+agentID, ownerToken, map[string]any{"selected_users_only": true,
			"user_ids": []string{}}); status != 422 || body["detail"] != "Pick at least one person who can use this agent." {
			t.Fatalf("empty list: %d %v", status, body)
		}

		// The default card: a workspace owner who is not an installation admin cannot rename it.
		if status, body := c.call("PATCH", base+"/default", ownerToken, map[string]any{"instructions": "Be brief.",
			"answer_level": "thorough"}); status != 200 || body["instructions"] != "Be brief." ||
			body["answer_level"] != "thorough" {
			t.Fatalf("default: %d %v", status, body)
		}

		// Delete: the bot user is suspended and renamed, its name is free again.
		if status, _ := c.call("DELETE", base+"/"+agentID, ownerToken, nil); status != 204 {
			t.Fatalf("delete: %d", status)
		}
		var name string
		var suspended *int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT display_name, suspended_at FROM users WHERE id = $1",
			userID).Scan(&name, &suspended); err != nil || name != "Scout (deleted)" || suspended == nil {
			t.Fatalf("deleted bot user: %q %v %v", name, suspended, err)
		}
		if status, _ := c.call("PATCH", base+"/"+agentID, ownerToken, map[string]any{"name": "Again"}); status != 404 {
			t.Fatalf("deleted update: %d", status)
		}
		if status, card := c.call("POST", base, ownerToken, map[string]any{"name": "Scout"}); status != 200 {
			t.Fatalf("name free again: %d %v", status, card)
		}
	})
}

func httptestServer(t *testing.T, router *httpx.Router) *httptest.Server {
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server
}
