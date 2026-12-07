package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// Fork (S4b): Rust tests/task_doc_links.rs (the rules without a private project) as a Go test.
func TestMembersLinkOnlyWhatTheySeeAndSeeOnlyTheirLinks(t *testing.T) {
	eachFollowEnv(t, func(e followEnv) {
		ctx := context.Background()
		now := timestamp.Now()
		var space string
		if err := e.database.Pool().QueryRowContext(ctx, "SELECT id FROM teamspaces WHERE workspace_id = $1 "+
			"ORDER BY position LIMIT 1", e.f.ws).Scan(&space); err != nil {
			space = id.New().String()
			exec(t, e.database, "INSERT INTO teamspaces (id, workspace_id, name, position, created_by, created_at, "+
				"updated_at) VALUES ($1, $2, 'Team', 0, $3, $4, $4)", space, e.f.ws, e.f.owner, now)
		}
		page := func(title string, teamspace, owner any) string {
			pageID := id.New().String()
			exec(t, e.database, "INSERT INTO pages (id, workspace_id, title, creator_id, updated_by, created_at, "+
				"updated_at, teamspace_id, owner_id) VALUES ($1, $2, $3, $4, $4, $5, $5, $6, $7)", pageID, e.f.ws, title,
				e.f.owner, now, teamspace, owner)
			return pageID
		}
		team := page("Team plan", space, nil)
		ownerNotes := page("Owner notes", nil, e.f.owner)
		memberNotes := page("Member notes", nil, e.f.member)
		task := e.task()
		link := func(client writesClient, task, page string) (int, map[string]any) {
			return client.call("POST", e.base+"/"+task+"/linked-docs", `{"page_id":"`+page+`"}`)
		}
		docs := func(client writesClient, task string) []string {
			t.Helper()
			status, raw := client.raw("GET", e.base+"/"+task+"/linked-docs", "")
			if status != http.StatusOK {
				t.Fatalf("linked docs: %d %s", status, raw)
			}
			var out []string
			for _, item := range decodeList(t, raw) {
				out = append(out, item["id"].(string))
			}
			return out
		}
		if status, doc := link(e.owner, task, team); status != http.StatusCreated || doc["title"] != "Team plan" ||
			doc["private"] != false {
			t.Fatalf("link: %d %v", status, doc)
		}
		if status, _ := link(e.owner, task, team); status != http.StatusCreated {
			t.Fatalf("link again: %d", status)
		}
		for _, c := range []struct {
			client writesClient
			page   string
		}{{e.owner, ownerNotes}, {e.member, memberNotes}} {
			if status, body := link(c.client, task, c.page); status != http.StatusCreated {
				t.Fatalf("own private page: %d %v", status, body)
			}
		}
		if n := e.count(t, "SELECT COUNT(*) FROM task_doc_links"); n != 3 {
			t.Fatalf("links: %d", n)
		}
		if got := docs(e.owner, task); !slices.Equal(got, []string{team, ownerNotes}) {
			t.Errorf("owner sees %v", got)
		}
		if got := docs(e.member, task); !slices.Equal(got, []string{team, memberNotes}) {
			t.Errorf("member sees %v", got)
		}
		// Another member's private page: no link, no list; a page that does not exist or a bad id: 422.
		if status, body := link(e.member, task, ownerNotes); status != http.StatusUnprocessableEntity ||
			body["code"] != "validation_failed" {
			t.Errorf("link a hidden page: %d %v", status, body)
		}
		pagePath := "/api/v1/workspaces/" + e.f.ws.String() + "/pages/"
		if status, _ := e.member.call("GET", pagePath+ownerNotes+"/linked-tasks", ""); status != http.StatusNotFound {
			t.Errorf("linked tasks of a hidden page: %d", status)
		}
		if status, _ := e.member.raw("DELETE", e.base+"/"+task+"/linked-docs/"+ownerNotes, ""); status != http.StatusNotFound {
			t.Errorf("unlink a hidden page: %d", status)
		}
		for _, bad := range []string{"nope", id.New().String()} {
			if status, _ := link(e.owner, task, bad); status != http.StatusUnprocessableEntity {
				t.Errorf("link %s: %d", bad, status)
			}
		}
		// A guest reaches no link at all.
		if status, _ := link(e.guest, task, team); status != http.StatusNotFound {
			t.Errorf("guest link: %d", status)
		}
		if status, _ := e.guest.raw("GET", e.base+"/"+task+"/linked-docs", ""); status != http.StatusNotFound {
			t.Errorf("guest list: %d", status)
		}
		if status, _ := e.guest.raw("GET", pagePath+team+"/linked-tasks", ""); status != http.StatusNotFound {
			t.Errorf("guest linked tasks: %d", status)
		}
		// The audit log never stores a title; unlinking twice is 404 the second time; a trashed page is hidden.
		if n := e.count(t, "SELECT COUNT(*) FROM audit_events WHERE action LIKE 'task.doc_%' AND metadata_json LIKE '%notes%'"); n != 0 {
			t.Errorf("titles in the audit log: %d", n)
		}
		if status, _ := e.owner.raw("DELETE", e.base+"/"+task+"/linked-docs/"+ownerNotes, ""); status != http.StatusNoContent {
			t.Errorf("unlink: %d", status)
		}
		if status, _ := e.owner.raw("DELETE", e.base+"/"+task+"/linked-docs/"+ownerNotes, ""); status != http.StatusNotFound {
			t.Errorf("unlink again: %d", status)
		}
		exec(t, e.database, "UPDATE pages SET deleted_at = 1 WHERE id = $1", team)
		if got := docs(e.owner, task); len(got) != 0 {
			t.Errorf("trashed page listed: %v", got)
		}
		if status, _ := link(e.owner, task, team); status != http.StatusUnprocessableEntity {
			t.Errorf("link a trashed page: %d", status)
		}
	})
}

func decodeList(t *testing.T, raw []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out
}
