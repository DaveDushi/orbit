package apps_test

// Fork (S6b): DB-level tests of "Sign in with Orbit", ported from apps/server/tests/apps_api.rs
// (a_code_works_once_with_its_verifier_secret_and_redirect, removal_deletion_and_a_role_change_end_access).

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/apps"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/oauth"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const (
	origin   = "https://orbit.test"
	appURL   = "https://app.example.com/home"
	callback = "https://app.example.com/callback"
	verifier = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
)

type appsFixture struct {
	t         *testing.T
	db        *db.Database
	router    *httpx.Router
	workspace id.ID
	owner     string
}

type answer struct {
	status int
	body   map[string]any
	header http.Header
}

type client struct{ id, secret, appID string }

func newAppsFixture(t *testing.T, database *db.Database) *appsFixture {
	return newAppsFixtureOn(t, database, "")
}

// newAppsFixtureOn: appOrigin is ORBIT_PUBLIC_APP_URL, "" for none.
func newAppsFixtureOn(t *testing.T, database *db.Database, appOrigin string) *appsFixture {
	t.Helper()
	auth := session.NewAuthenticator(database, session.SecureCookies())
	state := oauth.New(database, origin)
	appsState := apps.New(database, auth, origin, &[32]byte{3}, false).WithAppOrigin(appOrigin)
	state.WithApps(appsState)
	router := httpx.NewRouter()
	apps.Register(router, appsState)
	oauth.Register(router, state, auth)
	owner := testdb.User(t, database, "owner@example.com")
	return &appsFixture{t: t, db: database, router: router, workspace: testdb.Workspace(t, database, owner, "Acme"),
		owner: testdb.Session(t, database, owner)}
}

func (f *appsFixture) send(request *http.Request) answer {
	response := httptest.NewRecorder()
	f.router.ServeHTTP(response, request)
	var body map[string]any
	_ = json.Unmarshal(response.Body.Bytes(), &body)
	return answer{response.Code, body, response.Header()}
}

func (f *appsFixture) api(method, path, token string, body any) answer {
	f.t.Helper()
	raw := ""
	if body != nil {
		encoded, _ := json.Marshal(body)
		raw = string(encoded)
	}
	request := httptest.NewRequest(method, "/api/v1/workspaces/"+f.workspace.String()+path, strings.NewReader(raw))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	return f.send(request)
}

func (f *appsFixture) addApp(name string, roles ...string) client {
	f.t.Helper()
	created := f.api("POST", "/workspace-apps", f.owner, map[string]any{"name": name, "url": appURL,
		"allowed_roles": roles, "redirect_uris": []string{callback}})
	if created.status != http.StatusCreated {
		f.t.Fatalf("add app: %d %v", created.status, created.body)
	}
	signIn := created.body["sign_in"].(map[string]any)
	return client{signIn["client_id"].(string), created.body["client_secret"].(string), created.body["id"].(string)}
}

// authorizeOn is authorize on host, with the session token as cookie when token is not "".
func (f *appsFixture) authorizeOn(host, token string, c client) answer {
	query := url.Values{"client_id": {c.id}, "response_type": {"code"}, "redirect_uri": {callback},
		"scope": {"openid email"}, "state": {"the-state"}}
	request := httptest.NewRequest("GET", "/oauth/authorize?"+query.Encode(), nil)
	request.Host = host
	if token != "" {
		request.Header.Set("Cookie", session.SecureCookies().CookieName()+"="+token)
	}
	return f.send(request)
}

