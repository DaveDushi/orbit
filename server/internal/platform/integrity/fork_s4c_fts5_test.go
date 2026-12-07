package integrity

// Fork: SQLite 3.54 (modernc) reports `fts5: checksum mismatch for table "x"` from PRAGMA integrity_check on a
// pooled connection whose FTS5 cache is older than another connection's write, while the index is fine. Go stopped
// the server on it (d4-export-errors, 2 of 20 runs).

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
)

func TestFullPassesOnAConnectionWithAnOldFTS5Cache(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(ctx, db.NewConfig(filepath.Join(t.TempDir(), "orbit.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	pool := database.Pool()
	if _, err := pool.ExecContext(ctx, `CREATE VIRTUAL TABLE page_search USING fts5(title, body, props,
		tokenize = 'unicode61 remove_diacritics 2')`); err != nil {
		t.Fatal(err)
	}
	pool.SetMaxIdleConns(1)
	reader, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	write := func(sql string, args ...any) {
		t.Helper()
		if _, err := writer.ExecContext(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		write(`INSERT INTO page_search (title, body, props) VALUES ($1, $2, '')`, fmt.Sprint("title ", i), fmt.Sprint("body ", i))
	}
	var n int64
	if err := reader.QueryRowContext(ctx, `SELECT count(*) FROM page_search WHERE page_search MATCH 'body'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	write(`DELETE FROM page_search WHERE rowid IN (1, 2, 3)`)
	write(`UPDATE page_search SET body = body || ' more' WHERE rowid = 10`)
	write(`INSERT INTO page_search (title, body, props) VALUES ('new', 'new body', '')`)
	// The reader stays the only idle connection, so Full runs on it.
	reader.Close()
	writer.Close()

	if err := NewService(database).Full(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFTS5ChecksumFindingsNameOnlyPlainTables(t *testing.T) {
	if s, tbl, ok := fts5Table(`fts5: checksum mismatch for table "page_search"`); !ok || s != "main" || tbl != "page_search" {
		t.Fatal("plain table")
	}
	if _, _, ok := fts5Table(`fts5: checksum mismatch for table "x"; DROP"`); ok {
		t.Fatal("quoted name accepted")
	}
}
