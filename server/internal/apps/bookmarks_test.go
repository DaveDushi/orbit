package apps_test

// Apps as bookmarks: each person's own bookmarks (nobody else's), the remembered framing check, and "Sign in with
// Orbit" handed from the desktop's browser panel to the Orbit page's session.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/apps"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestBookmarksAreEachPersonsOwnAndRememberWhetherTheyFrame(t *testing.T) {
	testdb.EachBackendNamed(t, "go_bookmarks_", func(t *testing.T, database *db.Database) {
		auth := session.NewAuthenticator(database, session.SecureCookies())
		// Sites on "blocked.example" refuse framing; the others allow it.
		check := func(_ context.Context, address string) *bool {
			allowed := !strings.Contains(address, "blocked.example")
			return &allowed
		}
		appsState := apps.New(database, auth, origin, &[32]byte{3}, false).WithFrameCheck(check)
		router := httpx.NewRouter()
		apps.Register(router, appsState)
		owner := testdb.User(t, database, "owner@example.com")
		f := &appsFixture{t: t, db: database, router: router, workspace: testdb.Workspace(t, database, owner, "Acme"),
			owner: testdb.Session(t, database, owner)}
		bob := testdb.User(t, database, "bob@example.com")
		testdb.Member(t, database, f.workspace, bob, "member")
		bobToken := testdb.Session(t, database, bob)

		mine := f.api("POST", "/bookmarks", f.owner, map[string]any{"name": " Bank ", "url": "https://blocked.example/login"})
		if mine.status != http.StatusCreated || mine.body["name"] != "Bank" || mine.body["icon"] != "link" {
			t.Fatalf("add: %d %v", mine.status, mine.body)
		}
		for _, bad := range []map[string]any{{"name": "", "url": "https://a.example"}, {"name": "x", "url": "http://a.example"},
			{"name": "x", "url": "javascript:alert(1)"}, {"name": "x", "url": "https://orbit.test/chat"},
			{"name": "x", "url": "https://a.example", "icon": "skull"}} {
			if a := f.api("POST", "/bookmarks", f.owner, bad); a.status != http.StatusUnprocessableEntity {
				t.Errorf("%v: %d", bad, a.status)
			}
		}
		// Bob sees none of David's bookmarks and cannot remove them.
		if list := f.api("GET", "/bookmarks", bobToken, nil); list.status != 200 || len(list.body["items"].([]any)) != 0 {
			t.Fatalf("Bob's list: %v", list.body)
		}
		if a := f.api("DELETE", "/bookmarks/"+mine.body["id"].(string), bobToken, nil); a.status != http.StatusNotFound {
			t.Fatalf("Bob removed David's bookmark: %d", a.status)
		}
		// Its wrapper document frames only its own site, for David only.
		wrapper := f.api("GET", "/bookmarks/"+mine.body["id"].(string)+"/frame", f.owner, nil)
		if wrapper.status != 200 || !strings.Contains(wrapper.header.Get("Content-Security-Policy"), "frame-src https://blocked.example;") {
			t.Fatalf("wrapper: %d %v", wrapper.status, wrapper.header)
		}
		if a := f.api("GET", "/bookmarks/"+mine.body["id"].(string)+"/frame", bobToken, nil); a.status != http.StatusNotFound {
			t.Fatalf("Bob's wrapper: %d", a.status)
		}
		// The check runs in the background and is remembered.
		var frame string
		for i := 0; i < 50 && frame != "blocked"; i++ {
			time.Sleep(20 * time.Millisecond)
			frame = f.api("GET", "/bookmarks", f.owner, nil).body["items"].([]any)[0].(map[string]any)["frame"].(string)
		}
		if frame != "blocked" {
			t.Fatalf("frame: %q", frame)
		}
		// An app is checked too.
		f.api("POST", "/workspace-apps", f.owner, map[string]any{"name": "Shop", "url": "https://shop.example/admin"})
		for i := 0; i < 50 && frame != "allowed"; i++ {
			time.Sleep(20 * time.Millisecond)
			frame = f.api("GET", "/apps", bobToken, nil).body["items"].([]any)[0].(map[string]any)["frame"].(string)
		}
		if frame != "allowed" {
			t.Fatalf("app frame: %q", frame)
		}
		for i := 2; i <= 50; i++ {
			f.api("POST", "/bookmarks", f.owner, map[string]any{"name": "B", "url": "https://a.example/"})
		}
		if a := f.api("POST", "/bookmarks", f.owner, map[string]any{"name": "B", "url": "https://a.example/"}); a.status != 422 {
			t.Fatalf("51st: %d", a.status)
		}
		if a := f.api("DELETE", "/bookmarks/"+mine.body["id"].(string), f.owner, nil); a.status != http.StatusNoContent {
			t.Fatalf("remove: %d", a.status)
		}
	})
}

func TestTheDesktopsAppSignInUsesTheOrbitPagesSession(t *testing.T) {
	testdb.EachBackendNamed(t, "go_bookmarks_signin_", func(t *testing.T, database *db.Database) {
		f := newAppsFixture(t, database)
		app := f.addApp("Shop", "owner", "admin", "member")
		query := url.Values{"client_id": {app.id}, "response_type": {"code"}, "redirect_uri": {callback},
			"scope": {"openid email"}, "state": {"s1"}}
		handOff := func(token, address string) answer {
			request := httptest.NewRequest("POST", "/api/v1/apps/sign-in", strings.NewReader(`{"url":"`+address+`"}`))
			request.Header.Set("Content-Type", "application/json")
			if token != "" {
				request.Header.Set("Authorization", "Bearer "+token)
			}
			return f.send(request)
		}
		got := handOff(f.owner, origin+"/oauth/authorize?"+query.Encode())
		location, _ := url.Parse(got.body["location"].(string))
		if got.status != 200 || !strings.HasPrefix(got.body["location"].(string), callback+"?") || location.Query().Get("code") == "" ||
			location.Query().Get("state") != "s1" {
			t.Fatalf("hand-off: %d %v", got.status, got.body)
		}
		// The code works like one from /oauth/authorize.
		tokens := f.token(grant(location.Query().Get("code"), app.secret, "", callback, app.id))
		if tokens.status != 200 {
			t.Fatalf("token: %d %v", tokens.status, tokens.body)
		}
		for _, bad := range []string{"https://evil.example/oauth/authorize?" + query.Encode(), origin + "/oauth/authorize?client_id=x",
			origin + "/login"} {
			if a := handOff(f.owner, bad); a.status != http.StatusUnprocessableEntity {
				t.Errorf("%s: %d", bad, a.status)
			}
		}
		wrong := url.Values{"client_id": {app.id}, "response_type": {"code"}, "redirect_uri": {"https://evil.example/cb"}, "scope": {"openid"}}
		if a := handOff(f.owner, origin+"/oauth/authorize?"+wrong.Encode()); a.status == 200 {
			t.Fatalf("an unregistered redirect: %v", a.body)
		}
		if a := handOff("", origin+"/oauth/authorize?"+query.Encode()); a.status != http.StatusUnauthorized {
			t.Fatalf("no session: %d", a.status)
		}
	})
}
