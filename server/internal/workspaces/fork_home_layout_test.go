package workspaces_test

import (
	"net/http"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Fork (upstream 5de2f9fe): the Home layout keeps the columns and the start page next to the cards. A save without
// them (an older app) keeps the saved values, and a value outside the bounds is refused without a change.
func TestHomeLayoutColumnsAndStartPage(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		e := newEnv(t, database)
		path := e.base + "/home-layout"
		layout := e.owner.do("GET", path, nil).obj(t)
		if layout["columns"] != float64(2) || layout["start_page"] != "home" || layout["customized"] != false {
			t.Fatalf("default: %v", layout)
		}

		saved := e.owner.do("PUT", path, map[string]any{"cards": []any{map[string]any{"id": "inbox"}},
			"columns": 1, "start_page": "chat"})
		if saved.status != http.StatusOK {
			t.Fatalf("save: %d %s", saved.status, saved.raw)
		}
		// an older app sends only the cards
		if r := e.owner.do("PUT", path, map[string]any{"cards": []any{map[string]any{"id": "overdue"}}}); r.status != http.StatusOK {
			t.Fatalf("cards only: %d %s", r.status, r.raw)
		}
		for _, refused := range []map[string]any{
			{"cards": []any{}, "columns": 3},
			{"cards": []any{}, "columns": 0},
			{"cards": []any{}, "start_page": ""},
			{"cards": []any{}, "start_page": "Chat!"},
		} {
			if r := e.owner.do("PUT", path, refused); r.status != http.StatusUnprocessableEntity {
				t.Errorf("%v: %d %s", refused, r.status, r.raw)
			}
		}
		layout = e.owner.do("GET", path, nil).obj(t)
		cards := layout["cards"].([]any)
		if layout["columns"] != float64(1) || layout["start_page"] != "chat" || len(cards) != 1 ||
			cards[0].(map[string]any)["id"] != "overdue" {
			t.Fatalf("saved: %v", layout)
		}

		// the layout belongs to the person: another member still has the defaults
		member, _ := e.joined("member@example.com", e.workspace, "member")
		if other := member.do("GET", path, nil).obj(t); other["columns"] != float64(2) || other["start_page"] != "home" {
			t.Fatalf("other member: %v", other)
		}
	})
}
