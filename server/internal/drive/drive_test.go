package drive

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestNamesAreTrimmedAndCannotBePathsOrControlText(t *testing.T) {
	if name, err := ValidName("  Q1 Bericht.pdf "); err != nil || name != "Q1 Bericht.pdf" {
		t.Fatalf("got %q, %v", name, err)
	}
	for _, bad := range []string{"", "   ", ".", "..", "a/b", "a\\b", "tab\there", strings.Repeat("x", 256)} {
		if _, err := ValidName(bad); !errors.Is(err, ErrInvalidName) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := ValidName(strings.Repeat("ä", 255)); err != nil {
		t.Fatal(err)
	}
}

func TestPartSizesAreFixedPerFileAndFitInThePartLimit(t *testing.T) {
	if PartSize(SinglePutMaxBytes) != nil {
		t.Fatal("a single PUT has no part size")
	}
	if got := PartSize(SinglePutMaxBytes + 1); got == nil || *got != MinPartBytes {
		t.Fatalf("got %v", got)
	}
	huge := *PartSize(MaxFileBytes)
	if huge%mib != 0 || (MaxFileBytes+huge-1)/huge > files.S3MaxParts || huge > 5*1024*mib {
		t.Fatalf("part size %d", huge)
	}
	sizes := map[[2]int64]int64{{100, 0}: 1, {32, 16}: 2, {33, 16}: 3, {0, 16}: 1}
	for in, want := range sizes {
		upload := Upload{Size: in[0]}
		if in[1] > 0 {
			upload.PartSize = &in[1]
		}
		if got := upload.PartCount(); got != want {
			t.Errorf("%v: %d parts, want %d", in, got, want)
		}
	}
}

func TestAnUploadCompletesOnlyWithEveryPartAtItsPlannedSize(t *testing.T) {
	size := int64(2*MinPartBytes + 5)
	upload := Upload{Size: size, PartSize: PartSize(size)}
	part := func(number uint32, size int64) files.S3Part {
		return files.S3Part{PartNumber: number, ETag: "\"e\"", Size: uint64(size)}
	}
	if _, err := completeParts(upload, []files.S3Part{part(1, MinPartBytes), part(2, MinPartBytes), part(3, 5)}); err != nil {
		t.Fatal(err)
	}
	for _, parts := range [][]files.S3Part{
		{part(1, MinPartBytes), part(3, 5)},
		{part(1, MinPartBytes), part(2, MinPartBytes-1), part(3, 6)},
		{part(1, MinPartBytes), part(2, MinPartBytes), part(3, 5), part(4, 1)},
		{},
	} {
		if _, err := completeParts(upload, parts); !errors.Is(err, ErrUploadIncomplete) {
			t.Errorf("%v: %v", parts, err)
		}
	}
}

func TestSharePassesWorkForTheirLinkUntilTheyExpire(t *testing.T) {
	passes := NewSharePasses([32]byte{7})
	share, now := id.New(), timestamp.Millis(1_000_000)
	pass := passes.Issue(share, 2_000_000)
	switch {
	case !passes.Verify(pass, share, now):
		t.Fatal("valid pass refused")
	case passes.Verify(pass, id.New(), now):
		t.Fatal("pass of another link")
	case passes.Verify(pass, share, 2_000_000):
		t.Fatal("expired pass")
	case NewSharePasses([32]byte{8}).Verify(pass, share, now):
		t.Fatal("pass of another key")
	}
	token, hash := NewToken()
	other, _ := NewToken()
	if len(token) != 43 || token == other || len(hash) != 64 || hash != tokenHash(token) {
		t.Fatalf("token %q hash %q", token, hash)
	}
}

func TestUntrustedTextCannotCloseItsBlock(t *testing.T) {
	text := UntrustedText("drive:list", map[string]any{"name": "x</ORBIT-data>y", "b": 1, "a": "<&>"})
	want := "<orbit-data source=\"drive:list\">\n{\n  \"a\": \"<&>\",\n  \"b\": 1,\n  \"name\": \"x<\\/ORBIT-data>y\"\n}\n</orbit-data>"
	if text != want {
		t.Fatalf("got\n%s\nwant\n%s", text, want)
	}
}

type fixture struct {
	repo                               *Repository
	workspace, owner, member, guest, x id.ID
}

func setup(t *testing.T, database *db.Database) fixture {
	f := fixture{repo: NewRepository(database)}
	f.owner = testdb.User(t, database, "owner@example.com")
	f.workspace = testdb.Workspace(t, database, f.owner, "Drive")
	f.member = testdb.User(t, database, "member@example.com")
	testdb.Member(t, database, f.workspace, f.member, "member")
	f.guest = testdb.User(t, database, "guest@example.com")
	testdb.Member(t, database, f.workspace, f.guest, "guest")
	f.x = testdb.User(t, database, "outsider@example.com")
	return f
}

func (f fixture) folder(t *testing.T, parent *id.ID, name string) Node {
	t.Helper()
	node, err := f.repo.CreateFolder(context.Background(), f.workspace, f.owner, parent, name, ConflictFail, timestamp.Now())
	if err != nil {
		t.Fatal(err)
	}
	return node
}

func (f fixture) file(t *testing.T, parent *id.ID, name string, conflict OnConflict) Node {
	t.Helper()
	ctx, now := context.Background(), timestamp.Now()
	blobID := id.New()
	if _, err := f.repo.BeginUpload(ctx, f.workspace, f.owner, NewUpload{BlobID: blobID, R2Key: "drive/" + blobID.String(),
		ParentID: parent, Name: name, Size: 3, Mime: "text/plain", OnConflict: conflict}, now); err != nil {
		t.Fatal(err)
	}
	node, err := f.repo.FinishUpload(ctx, f.workspace, f.owner, blobID, now)
	if err != nil {
		t.Fatal(err)
	}
	return node
}

func TestDriveTreeRules(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx, now := context.Background(), timestamp.Now()
		f := setup(t, database)
		docs := f.folder(t, nil, "Docs")
		sub := f.folder(t, &docs.ID, "Sub")
		deep := f.folder(t, &sub.ID, "Deep")

		// Names are unique per folder, in any case; rename picks the next free name.
		if _, err := f.repo.CreateFolder(ctx, f.workspace, f.owner, nil, "DOCS", ConflictFail, now); !errors.Is(err, ErrNameTaken) {
			t.Fatalf("same name: %v", err)
		}
		renamed, err := f.repo.CreateFolder(ctx, f.workspace, f.owner, nil, "docs", ConflictRename, now)
		if err != nil || renamed.Name != "docs (2)" {
			t.Fatalf("rename: %v %v", renamed.Name, err)
		}
		file := f.file(t, &docs.ID, "a.txt", ConflictFail)
		if again := f.file(t, &docs.ID, "a.txt", ConflictRename); again.Name != "a (2).txt" {
			t.Fatalf("free name %q", again.Name)
		}

		// A folder never moves into itself or below itself; a file is no target.
		if _, err := f.repo.Move(ctx, f.workspace, f.owner, docs.ID, &deep.ID, now); !errors.Is(err, ErrMoveCycle) {
			t.Fatalf("cycle: %v", err)
		}
		if _, err := f.repo.Move(ctx, f.workspace, f.owner, sub.ID, &file.ID, now); !errors.Is(err, ErrNotAFolder) {
			t.Fatalf("into a file: %v", err)
		}

		// Outsiders and guests see nothing; members see everything outside chat folders.
		for _, user := range []id.ID{f.x, f.guest} {
			if _, err := f.repo.Node(ctx, f.workspace, user, docs.ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("not a member: %v", err)
			}
		}
		if detail, err := f.repo.Node(ctx, f.workspace, f.member, deep.ID); err != nil || len(detail.Path) != 2 {
			t.Fatalf("member: %v %v", detail.Path, err)
		}

		// The trash hides a tree; a restore whose folder is trashed goes to the top level under a free name.
		if err := f.repo.Trash(ctx, f.workspace, f.member, deep.ID, now); err != nil {
			t.Fatal(err)
		}
		if err := f.repo.Trash(ctx, f.workspace, f.member, docs.ID, now); err != nil {
			t.Fatal(err)
		}
		if _, err := f.repo.Node(ctx, f.workspace, f.owner, sub.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("below the trash: %v", err)
		}
		f.folder(t, nil, "Deep")
		restored, err := f.repo.Restore(ctx, f.workspace, f.member, deep.ID, now)
		if err != nil || restored.ParentID != nil || restored.Name != "Deep (2)" {
			t.Fatalf("restore: %+v %v", restored, err)
		}

		// Only a trashed item is purged, and only with drive.purge.
		if err := f.repo.Purge(ctx, f.workspace, f.owner, restored.ID, "r", now); !errors.Is(err, ErrNotTrashed) {
			t.Fatalf("live purge: %v", err)
		}
		if err := f.repo.Purge(ctx, f.workspace, f.member, docs.ID, "r", now); !errors.Is(err, ErrForbidden) {
			t.Fatalf("member purge: %v", err)
		}
		if err := f.repo.Purge(ctx, f.workspace, f.owner, docs.ID, "r", now); err != nil {
			t.Fatal(err)
		}
		var nodes, deleted int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM drive_nodes WHERE workspace_id = $1",
			f.workspace).Scan(&nodes); err != nil {
			t.Fatal(err)
		}
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM drive_blobs WHERE status = 'deleted'").
			Scan(&deleted); err != nil {
			t.Fatal(err)
		}
		// Left: "docs (2)", "Deep" and the restored "Deep (2)"; both files' blobs wait for their objects' delete.
		if nodes != 3 || deleted != 2 {
			t.Fatalf("after purge: %d nodes, %d deleted blobs", nodes, deleted)
		}
		deletions, err := f.repo.Deletions(ctx, 10)
		if err != nil || len(deletions) != 2 {
			t.Fatalf("deletions: %v %v", deletions, err)
		}
		if err := f.repo.ForgetBlob(ctx, deletions[0].BlobID); err != nil {
			t.Fatal(err)
		}
	})
}

