package agent

// Renewal of an MCP server's sign-in (connectionAccess) against a token server that rotates its refresh token (as
// Cloudflare Access does): concurrent calls on one or two servers renew once; a refusal after another server's
// renewal uses that one; a real refusal marks the connection with the server's reason; a busy server is tried again.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

var refreshTestKey = [32]byte{9}

// rotatingTokens takes only its newest refresh token "r<n>" and answers "a<n+1>" / "r<n+1>"; an older one gets
// invalid_grant. busy answers 503 that many times first; refuse refuses every refresh.
type rotatingTokens struct {
	mu       sync.Mutex
	n        int
	requests int
	busy     int
	refuse   map[string]any
	delay    time.Duration
}

func (f *rotatingTokens) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	time.Sleep(f.delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	answer := func(status int, value map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		data, _ := jsonx.Marshal(value)
		_, _ = w.Write(data)
	}
	switch {
	case f.busy > 0:
		f.busy--
		answer(503, map[string]any{"error": "temporarily_unavailable"})
	case f.refuse != nil:
		answer(400, f.refuse)
	case r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "r"+strconv.Itoa(f.n):
		answer(400, map[string]any{"error": "invalid_grant"})
	default:
		f.n++
		answer(200, map[string]any{"access_token": "a" + strconv.Itoa(f.n), "refresh_token": "r" + strconv.Itoa(f.n),
			"token_type": "Bearer", "expires_in": 900})
	}
}

// refreshSetup is a workspace with one MCP integration whose saved access token a0 has expired (refresh token r0).
func refreshSetup(t *testing.T, database *db.Database, tokens *rotatingTokens) (string, func() *Service) {
	t.Helper()
	t.Setenv("ORBIT_AGENT_INTEGRATION_TEST_HOSTS", "127.0.0.1")
	server := httptest.NewServer(tokens)
	t.Cleanup(server.Close)
	refreshPauses, refreshWaitPoll = []time.Duration{time.Millisecond, time.Millisecond}, 5*time.Millisecond
	store := chat.NewStore(database)
	newService := func() *Service { return New(database, Options{AppKey: &refreshTestKey, Chat: store}) }
	expired, refresh := int64(timestamp.Now())-1_000, "r0"
	sealed, err := sealJSON(&refreshTestKey, &connection{Issuer: server.URL, TokenEndpoint: server.URL + "/token",
		Resource: server.URL + "/mcp", Client: registeredClient{ClientID: "orbit", AuthMethod: "none"},
		AccessToken: "a0", AccessExpiresAt: &expired, RefreshToken: &refresh})
	if err != nil {
		t.Fatal(err)
	}
	owner := testdb.User(t, database, "owner@example.com")
	workspace := testdb.Workspace(t, database, owner, "Acme")
	integrationID, now := id.New().String(), timestamp.Now()
	if _, err := database.Pool().ExecContext(context.Background(), "INSERT INTO agent_integrations (id, workspace_id, "+
		"slug, name, kind, url, allowed_roles, oauth_sealed_connection, oauth_connected_at, created_at, updated_at) "+
		"VALUES ($1, $2, 'products', 'Products', 'mcp', $3, '[\"owner\"]', $4, $5, $5, $5)", integrationID, workspace,
		server.URL+"/mcp", sealed, now); err != nil {
		t.Fatal(err)
	}
	return integrationID, newService
}

func invalidState(t *testing.T, database *db.Database, integrationID string) (bool, *string) {
	t.Helper()
	var (
		invalidAt *int64
		reason    *string
	)
	if err := database.Pool().QueryRowContext(context.Background(), "SELECT oauth_invalid_at, oauth_invalid_reason "+
		"FROM agent_integrations WHERE id = $1", integrationID).Scan(&invalidAt, &reason); err != nil {
		t.Fatal(err)
	}
	return invalidAt != nil, reason
}

func TestConcurrentRefreshesOnTwoServersRenewOnce(t *testing.T) {
	testdb.EachBackendNamed(t, "go_mcp_refresh_once_", func(t *testing.T, database *db.Database) {
		tokens := &rotatingTokens{delay: 50 * time.Millisecond}
		integrationID, newService := refreshSetup(t, database, tokens)
		// Two servers (each with its own in-process lock), three calls each, all at once.
		servers := []*Service{newService(), newService()}
		var wait sync.WaitGroup
		results := make([]string, 6)
		failures := make([]error, 6)
		for i := range results {
			wait.Add(1)
			go func() {
				defer wait.Done()
				results[i], failures[i] = servers[i%2].connectionAccess(context.Background(), connRef{integrationID: integrationID}, nil)
			}()
		}
		wait.Wait()
		for i := range results {
			if failures[i] != nil || results[i] != "a1" {
				t.Fatalf("call %d: %q %v", i, results[i], failures[i])
			}
		}
		if tokens.requests != 1 {
			t.Fatalf("refreshes: %d", tokens.requests)
		}
		if invalid, _ := invalidState(t, database, integrationID); invalid {
			t.Fatal("marked invalid")
		}
	})
}

