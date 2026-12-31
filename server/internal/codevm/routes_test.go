package codevm

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestTheProjectSwitchIsForOwnersAndAdminsOfThatWorkspace(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		f.s.auth = session.NewAuthenticator(database, session.SecureCookies())
		f.s.identity = identity.NewStore(database)
		router := httpx.NewRouter()
		Register(router, f.s)
		server := httptest.NewServer(router)
		t.Cleanup(server.Close)
		call := func(method, path, token, body string) (int, map[string]any) {
			request, _ := http.NewRequest(method, server.URL+path, strings.NewReader(body))
			request.Header.Set("Authorization", "Bearer "+token)
			request.Header.Set("Content-Type", "application/json")
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			data, _ := io.ReadAll(response.Body)
			var answer map[string]any
			_ = json.Unmarshal(data, &answer)
			return response.StatusCode, answer
		}
		owner, member := testdb.Session(t, database, f.owner), testdb.Session(t, database, f.member)
		outsider := testdb.Session(t, database, f.outsider)
		path := "/api/v1/workspaces/" + f.ws.String() + "/projects/" + f.unconnected.String() + "/code-workspace"
		connected := "/api/v1/workspaces/" + f.ws.String() + "/projects/" + f.project.String() + "/code-workspace"
		if status, _ := call("PUT", connected, member, `{"enabled":false}`); status != http.StatusForbidden {
			t.Fatalf("a member turned it off: %d", status)
		}
		// Another workspace's person, with this workspace's ids or their own workspace's id: not found.
		if status, _ := call("GET", connected, outsider, ""); status != http.StatusNotFound {
			t.Fatalf("outsider %d", status)
		}
		other := "/api/v1/workspaces/" + f.other.String() + "/projects/" + f.project.String() + "/code-workspace"
		if status, _ := call("PUT", other, outsider, `{"enabled":true}`); status != http.StatusNotFound {
			t.Fatalf("outsider through their workspace %d", status)
		}
		if status, answer := call("PUT", path, owner, `{"enabled":true}`); status != http.StatusConflict ||
			answer["code"] != "github_not_connected" {
			t.Fatalf("no repository: %d %v", status, answer)
		}
		status, answer := call("GET", connected, member, "")
		if status != 200 || answer["enabled"] != true || answer["available"] != true || answer["setup_script"] != nil {
			t.Fatalf("member view %d %v", status, answer)
		}
		status, answer = call("PUT", connected, owner, `{"enabled":true,"setup_script":"apt-get install -y jq"}`)
		if status != 200 || answer["setup_script"] != "apt-get install -y jq" {
			t.Fatalf("owner save %d %v", status, answer)
		}
		// Admin → Code workspaces: installation admins only, and the key never comes back.
		if status, _ := call("GET", "/api/v1/admin/settings/code-workspaces", member, ""); status != http.StatusForbidden {
			t.Fatalf("member admin view %d", status)
		}
		status, answer = call("GET", "/api/v1/admin/settings/code-workspaces", owner, "")
		raw, _ := json.Marshal(answer)
		if status != 200 || answer["has_api_key"] != true || strings.Contains(string(raw), "exe1.test-key") {
			t.Fatalf("admin view %d %s", status, raw)
		}
		// Saving without api_key keeps the key.
		if status, answer = call("PUT", "/api/v1/admin/settings/code-workspaces", owner,
			`{"enabled":true,"cpu":4,"memory_gb":8,"idle_minutes":15,"monthly_cap_cents":5000,"task_minutes":45,"task_budget_cents":500}`); status != 200 || answer["has_api_key"] != true {
			t.Fatalf("admin save %d %v", status, answer)
		}
		// The model route refuses a request without a live task token.
		if status, _ := call("POST", ProxyPath, "orbit-code.nothing", `{}`); status != http.StatusUnauthorized {
			t.Fatalf("proxy %d", status)
		}
	})
}
