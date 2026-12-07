package drive

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestOnlySQLOutsideQuotesCountsAsStatements(t *testing.T) {
	words := sqlWords("INSERT INTO nodes VALUES('attach','it''s attach.bin',\"vacuum\"); -- attach\n/* load_extension */ [attach]")
	if !slices.Equal(words, []string{"INSERT", "INTO", "nodes", "VALUES"}) {
		t.Fatal(words)
	}
	if !slices.Contains(sqlWords("CREATE TABLE x(a);\nATTACH DATABASE 'f.db' AS f;"), "ATTACH") {
		t.Fatal("attach not seen")
	}
}

func TestNamesDriveRefusesAreMadeValid(t *testing.T) {
	if sanitizedName("a/b\\c\td") != "a_b_c_d" || sanitizedName("..") != "_" || sanitizedName("   ") != "_" ||
		len([]rune(sanitizedName(strings.Repeat("x", 300)))) != 255 {
		t.Fatal("sanitized")
	}
}

func TestWorkerKeysUnderBlobsAreImportableAndOrbitsOwnKeysAreNot(t *testing.T) {
	if !importableKey("blobs/AbCdEfGhIjKlMnOpQr_-09") || !importableKey("Rachel Uploads/report.pdf") {
		t.Fatal("refused")
	}
	for _, key := range []string{"blobs/", "blobs/a/b", "blobs/01a13079-d065-729b-917b-e30d8d9aa51c/ab-cd",
		"blobs/AbCdEfGhIjKlMnOpQr_-09/x", "blobs/AbCdEfGhIjKlMnOpQr_-0", "blobs/AbCdEfGhIjKlMnOpQr_-099",
		"blobs/AbCdEfGhIjKlMnOpQr..09", "blobs/../AbCdEfGhIjKlMnOpQ", "backups/snapshot.zst", "drive/x", ".orbit-probe/x"} {
		if importableKey(key) {
			t.Errorf("%s importable", key)
		}
	}
}

type fakeBucket map[string]uint64

func (b fakeBucket) Size(_ context.Context, key string) (uint64, bool, error) {
	size, ok := b[key]
	return size, ok, nil
}

func (fakeBucket) Config() files.S3Config { return files.S3Config{} }

const testDump = `CREATE TABLE api_keys (verifier TEXT); INSERT INTO api_keys VALUES ('secret');
CREATE TABLE nodes (id, parent_id, kind, name, blob_id, created_at, updated_at, trash_entry_id);
INSERT INTO nodes VALUES ('root', NULL, 'folder', 'root', NULL, '2026-09-01T10:00:00Z', '2026-09-01T10:00:00Z', NULL);
INSERT INTO nodes VALUES ('f1', 'root', 'folder', 'Plans', NULL, '2026-09-01T10:00:00Z', '2026-09-02T10:00:00Z', NULL);
INSERT INTO nodes VALUES ('a', 'f1', 'file', 'a.pdf', 'b1', '2026-09-01T10:00:00Z', '2026-09-02T10:00:00Z', NULL);
INSERT INTO nodes VALUES ('b', 'f1', 'file', 'gone.pdf', 'b2', '2026-09-01T10:00:00Z', '2026-09-02T10:00:00Z', NULL);
INSERT INTO nodes VALUES ('c', 'root', 'file', 'old.txt', 'b3', '2026-09-01T10:00:00Z', '2026-09-02T10:00:00Z', 't1');
INSERT INTO nodes VALUES ('d', 'root', 'folder', 'purged', NULL, '2026-09-01T10:00:00Z', '2026-09-02T10:00:00Z', 't2');
INSERT INTO nodes VALUES ('e', 'd', 'file', 'x', 'b1', '2026-09-01T10:00:00Z', '2026-09-02T10:00:00Z', NULL);
INSERT INTO nodes VALUES ('o', 'nowhere', 'file', 'orphan', 'b1', '2026-09-01T10:00:00Z', '2026-09-02T10:00:00Z', NULL);
CREATE TABLE blobs (id, r2_key, size, content_type, sha256, created_at, deleted_at);
INSERT INTO blobs VALUES ('b1', 'blobs/AbCdEfGhIjKlMnOpQr_-09', 10, 'Application/PDF', 'h', '2026-09-01T10:00:00Z', NULL);
INSERT INTO blobs VALUES ('b2', 'up/gone.pdf', 5, 'application/pdf', NULL, '2026-09-01T10:00:00Z', NULL);
INSERT INTO blobs VALUES ('b3', 'up/old.txt', 3, 'text/plain', NULL, '2026-09-01T10:00:00Z', NULL);
CREATE TABLE trash_entries (id, root_node_id, trashed_at, state);
INSERT INTO trash_entries VALUES ('t1', 'c', '2026-09-03T10:00:00Z', 'active');
INSERT INTO trash_entries VALUES ('t2', 'd', '2026-09-03T10:00:00Z', 'purged');`

func TestTheWellroxImportAddsTheTreeOnceAndReportsWhatItLeftOut(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Drive")
		path := filepath.Join(t.TempDir(), "d1.sql")
		if err := os.WriteFile(path, []byte(testDump), 0o600); err != nil {
			t.Fatal(err)
		}
		bucket := fakeBucket{"blobs/AbCdEfGhIjKlMnOpQr_-09": 12, "up/old.txt": 3}
		now := timestamp.Now()
		dry, err := ImportWellroxCloud(ctx, database, bucket, workspace, path, true, now)
		if err != nil {
			t.Fatal(err)
		}
		if dry.Folders != 1 || dry.Files != 2 || dry.Bytes != 15 || dry.Trashed != 1 || dry.Purged != 2 ||
			dry.Orphans != 1 || len(dry.MissingObjects) != 1 || len(dry.SizeMismatches) != 1 {
			t.Fatalf("%+v", dry)
		}
		var count int64
		database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM drive_nodes").Scan(&count)
		if count != 0 {
			t.Fatal("dry run wrote")
		}
		done, err := ImportWellroxCloud(ctx, database, bucket, workspace, path, false, now)
		if err != nil || done.Files != 2 || !strings.HasPrefix(done.String(), "Done: wellrox-cloud import into /wellrox-cloud/") {
			t.Fatalf("%+v %v", done, err)
		}
		var mime string
		database.Pool().QueryRowContext(ctx, "SELECT mime FROM drive_blobs WHERE r2_key = 'blobs/AbCdEfGhIjKlMnOpQr_-09'").
			Scan(&mime)
		if mime != "application/pdf" {
			t.Fatal(mime)
		}
		again, err := ImportWellroxCloud(ctx, database, bucket, workspace, path, false, now)
		if err != nil || again.Files != 0 || again.AlreadyImported != 3 {
			t.Fatalf("%+v %v", again, err)
		}
	})
}

func TestADumpThatAttachesAFileIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d1.sql")
	os.WriteFile(path, []byte("ATTACH DATABASE '/etc/x' AS x;"), 0o600)
	if _, err := readExport(context.Background(), path); err == nil || !strings.Contains(err.Error(), "ATTACH") {
		t.Fatal(err)
	}
}
