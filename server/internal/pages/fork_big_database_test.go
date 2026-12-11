package pages_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// Fork: the page tree walks of a big database stay fast (migration 20261211084507_pages_parent and `subtree CROSS
// JOIN pages`). Before, SQLite scanned the pages once per row: with 20,000 rows the tree took 38 s, a trash 53 s
// and a restore timed out. Each step here took seconds with 8,000 rows; it now takes milliseconds.
func TestTheTreeTrashAndRestoreOfBigDatabasesStayFast(t *testing.T) {
	run(t, func(t *testing.T, f *fixture) {
		big := f.owner.must(201, "POST", f.base, `{"title":"Big","kind":"database"}`)
		other := f.owner.must(201, "POST", f.base, `{"title":"Other","kind":"database"}`)
		rows := insertRows(t, f, big["id"].(string), 8000)
		insertRows(t, f, other["id"].(string), 8000)
		// Postgres plans with the statistics autovacuum takes after a big write (within a minute).
		analyze := func() {
			if f.database.Backend() == db.Postgres {
				if _, err := f.database.Pool().Exec("ANALYZE pages"); err != nil {
					t.Fatal(err)
				}
			}
		}
		analyze()
		linking := f.owner.must(201, "POST", f.base, `{"title":"Linking"}`)
		f.owner.must(200, "PATCH", f.page(linking), `{"expected_version":0,"content":[`+
			`{"id":"p","type":"page","props":{"pageId":"`+rows[0]+`"},"content":[],"children":[]}]}`)

		timed := func(name string, step func()) {
			t.Helper()
			start := time.Now()
			step()
			if took := time.Since(start); took > 3*time.Second {
				t.Errorf("%s took %v", name, took)
			}
		}
		timed("tree", func() {
			if got := len(items(f.owner.must(200, "GET", f.base, ""))); got != 3 {
				t.Fatalf("tree: %d pages, want the 2 databases and Linking", got)
			}
		})
		timed("trash", func() { f.owner.must(204, "DELETE", f.page(big)+"?expected_version=0", "") })
		analyze()
		timed("trashed page", func() {
			detail := f.owner.must(200, "GET", f.base+"/trash/"+big["id"].(string), "")
			if got := len(detail["sub_pages"].([]any)); got != 8000 {
				t.Fatalf("trashed rows: %d", got)
			}
		})
		if content := fmt.Sprint(f.owner.must(200, "GET", f.page(linking), "")["content"]); strings.Contains(content, rows[0]) {
			t.Fatalf("the link to a trashed row stays: %s", content)
		}
		timed("restore", func() { f.owner.must(200, "POST", f.page(big)+"/restore", `{"expected_version":1}`) })
		var live int64
		if err := f.database.Pool().QueryRow("SELECT COUNT(*) FROM pages WHERE parent_id = $1 AND deleted_at IS NULL",
			big["id"]).Scan(&live); err != nil || live != 8000 {
			t.Fatalf("restored rows: %d %v", live, err)
		}
	})
}

// insertRows inserts n row pages of database, 200 per statement, and returns their ids.
func insertRows(t *testing.T, f *fixture, database string, n int) []string {
	t.Helper()
	now := timestamp.Now()
	ids := make([]string, 0, n)
	for start := 0; start < n; start += 200 {
		var sql strings.Builder
		sql.WriteString("INSERT INTO pages (id, workspace_id, parent_id, teamspace_id, title, content_json, " +
			"content_text, position, creator_id, updated_by, version, created_at, updated_at, kind, property_text) VALUES ")
		var args []any
		for i := start; i < min(start+200, n); i++ {
			if i > start {
				sql.WriteString(", ")
			}
			p := len(args)
			fmt.Fprintf(&sql, "($%d, $%d, $%d, $%d, $%d, '[]', '', $%d, $%d, $%d, 0, $%d, $%d, 'page', '')",
				p+1, p+2, p+3, p+4, p+5, p+6, p+7, p+8, p+9, p+10)
			row := id.New().String()
			ids = append(ids, row)
			args = append(args, row, f.workspaceID, database, f.defaultT, fmt.Sprintf("Row %d", i), i, f.ownerID,
				f.ownerID, now, now)
		}
		if _, err := f.database.Pool().Exec(sql.String(), args...); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}
