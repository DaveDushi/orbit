package oauth

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Fork (S6b): a connection "as agent" (oauth.rs approve_agent, external.rs consent_agents and approvable): only
// an owner or admin of the agent's workspace may approve it, the grant's user is the bot, it stores every scope
// and all projects, and the token authenticates through the agent's card (AgentHooks.Principal).
func TestConnectionAsAgent(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s6b_oauth_agent_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		owner := testdb.User(t, database, "owner@example.com")
		workspaceID := testdb.Workspace(t, database, owner, "Acme")
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspaceID, member, "member")
		bot := testdb.User(t, database, "bot@agents.orbit.invalid")
		testdb.Member(t, database, workspaceID, bot, "member")
		profile := id.New()
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_profiles (id, workspace_id, user_id, created_at, updated_at, kind, scopes, allow_dms) "+
			"VALUES ($1, $2, $3, $4, $4, 'external', 'tasks:read chat:read', 1)", profile, workspaceID, bot, int64(timestamp.Now())); err != nil {
			t.Fatal(err)
		}

		var asked, announced []id.ID
		SetAgentHooks(AgentHooks{
			Principal: func(_ context.Context, _ *db.Database, profileID, grantID id.ID) (*apitokens.Principal, error) {
				asked = append(asked, profileID)
				return &apitokens.Principal{TokenID: grantID, WorkspaceID: workspaceID, ActorID: bot, CreatorID: bot}, nil
			},
			Announce: func(_ context.Context, _ *db.Database, profileID id.ID) { announced = append(announced, profileID) },
		})
		t.Cleanup(func() { SetAgentHooks(AgentHooks{}) })

		state := New(database, origin)
		router := httpx.NewRouter()
		Register(router, state, session.NewAuthenticator(database, session.SecureCookies()))
		public := &client{t: t, router: router}
		status, registered, _ := public.do("POST", "/oauth/register", "application/json",
			`{"redirect_uris":["`+testCallback+`"],"client_name":"Agent client"}`)
		if status != http.StatusCreated {
			t.Fatalf("register: %d %v", status, registered)
		}
		clientID := registered["client_id"].(string)
		consentAs := func(user id.ID) (string, map[string]any, *client) {
			t.Helper()
			_, _, header := public.do("GET", "/oauth/authorize?"+tokenForm("response_type", "code", "client_id", clientID,
				"redirect_uri", testCallback, "code_challenge", challenge, "code_challenge_method", "S256",
				"resource", origin+"/mcp"), "", "")
			_, requestID, _ := strings.Cut(header.Get("Location"), "request=")
			c := &client{t: t, router: router, session: testdb.Session(t, database, user)}
			status, consent, _ := c.do("GET", "/api/v1/oauth/consent/"+requestID, "", "")
			if status != http.StatusOK {
				t.Fatalf("consent: %d %v", status, consent)
			}
			return requestID, consent, c
		}

		// A member sees no agents and may not connect as one.
		requestID, consent, c := consentAs(member)
		if agents := consent["agents"].([]any); len(agents) != 0 {
			t.Fatalf("a member sees agents: %v", agents)
		}
		status, refused, _ := c.do("POST", "/api/v1/oauth/consent/"+requestID, "application/json",
			`{"csrf_token":"`+consent["csrf_token"].(string)+`","approved":true,"agent_id":"`+profile.String()+`"}`)
		if status != http.StatusBadRequest || refused["error"] != "invalid_request" {
			t.Fatalf("a member connected as agent: %d %v", status, refused)
		}

		// The owner sees the card and connects as the agent.
		requestID, consent, c = consentAs(owner)
		agents := consent["agents"].([]any)
		if len(agents) != 1 {
			t.Fatalf("owner's agents: %v", agents)
		}
		card := agents[0].(map[string]any)
		if card["id"] != profile.String() || card["workspace_name"] != "Acme" || card["allow_dms"] != true ||
			len(card["scopes"].([]any)) != 2 || card["avatar_url"] != nil || len(card["channels"].([]any)) != 0 {
			t.Fatalf("card: %v", card)
		}
		status, approval, _ := c.do("POST", "/api/v1/oauth/consent/"+requestID, "application/json",
			`{"csrf_token":"`+consent["csrf_token"].(string)+`","approved":true,"agent_id":"`+profile.String()+`"}`)
		if status != http.StatusOK {
			t.Fatalf("approve as agent: %d %v", status, approval)
		}
		redirect, _ := url.Parse(approval["redirect_uri"].(string))
		if redirect.Query().Get("iss") != origin || redirect.Query().Get("code") == "" {
			t.Fatalf("redirect: %s", redirect)
		}
		if len(announced) != 1 || announced[0] != profile {
			t.Fatalf("announced: %v", announced)
		}
		var grantUser, approvedBy, extra, group, grantID string
		var all int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT id, user_id, approved_by, mcp_scopes, all_projects, group_id FROM oauth_grants WHERE agent_profile_id = $1",
			profile).Scan(&grantID, &grantUser, &approvedBy, &extra, &all, &group); err != nil {
			t.Fatal(err)
		}
		if grantUser != bot.String() || approvedBy != owner.String() || all != 1 || group != grantID ||
			extra != strings.Join(scopes[1:], " ") {
			t.Fatalf("grant: user %s approved_by %s scopes %q all %d group %s", grantUser, approvedBy, extra, all, group)
		}
		var audited int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_events WHERE action = 'oauth.grant.created' AND actor_id = $1 AND resource_id = $2",
			owner, grantID).Scan(&audited); err != nil || audited != 1 {
			t.Fatalf("audit rows: %d %v", audited, err)
		}

		status, issued, _ := public.do("POST", "/oauth/token", "application/x-www-form-urlencoded", tokenForm(
			"grant_type", "authorization_code", "client_id", clientID, "code", redirect.Query().Get("code"),
			"redirect_uri", testCallback, "code_verifier", verifier))
		if status != http.StatusOK {
			t.Fatalf("token: %d %v", status, issued)
		}
		principals, err := state.Authenticate(ctx, issued["access_token"].(string))
		if err != nil || len(principals) != 1 || principals[0].ActorID != bot || principals[0].TokenID.String() != grantID ||
			len(asked) != 1 || asked[0] != profile {
			t.Fatalf("authenticate: %v %v asked %v", principals, err, asked)
		}
		// Without the agent hooks such a grant authenticates nobody.
		SetAgentHooks(AgentHooks{})
		if principals, err := state.Authenticate(ctx, issued["access_token"].(string)); err != nil || principals != nil {
			t.Fatalf("authenticated without the card: %v %v", principals, err)
		}
	})
}
