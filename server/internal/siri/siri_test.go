package siri_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/siri"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

type world struct {
	t         *testing.T
	database  *db.Database
	server    *httptest.Server
	workspace id.ID
}

type user struct {
	w     *world
	id    id.ID
	token string
}

func newWorld(t *testing.T, database *db.Database) (*world, user) {
	t.Helper()
	router := httpx.NewRouter()
	auth := session.NewAuthenticator(database, session.SecureCookies())
	chat.Register(router, auth, chat.NewStore(database), chat.Services{PublicOrigin: "https://orbit.test", Development: true})
	siri.Register(router, auth, database)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	ownerID := testdb.User(t, database, "owner@example.com")
	w := &world{t: t, database: database, server: server, workspace: testdb.Workspace(t, database, ownerID, "Acme")}
	owner := user{w, ownerID, testdb.Session(t, database, ownerID)}
	w.rename(owner, "Olivia Owner")
	return w, owner
}

func (w *world) rename(u user, name string) {
	w.t.Helper()
	if _, err := w.database.Pool().ExecContext(context.Background(),
		"UPDATE users SET display_name = $1 WHERE id = $2", name, u.id); err != nil {
		w.t.Fatal(err)
	}
}

// join adds a person with role to workspace and signs them in.
func (w *world) join(workspace id.ID, email, name, role string) user {
	w.t.Helper()
	userID := testdb.User(w.t, w.database, email)
	testdb.Member(w.t, w.database, workspace, userID, role)
	u := user{w, userID, testdb.Session(w.t, w.database, userID)}
	w.rename(u, name)
	return u
}

func (u user) call(method, path string, body any) (int, map[string]any) {
	u.w.t.Helper()
	var text string
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			u.w.t.Fatal(err)
		}
		text = string(encoded)
	}
	request, err := http.NewRequest(method, u.w.server.URL+path, strings.NewReader(text))
	if err != nil {
		u.w.t.Fatal(err)
	}
	if text != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if u.token != "" {
		request.Header.Set("Authorization", "Bearer "+u.token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		u.w.t.Fatal(err)
	}
	defer response.Body.Close()
	decoded := map[string]any{}
	_ = json.NewDecoder(response.Body).Decode(&decoded)
	return response.StatusCode, decoded
}

func (u user) ws(rest string) string { return "/api/v1/workspaces/" + u.w.workspace.String() + rest }

// write is a chat write that must succeed; it returns the id of its result.
func (u user) write(method, rest string, body any) string {
	u.w.t.Helper()
	status, decoded := u.call(method, u.ws(rest), body)
	if status != http.StatusOK {
		u.w.t.Fatalf("%s %s: %d %v", method, rest, status, decoded)
	}
	result, _ := decoded["result"].(map[string]any)
	value, _ := result["id"].(string)
	return value
}

func (u user) items(path string) []map[string]any {
	u.w.t.Helper()
	status, decoded := u.call("GET", path, nil)
	if status != http.StatusOK {
		u.w.t.Fatalf("GET %s: %d %v", path, status, decoded)
	}
	raw, _ := decoded["items"].([]any)
	items := []map[string]any{}
	for _, item := range raw {
		items = append(items, item.(map[string]any))
	}
	return items
}

func (u user) recipients(name string) []string {
	u.w.t.Helper()
	var names []string
	for _, item := range u.items(u.ws("/siri/recipients?name=" + url.QueryEscape(name))) {
		names = append(names, item["kind"].(string)+":"+item["name"].(string))
	}
	return names
}

func equal(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

func TestRecipients(t *testing.T) {
	testdb.EachBackendNamed(t, "go_siri_", func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		rachel := w.join(w.workspace, "rachel@example.com", "Rachel Green", "member")
		w.join(w.workspace, "rachelle@example.com", "Rachelle Stone", "member")
		w.join(w.workspace, "gone@example.invalid", "Rachel Deleted", "member")
		guest := w.join(w.workspace, "gina@example.com", "Gina Guest", "guest")
		otherWorkspace := testdb.Workspace(t, database, rachel.id, "Other")
		outsider := w.join(otherWorkspace, "out@example.com", "Rachel Outside", "member")

		owner.write("POST", "/chat/conversations", map[string]any{"name": "eng-backend", "kind": "public", "member_ids": []string{}})
		rachel.write("POST", "/chat/conversations", map[string]any{"name": "secret-plans", "kind": "private", "member_ids": []string{}})

		// People of the workspace only; a deleted account and a guest who shares nothing with the caller stay out.
		equal(t, "rachel", owner.recipients("rachel"), []string{"person:Rachel Green"})
		equal(t, "rach", owner.recipients("rach"), []string{"person:Rachel Green", "person:Rachelle Stone"})
		equal(t, "spoken channel", owner.recipients("eng backend"), []string{"channel:eng-backend"})
		equal(t, "a private channel of others", owner.recipients("secret plans"), nil)
		equal(t, "guest unknown", owner.recipients("gina"), nil)

		// A guest finds only the people they share a conversation with, and they find the guest.
		equal(t, "guest alone", guest.recipients("olivia"), nil)
		owner.write("POST", "/chat/conversations", map[string]any{"name": "clients", "kind": "private",
			"member_ids": []string{guest.id.String()}})
		equal(t, "guest shares", guest.recipients("olivia"), []string{"person:Olivia Owner"})
		equal(t, "guest known", owner.recipients("gina"), []string{"person:Gina Guest"})

		// Another workspace's member gets 404, no session 401, no name 422.
		if status, _ := outsider.call("GET", owner.ws("/siri/recipients?name=rachel"), nil); status != http.StatusNotFound {
			t.Errorf("outsider: %d", status)
		}
		if status, _ := (user{w, id.ID{}, ""}).call("GET", owner.ws("/siri/recipients?name=rachel"), nil); status != http.StatusUnauthorized {
			t.Errorf("no session: %d", status)
		}
		if status, _ := owner.call("GET", owner.ws("/siri/recipients?name=%20"), nil); status != http.StatusUnprocessableEntity {
			t.Errorf("no name: %d", status)
		}
	})
}