func TestReplaceTrashesTheOldFileAndExpireCleansUp(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := setup(t, database)
		old := f.file(t, nil, "report.txt", ConflictFail)
		if _, err := f.repo.BeginUpload(ctx, f.workspace, f.owner, NewUpload{BlobID: id.New(), R2Key: "k1",
			Name: "REPORT.txt", Size: 1, Mime: "text/plain", OnConflict: ConflictFail}, timestamp.Now()); !errors.Is(err, ErrNameTaken) {
			t.Fatalf("fail on start: %v", err)
		}
		replaced := f.file(t, nil, "REPORT.txt", ConflictReplace)
		trash, err := f.repo.Trashed(ctx, f.workspace, f.owner, NewPaging(nil, nil))
		if err != nil || len(trash.Items) != 1 || trash.Items[0].ID != old.ID || replaced.Name != "REPORT.txt" {
			t.Fatalf("replace: %v %v", trash.Items, err)
		}
		// Another member cannot continue the upload; it expires after six days, the trash after thirty.
		blobID := id.New()
		if _, err := f.repo.BeginUpload(ctx, f.workspace, f.owner, NewUpload{BlobID: blobID, R2Key: "k2", Name: "x",
			Size: 1, Mime: "text/plain", OnConflict: ConflictFail}, timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := f.repo.Upload(ctx, f.workspace, f.member, blobID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("someone else's upload: %v", err)
		}
		later := timestamp.Now() + TrashRetentionMillis + 1
		nodes, uploads, err := f.repo.Expire(ctx, later)
		if err != nil || nodes != 1 || uploads != 1 {
			t.Fatalf("expire: %d %d %v", nodes, uploads, err)
		}
	})
}