func TestRefusalAfterAnotherServersRenewalUsesItsToken(t *testing.T) {
	testdb.EachBackendNamed(t, "go_mcp_refresh_newer_", func(t *testing.T, database *db.Database) {
		tokens := &rotatingTokens{}
		integrationID, newService := refreshSetup(t, database, tokens)
		ctx := context.Background()
		stale, _, _, err := loadConnection(ctx, database.Pool(), connRef{integrationID: integrationID})
		if err != nil {
			t.Fatal(err)
		}
		// Server A renews (r0 → r1); server B still holds the r0 connection and its refresh gets invalid_grant.
		if token, err := newService().connectionAccess(ctx, connRef{integrationID: integrationID}, nil); err != nil || token != "a1" {
			t.Fatalf("first: %q %v", token, err)
		}
		token, err := newService().refreshConnection(ctx, connRef{integrationID: integrationID}, stale)
		if err != nil || token != "a1" {
			t.Fatalf("stale: %q %v", token, err)
		}
		if tokens.requests != 2 {
			t.Fatalf("requests: %d", tokens.requests)
		}
		if invalid, _ := invalidState(t, database, integrationID); invalid {
			t.Fatal("marked invalid")
		}
	})
}

func TestRealRefusalMarksTheConnectionWithTheServersReason(t *testing.T) {
	testdb.EachBackendNamed(t, "go_mcp_refresh_refused_", func(t *testing.T, database *db.Database) {
		tokens := &rotatingTokens{refuse: map[string]any{"error": "invalid_grant",
			"error_description": "Grant session expired <@x> [link](https://e.test)\n"}}
		integrationID, newService := refreshSetup(t, database, tokens)
		ctx := context.Background()
		service := newService()
		_, err := service.connectionAccess(ctx, connRef{integrationID: integrationID}, nil)
		var out *OutboundError
		if !errors.As(err, &out) || out.kind != outReconnect {
			t.Fatalf("refused: %v", err)
		}
		want := "Grant session expired x link https: e.test (invalid_grant, HTTP 400)"
		if invalid, reason := invalidState(t, database, integrationID); !invalid || reason == nil || *reason != want {
			t.Fatalf("state: %v %v", invalid, reason)
		}
		// Settings shows it; the next call asks for a sign-in at once.
		var workspace id.ID
		if err := database.Pool().QueryRowContext(ctx, "SELECT workspace_id FROM agent_integrations WHERE id = $1",
			integrationID).Scan(&workspace); err != nil {
			t.Fatal(err)
		}
		integration, err := LoadIntegration(ctx, database.Pool(), workspace, "id", integrationID)
		if err != nil || integration.connection == nil || !integration.connection.NeedsReconnect ||
			integration.connection.InvalidReason == nil || *integration.connection.InvalidReason != want {
			t.Fatalf("view: %+v %v", integration, err)
		}
		if _, err := service.connectionAccess(ctx, connRef{integrationID: integrationID}, nil); !errors.As(err, &out) || out.kind != outReconnect ||
			tokens.requests != 1 {
			t.Fatalf("again: %v %d", err, tokens.requests)
		}
	})
}

func TestBusyOrUnclearAnswersDoNotEndTheSignIn(t *testing.T) {
	testdb.EachBackendNamed(t, "go_mcp_refresh_retry_", func(t *testing.T, database *db.Database) {
		tokens := &rotatingTokens{busy: 2}
		integrationID, newService := refreshSetup(t, database, tokens)
		ctx := context.Background()
		// Two 503 answers, then the renewal works.
		if token, err := newService().connectionAccess(ctx, connRef{integrationID: integrationID}, nil); err != nil || token != "a1" ||
			tokens.requests != 3 {
			t.Fatalf("retry: %q %v %d", token, err, tokens.requests)
		}
		// Still busy after every try: an error, but the sign-in stays.
		tokens.busy = 10
		if _, err := newService().connectionAccess(ctx, connRef{integrationID: integrationID}, &[]string{"a1"}[0]); err == nil {
			t.Fatal("busy worked")
		}
		// A 400 that is not a refusal of the grant (invalid_request): an error, but the sign-in stays.
		tokens.busy, tokens.refuse = 0, map[string]any{"error": "invalid_request"}
		_, err := newService().connectionAccess(ctx, connRef{integrationID: integrationID}, &[]string{"a1"}[0])
		var out *OutboundError
		if !errors.As(err, &out) || out.kind != outToken {
			t.Fatalf("invalid_request: %v", err)
		}
		if invalid, _ := invalidState(t, database, integrationID); invalid {
			t.Fatal("marked invalid")
		}
	})
}