func TestUnread(t *testing.T) {
	testdb.EachBackendNamed(t, "go_siri_", func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		rachel := w.join(w.workspace, "rachel@example.com", "Rachel Green", "member")
		ross := w.join(w.workspace, "ross@example.com", "Ross Geller", "member")

		dm := rachel.write("POST", "/chat/dms", map[string]any{"user_ids": []string{owner.id.String()}})
		rachel.write("POST", "/chat/conversations/"+dm+"/messages", map[string]any{"body": "Lunch, <@" + owner.id.String() + ">?", "nonce": "n1"})
		channel := owner.write("POST", "/chat/conversations", map[string]any{"name": "design", "kind": "public",
			"member_ids": []string{rachel.id.String(), ross.id.String()}})
		owner.write("POST", "/chat/conversations/"+channel+"/messages", map[string]any{"body": "my own message", "nonce": "n2"})
		ross.write("POST", "/chat/conversations/"+channel+"/messages", map[string]any{"body": "**New** mockups", "nonce": "n3"})
		muted := owner.write("POST", "/chat/conversations", map[string]any{"name": "random", "kind": "public",
			"member_ids": []string{ross.id.String()}})
		owner.write("PATCH", "/chat/conversations/"+muted+"/state", map[string]any{"notify": "muted"})
		ross.write("POST", "/chat/conversations/"+muted+"/messages", map[string]any{"body": "muted chatter", "nonce": "n4"})

		lines := func(u user) []string {
			var got []string
			for _, item := range u.items(u.ws("/siri/unread")) {
				group := "-"
				if name, ok := item["group_name"].(string); ok {
					group = name
				}
				got = append(got, item["sender"].(map[string]any)["name"].(string)+"@"+group+": "+item["text"].(string))
			}
			return got
		}
		// Newest first, mentions as names, no Markdown, not the caller's own and not a muted conversation's.
		equal(t, "owner", lines(owner), []string{"Ross Geller@design: New mockups", "Rachel Green@-: Lunch, @Olivia Owner?"})
		// Ross sees only his own conversations: nothing of the owner's DM.
		equal(t, "ross", lines(ross), nil)

		// Siri marks a conversation read through the chat route.
		owner.write("POST", "/chat/conversations/"+dm+"/read", nil)
		equal(t, "after read", lines(owner), []string{"Ross Geller@design: New mockups"})
		if status, _ := owner.call("GET", owner.ws("/siri/unread?limit=0"), nil); status != http.StatusUnprocessableEntity {
			t.Errorf("limit 0: %d", status)
		}
		if status, _ := ross.call("GET", "/api/v1/workspaces/"+id.New().String()+"/siri/unread", nil); status != http.StatusNotFound {
			t.Errorf("unknown workspace: %d", status)
		}
	})
}

func TestScore(t *testing.T) {
	for _, c := range []struct {
		spoken, name string
		want         int
	}{
		{"Rachel Green", "rachel green", 100},
		{"design team", "design-team", 100},
		{"jose", "José", 100},
		{"rachel", "Rachel Green", 80},
		{"green", "Rachel Green", 80},
		{"rach g", "Rachel Green", 60},
		{"green rachel", "Rachel Green", 0},
		{"ache", "Rachel", 30},
		{"ra", "Rachel", 60},
		{"bob", "Rachel", 0},
		{"", "Rachel", 0},
	} {
		if got := siri.Score(c.spoken, c.name); got != c.want {
			t.Errorf("Score(%q, %q) = %d, want %d", c.spoken, c.name, got, c.want)
		}
	}
}
