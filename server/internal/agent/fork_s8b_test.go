package agent_test

// Fork (S8b): the external agent card routes and the sidecar's health report, over HTTP.

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestExternalAgentCards(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s8b_cards_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test"})
		agent.Register(router, service)
		// Merge round 2: the external part of a card comes from the hook that app/mount_mcp.go sets.
		agent.ExternalCardView = agent.ExternalCardOf
		server := httptest.NewServer(router)
		t.Cleanup(server.Close)
		c := client{t, server}

		owner := testdb.User(t, database, "owner@example.com")
		member := testdb.User(t, database, "member@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		testdb.Member(t, database, workspace, member, "member")
		ownerToken, memberToken := testdb.Session(t, database, owner), testdb.Session(t, database, member)
		agents := "/api/v1/workspaces/" + workspace.String() + "/agents"

		// Only owners and admins.
		if status, body := c.call("POST", agents+"/external", memberToken, map[string]any{"name": "Helper"}); status != 403 ||
			body["detail"] != "Only owners and admins can manage agents." {
			t.Fatalf("member create: %d %v", status, body)
		}
		// A name a person has is refused (a mention would reach both).
		if status, body := c.call("POST", agents+"/external", ownerToken, map[string]any{"name": "OWNER@example.com"}); status != 422 {
			t.Fatalf("bad name: %d %v", status, body)
		}
		status, body := c.call("POST", agents+"/external", ownerToken, map[string]any{"name": "Helper Bot",
			"scopes": []string{"chat:write"}, "push_format": "logicpair"})
		if status != 422 || body["detail"] != "Paste the event signing secret from LogicPair's Tenant Console." {
			t.Fatalf("logicpair without secret: %d %v", status, body)
		}
		// A new card: tasks:read always in, the creator in its list, its @handle from the name.
		status, body = c.call("POST", agents+"/external", ownerToken, map[string]any{"name": "Helper Bot",
			"scopes": []string{"chat:write", "docs:read"}})
		if status != 200 || body["kind"] != "external" || body["name"] != "Helper Bot" {
			t.Fatalf("create: %d %v", status, body)
		}
		card := body["external"].(map[string]any)
		if strings.Join(toStrings(card["scopes"]), " ") != "tasks:read docs:read chat:write" || card["allow_dms"] != true ||
			body["usable"] != true || len(body["user_ids"].([]any)) != 1 {
			t.Fatalf("card: %v", body)
		}
		profile, bot := body["id"].(string), id.MustParse(body["user_id"].(string))
		if card["workspace_id"] != workspace.String() || card["agent_id"] != profile || profile == bot.String() {
			t.Fatalf("connection IDs: %v", card)
		}
		var email string
		if err := database.Pool().QueryRowContext(ctx, "SELECT email FROM users WHERE id = $1", bot).Scan(&email); err != nil ||
			email != "helper-bot@agents.orbit.invalid" {
			t.Fatalf("handle: %q %v", email, err)
		}
		if status, _ := c.call("POST", agents+"/external", ownerToken, map[string]any{"name": "helper bot"}); status != 409 {
			t.Fatalf("taken name: %d", status)
		}

		// A token works on the agent's credentials and stops when revoked.
		if status, _ := c.call("POST", agents+"/"+profile+"/tokens", ownerToken, map[string]any{"expires_in_days": 7}); status != 422 {
			t.Fatalf("token days: %d", status)
		}
		status, body = c.call("POST", agents+"/"+profile+"/tokens", ownerToken, map[string]any{"expires_in_days": 30})
		token, _ := body["token"].(string)
		if status != 200 || !strings.HasPrefix(token, external.TokenPrefix) || len(token) != len(external.TokenPrefix)+43 ||
			body["prefix"] != token[:len(external.TokenPrefix)+4] {
			t.Fatalf("token: %d %v", status, body)
		}
		agents2 := external.New(database, store)
		if principal, err := agents2.Authenticate(ctx, token); err != nil || principal == nil {
			t.Fatalf("token principal: %v %v", principal, err)
		}
		if status, _ := c.call("DELETE", agents+"/"+profile+"/tokens/"+body["id"].(string), ownerToken, nil); status != 204 {
			t.Fatalf("revoke: %d", status)
		}
		if status, _ := c.call("DELETE", agents+"/"+profile+"/tokens/"+body["id"].(string), ownerToken, nil); status != 404 {
			t.Fatalf("revoke again: %d", status)
		}
		if principal, _ := agents2.Authenticate(ctx, token); principal != nil {
			t.Fatal("a revoked token still works")
		}

		// Update: a selected list without anybody is refused; the old card stays.
		status, body = c.call("PATCH", agents+"/"+profile+"/external", ownerToken,
			map[string]any{"selected_users_only": true, "user_ids": []string{}})
		if status != 422 || body["detail"] != "Pick at least one person who can use this agent." {
			t.Fatalf("empty list: %d %v", status, body)
		}
		status, body = c.call("PATCH", agents+"/"+profile+"/external", ownerToken,
			map[string]any{"name": "Helper Two", "allow_dms": false, "selected_users_only": true,
				"user_ids": []string{member.String()}})
		if status != 200 || body["name"] != "Helper Two" || body["usable"] != false ||
			body["external"].(map[string]any)["allow_dms"] != false {
			t.Fatalf("update: %d %v", status, body)
		}

		// The push signing secret: the same until rotated.
		_, first := c.call("GET", agents+"/"+profile+"/push-secret", ownerToken, nil)
		_, again := c.call("GET", agents+"/"+profile+"/push-secret", ownerToken, nil)
		_, rotated := c.call("POST", agents+"/"+profile+"/push-secret/rotate", ownerToken, nil)
		if first["signing_secret"] == nil || first["signing_secret"] != again["signing_secret"] ||
			rotated["signing_secret"] == first["signing_secret"] {
			t.Fatalf("push secret: %v %v %v", first, again, rotated)
		}

		// The health report: a usage limit takes the agent offline until a run succeeds.
		limits := func() int {
			var n int
			_ = database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_usage_limits WHERE agent_user_id = $1",
				bot).Scan(&n)
			return n
		}
		if status, _ := c.call("POST", "/api/internal/agent/health", "wrong", map[string]any{"error": nil}); status != 401 {
			t.Fatalf("health secret: %d", status)
		}
		status, body = c.call("POST", "/api/internal/agent/health", secret, map[string]any{"agent_user_id": bot.String(),
			"error": "429 insufficient_quota"})
		if status != 200 || body["usage_limited"] != true || limits() != 1 {
			t.Fatalf("limited: %d %v %d", status, body, limits())
		}
		status, body = c.call("POST", "/api/internal/agent/health", secret, map[string]any{"agent_user_id": bot.String(),
			"error": "fetch failed"})
		if status != 200 || body["usage_limited"] != false || limits() != 1 {
			t.Fatalf("other failure: %d %v %d", status, body, limits())
		}
		status, _ = c.call("POST", "/api/internal/agent/health", secret, map[string]any{"agent_user_id": bot.String(),
			"error": nil})
		if status != 200 || limits() != 0 {
			t.Fatalf("success: %d %d", status, limits())
		}
		// No default agent yet: nothing to report.
		if status, _ := c.call("POST", "/api/internal/agent/health", secret, map[string]any{"error": nil}); status != 204 {
			t.Fatalf("no bot: %d", status)
		}
	})
}

func toStrings(value any) []string {
	var out []string
	for _, item := range value.([]any) {
		out = append(out, item.(string))
	}
	return out
}