// authorize is the usual request of a signed-in person, with PKCE and a nonce; the code, or "".
func (f *appsFixture) authorize(token string, c client) (answer, string) {
	sum := sha256.Sum256([]byte(verifier))
	query := url.Values{"client_id": {c.id}, "response_type": {"code"}, "redirect_uri": {callback},
		"scope": {"openid profile email"}, "state": {"the-state"}, "nonce": {"the-nonce"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	request := httptest.NewRequest("GET", "/oauth/authorize?"+query.Encode(), nil)
	request.Header.Set("Cookie", session.SecureCookies().CookieName()+"="+token)
	a := f.send(request)
	location, _ := url.Parse(a.header.Get("Location"))
	code := ""
	if location != nil {
		code = location.Query().Get("code")
	}
	return a, code
}

func (f *appsFixture) token(fields url.Values) answer {
	request := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(fields.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return f.send(request)
}

func grant(code, secret, codeVerifier, redirect, clientID string) url.Values {
	values := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "client_secret": {secret},
		"code": {code}, "redirect_uri": {redirect}}
	if codeVerifier != "" {
		values.Set("code_verifier", codeVerifier)
	}
	return values
}

func (f *appsFixture) redeem(c client, code string) answer {
	return f.token(grant(code, c.secret, verifier, callback, c.id))
}

func (f *appsFixture) signIn(token string, c client) string {
	f.t.Helper()
	a, code := f.authorize(token, c)
	if a.status != http.StatusSeeOther || code == "" {
		f.t.Fatalf("authorize: %d %v %s", a.status, a.body, a.header.Get("Location"))
	}
	tokens := f.redeem(c, code)
	if tokens.status != http.StatusOK {
		f.t.Fatalf("token: %d %v", tokens.status, tokens.body)
	}
	return tokens.body["access_token"].(string)
}

func (f *appsFixture) userinfo(access string) int {
	request := httptest.NewRequest("GET", "/oauth/userinfo", nil)
	request.Header.Set("Authorization", "Bearer "+access)
	return f.send(request).status
}

func (f *appsFixture) count(table, appID string) int64 {
	f.t.Helper()
	var n int64
	if err := f.db.Pool().QueryRow("SELECT COUNT(*) FROM "+table+" WHERE app_id = $1", appID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// Fork: the Auth URL an app gets is on the phone app's host (ORBIT_PUBLIC_APP_URL). A Cloudflare Access app with
// Auth URL ORBIT_PUBLIC_ORIGIN/oauth/authorize sent an iPhone to the exe.dev login in front of that origin, and the
// sign-in looped there (2026-12-07). On the app host, Orbit's own login comes first, then the code.
func TestTheAuthURLIsOnThePhoneAppHostAndItsLoginEndsInACode(t *testing.T) {
	const appHost = "https://orbit-app.test"
	testdb.EachBackendNamed(t, "go_s6b_apps_auth_url_", func(t *testing.T, database *db.Database) {
		discovery := func(router *httpx.Router) map[string]any {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("GET", "/.well-known/openid-configuration", nil))
			var body map[string]any
			_ = json.Unmarshal(response.Body.Bytes(), &body)
			return body
		}
		plain := httpx.NewRouter()
		apps.Register(plain, apps.New(database, session.NewAuthenticator(database, session.SecureCookies()), origin, &[32]byte{3}, false))
		if got := discovery(plain)["authorization_endpoint"]; got != origin+"/oauth/authorize" {
			t.Fatalf("without an app host: %v", got)
		}

		f := newAppsFixtureOn(t, database, appHost)
		c := f.addApp("Product Development", "owner")
		apps := f.api("GET", "/workspace-apps", f.owner, nil).body["items"].([]any)
		var signIn map[string]any
		for _, item := range apps {
			if app := item.(map[string]any); app["id"] == c.appID {
				signIn = app["sign_in"].(map[string]any)
			}
		}
		if signIn["authorization_url"] != appHost+"/oauth/authorize" || signIn["issuer"] != origin {
			t.Fatalf("sign-in info: %v", signIn)
		}
		if d := discovery(f.router); d["authorization_endpoint"] != appHost+"/oauth/authorize" || d["issuer"] != origin ||
			d["token_endpoint"] != origin+"/oauth/token" {
			t.Fatalf("discovery: %v", d)
		}

		// No session on the app host: Orbit's login on that host, back to the same request.
		a := f.authorizeOn("orbit-app.test", "", c)
		login, _ := url.Parse(a.header.Get("Location"))
		if a.status != http.StatusSeeOther || login == nil || login.Scheme+"://"+login.Host != appHost || login.Path != "/login" ||
			!strings.HasPrefix(login.Query().Get("return_to"), "/oauth/authorize?client_id="+c.id) {
			t.Fatalf("signed out: %d %s", a.status, a.header.Get("Location"))
		}
		// After that login, the session cookie of the app host gives the code for the callback.
		a = f.authorizeOn("orbit-app.test", f.owner, c)
		back, _ := url.Parse(a.header.Get("Location"))
		if a.status != http.StatusSeeOther || back == nil || !strings.HasPrefix(back.String(), callback+"?") ||
			back.Query().Get("code") == "" || back.Query().Get("state") != "the-state" || back.Query().Get("iss") != origin {
			t.Fatalf("signed in: %d %s", a.status, a.header.Get("Location"))
		}
		if tokens := f.token(grant(back.Query().Get("code"), c.secret, "", callback, c.id)); tokens.status != http.StatusOK ||
			tokens.body["id_token"] == nil {
			t.Fatalf("token: %d %v", tokens.status, tokens.body)
		}
	})
}

func TestACodeWorksOnceWithItsVerifierSecretAndRedirect(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s6b_apps_code_", func(t *testing.T, database *db.Database) {
		f := newAppsFixture(t, database)
		c, other := f.addApp("Report", "owner"), f.addApp("Other", "owner")
		_, code := f.authorize(f.owner, c)
		// Wrong secret, wrong client, wrong verifier, wrong redirect: nothing is used up.
		if a := f.token(grant(code, "wrong", verifier, callback, c.id)); a.status != http.StatusUnauthorized || a.body["error"] != "invalid_client" {
			t.Fatalf("wrong secret: %d %v", a.status, a.body)
		}
		for name, fields := range map[string]url.Values{
			"client":   grant(code, other.secret, verifier, callback, other.id),
			"verifier": grant(code, c.secret, strings.Repeat("z", 50), callback, c.id),
			"redirect": grant(code, c.secret, verifier, "https://app.example.com/other", c.id),
		} {
			if a := f.token(fields); a.body["error"] != "invalid_grant" {
				t.Fatalf("wrong %s: %d %v", name, a.status, a.body)
			}
		}
		first := f.redeem(c, code)
		if first.status != http.StatusOK {
			t.Fatalf("redeem: %d %v", first.status, first.body)
		}
		access := first.body["access_token"].(string)
		if f.userinfo(access) != http.StatusOK {
			t.Fatal("userinfo")
		}
		// The second use fails and ends the token of the first.
		if a := f.redeem(c, code); a.status != http.StatusBadRequest || f.userinfo(access) != http.StatusUnauthorized {
			t.Fatalf("second use: %d, userinfo %d", a.status, f.userinfo(access))
		}
		// A code made with PKCE needs the verifier.
		_, code = f.authorize(f.owner, c)
		if a := f.token(grant(code, c.secret, "", callback, c.id)); a.body["error"] != "invalid_grant" {
			t.Fatalf("no verifier: %d %v", a.status, a.body)
		}
		// A rotated secret: the old one is refused, tokens end.
		access = f.signIn(f.owner, c)
		rotated := f.api("POST", "/workspace-apps/"+c.appID+"/rotate-secret", f.owner, nil)
		if rotated.status != http.StatusOK || rotated.body["client_secret"] == c.secret || f.userinfo(access) != http.StatusUnauthorized {
			t.Fatalf("rotate: %d %v", rotated.status, rotated.body)
		}
		_, code = f.authorize(f.owner, c)
		if a := f.redeem(c, code); a.status != http.StatusUnauthorized {
			t.Fatalf("old secret: %d %v", a.status, a.body)
		}
	})
}

func TestRemovalDeletionAndARoleChangeEndAccess(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s6b_apps_removal_", func(t *testing.T, database *db.Database) {
		f := newAppsFixture(t, database)
		ctx := context.Background()
		c := f.addApp("Report", "owner", "member")
		memberID := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, f.workspace, memberID, "member")
		member := testdb.Session(t, database, memberID)

		// A role that is no longer allowed: at once, with the token still stored.
		access := f.signIn(member, c)
		if a := f.api("PATCH", "/workspace-apps/"+c.appID, f.owner, map[string]any{"allowed_roles": []string{"owner"}}); a.status != http.StatusOK ||
			f.userinfo(access) != http.StatusUnauthorized {
			t.Fatalf("role change: %d, userinfo %d", a.status, f.userinfo(access))
		}
		f.api("PATCH", "/workspace-apps/"+c.appID, f.owner, map[string]any{"allowed_roles": []string{"owner", "member"}})
		if f.userinfo(access) != http.StatusOK {
			t.Fatal("the role came back, the token did not")
		}

		// A removed member (RevokeMember in the leave transaction): tokens and pending codes are deleted.
		_, pending := f.authorize(member, c)
		tx, err := database.Pool().BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := apps.RevokeMember(ctx, tx, f.workspace, memberID); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("DELETE FROM memberships WHERE user_id = $1", memberID); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if f.count("app_oidc_tokens", c.appID) != 0 || f.count("app_oidc_codes", c.appID) != 0 ||
			f.userinfo(access) != http.StatusUnauthorized || f.redeem(c, pending).status != http.StatusBadRequest {
			t.Fatal("the removed member kept access")
		}

		// Turning sign-in off removes the client and what it gave out.
		off := f.addApp("Off", "owner")
		f.signIn(f.owner, off)
		if f.count("app_oidc_tokens", off.appID) != 1 {
			t.Fatal("no token")
		}
		if a := f.api("PATCH", "/workspace-apps/"+off.appID, f.owner, map[string]any{"redirect_uris": []string{}}); a.body["sign_in"] != nil ||
			f.count("app_oidc_tokens", off.appID) != 0 {
			t.Fatalf("sign-in off: %v", a.body)
		}

		// A deleted app: client, codes and tokens go.
		access = f.signIn(f.owner, c)
		_, pending = f.authorize(f.owner, c)
		if a := f.api("DELETE", "/workspace-apps/"+c.appID, f.owner, nil); a.status != http.StatusNoContent {
			t.Fatalf("delete: %d", a.status)
		}
		if f.count("app_oidc_tokens", c.appID) != 0 || f.count("app_oidc_codes", c.appID) != 0 ||
			f.userinfo(access) != http.StatusUnauthorized || f.redeem(c, pending).status != http.StatusUnauthorized {
			t.Fatal("the deleted app kept access")
		}
		if a, _ := f.authorize(f.owner, c); a.status != http.StatusBadRequest {
			t.Fatalf("authorize a deleted app: %d", a.status)
		}
	})
}