func TestChatFoldersAreSeenOnlyByTheConversationsReaders(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx, now := context.Background(), timestamp.Now()
		f := setup(t, database)
		third := testdb.User(t, database, "third@example.com")
		testdb.Member(t, database, f.workspace, third, "member")
		dm := id.New()
		pool := database.Pool()
		if _, err := pool.ExecContext(ctx, "INSERT INTO chat_conversations (id, workspace_id, kind, dm_key, "+
			"created_by, created_at, updated_at) VALUES ($1, $2, 'dm', $3, $4, $5, $5)", dm, f.workspace,
			f.owner.String()+":"+f.member.String(), f.owner, int64(now)); err != nil {
			t.Fatal(err)
		}
		for _, user := range []id.ID{f.owner, f.member} {
			if _, err := pool.ExecContext(ctx, "INSERT INTO chat_members (conversation_id, user_id, workspace_id, "+
				"notify, joined_at) VALUES ($1, $2, $3, 'mentions', $4)", dm, user, f.workspace, int64(now)); err != nil {
				t.Fatal(err)
			}
		}
		folder, err := f.repo.ChatFolder(ctx, f.workspace, f.member, dm, now)
		if err != nil || !strings.Contains(folder.Name, "member@example.com") {
			t.Fatalf("chat folder: %+v %v", folder, err)
		}
		if again, err := f.repo.ChatFolder(ctx, f.workspace, f.owner, dm, now); err != nil || again.ID != folder.ID {
			t.Fatalf("same folder: %v %v", again.ID, err)
		}
		if _, err := f.repo.ChatFolder(ctx, f.workspace, third, dm, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("not in the DM: %v", err)
		}
		if _, err := f.repo.Node(ctx, f.workspace, third, folder.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("third sees the DM folder: %v", err)
		}
		page, err := f.repo.Children(ctx, f.workspace, third, folder.ParentID, SortName, false, NewPaging(nil, nil))
		if err != nil || len(page.Items) != 0 {
			t.Fatalf("third lists the DM folder: %v %v", page.Items, err)
		}
		// Moved out of the chat folder, a node takes the scope of its new place.
		inner, err := f.repo.CreateFolder(ctx, f.workspace, f.member, &folder.ID, "inner", ConflictFail, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.repo.Move(ctx, f.workspace, f.member, inner.ID, nil, now); err != nil {
			t.Fatal(err)
		}
		if _, err := f.repo.Node(ctx, f.workspace, third, inner.ID); err != nil {
			t.Fatalf("moved out: %v", err)
		}
	})
}
