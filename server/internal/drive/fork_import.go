package drive

// fork_import.go (S5b): `orbit drive import-wellrox-cloud` (drive_import.rs): the files of the old wellrox-cloud
// Worker become Drive rows of one workspace, in the folder /wellrox-cloud/. No bytes are copied: the objects stay in
// the same bucket and their keys go into drive_blobs.r2_key as they are.
//
// The input is a `wrangler d1 export` SQL dump of the Worker's D1 database (tables nodes, blobs, trash_entries). It
// is loaded into an in-memory SQLite database. The tree starts at the node root. An item in the Worker's trash comes
// into Orbit's trash with its original date; items whose trash entry was purged are left out. Each object is checked
// with a HEAD request: a missing object is reported and its file left out. A key in Orbit's own areas of the bucket
// (blobs/, backups/, drive/) is refused, because Orbit's cleanup could delete it; the Worker's own keys
// blobs/<22-character id> are the exception.
//
// Each imported node keeps its Worker id in source_ref, so a second run adds only what is new. The whole import is
// one transaction; a dry run makes the same transaction and rolls it back, so its counts and name conflicts are
// exact.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	_ "modernc.org/sqlite"
)

const (
	// sourceRoot is the Worker's top folder.
	sourceRoot = "root"
	// ImportFolder is the folder the import fills, at the top of the workspace's drive.
	ImportFolder = "wellrox-cloud"
)

// orbitPrefixes are the prefixes of the bucket that belong to Orbit: a legacy object there could be deleted by
// Orbit's cleanup.
var orbitPrefixes = []string{"blobs/", "backups/", "drive/", ".orbit-probe/"}

// importableKey is a key outside Orbit's areas, or a Worker key blobs/<id>: 22 URL-safe characters, no folder.
func importableKey(key string) bool {
	if rest, ok := strings.CutPrefix(key, "blobs/"); ok {
		if len(rest) != 22 {
			return false
		}
		for i := 0; i < len(rest); i++ {
			c := rest[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
		return true
	}
	for _, prefix := range orbitPrefixes {
		if strings.HasPrefix(key, prefix) {
			return false
		}
	}
	return true
}

// ImportReport is what an import did (or, in a dry run, would do).
type ImportReport struct {
	DryRun                bool
	Folders, Files, Bytes uint64
	// Trashed is the items that come into Orbit's trash; ExpiredTrash those trashed more than 30 days ago.
	Trashed, ExpiredTrash uint64
	AlreadyImported       uint64
	Purged                uint64
	MissingObjects        []string
	RefusedKeys           []string
	NameConflicts         []string
	Orphans               uint64
	SizeMismatches        []string
}

func (r ImportReport) String() string {
	var out strings.Builder
	title := "Done:"
	if r.DryRun {
		title = "Dry run of the"
	}
	fmt.Fprintf(&out, "%s wellrox-cloud import into /%s/\n", title, ImportFolder)
	fmt.Fprintf(&out, "folders: %d\n", r.Folders)
	fmt.Fprintf(&out, "files: %d (%d bytes)\n", r.Files, r.Bytes)
	fmt.Fprintf(&out, "in the trash: %d (older than 30 days, deleted by Orbit within an hour: %d)\n", r.Trashed,
		r.ExpiredTrash)
	fmt.Fprintf(&out, "already imported: %d\n", r.AlreadyImported)
	fmt.Fprintf(&out, "left out, purged in wellrox-cloud: %d\n", r.Purged)
	fmt.Fprintf(&out, "left out, not below the Drive root or below a left-out item: %d\n", r.Orphans)
	for _, group := range []struct {
		title string
		items []string
	}{{"missing objects", r.MissingObjects}, {"refused keys (in Orbit's own areas of the bucket)", r.RefusedKeys},
		{"name conflicts (renamed)", r.NameConflicts},
		{"size differences (the object's size is kept)", r.SizeMismatches}} {
		fmt.Fprintf(&out, "%s: %d\n", group.title, len(group.items))
		for _, item := range group.items {
			fmt.Fprintf(&out, "  %s\n", item)
		}
	}
	return out.String()
}

type sourceNode struct {
	id                   string
	parentID             *string
	kind                 Kind
	name                 string
	blobID               *string
	createdAt, updatedAt int64
	trashEntryID         *string
}

type sourceBlob struct {
	key         string
	size        int64
	contentType string
	sha256      *string
	createdAt   int64
	deleted     bool
}

type sourceTrash struct {
	rootNodeID string
	trashedAt  int64
	active     bool
}

type export struct {
	nodes []sourceNode
	blobs map[string]sourceBlob
	trash map[string]sourceTrash
}

type plannedBlob struct {
	key       string
	size      int64
	mime      string
	sha256    *string
	createdAt int64
}

// planned is one node to write, parents before children.
type planned struct {
	sourceRef string
	// parentRef nil: the target folder.
	parentRef            *string
	kind                 Kind
	name                 string
	createdAt, updatedAt int64
	trashedAt            *int64
	blob                 *plannedBlob
}

// ObjectSizes is the HEAD of the bucket's objects (files.S3Bucket).
type ObjectSizes interface {
	Size(ctx context.Context, key string) (uint64, bool, error)
	Config() files.S3Config
}

// ImportWellroxCloud imports the export into the workspace's drive; a dry run reports the same without keeping
// anything.
func ImportWellroxCloud(ctx context.Context, database *db.Database, bucket ObjectSizes, workspaceID id.ID,
	exportPath string, dryRun bool, now timestamp.Millis) (ImportReport, error) {
	source, err := readExport(ctx, exportPath)
	if err != nil {
		return ImportReport{}, err
	}
	report := ImportReport{DryRun: dryRun}
	plan, err := planImport(ctx, source, bucket, now, &report)
	if err != nil {
		return ImportReport{}, err
	}
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return ImportReport{}, fmt.Errorf("the Orbit database failed: %w", err)
	}
	defer tx.Rollback()
	if err := writeImport(ctx, tx, workspaceID, plan, now, &report); err != nil {
		return ImportReport{}, fmt.Errorf("the Orbit database failed: %w", err)
	}
	if dryRun {
		return report, tx.Rollback()
	}
	if err := tx.Commit(); err != nil {
		return ImportReport{}, fmt.Errorf("the Orbit database failed: %w", err)
	}
	return report, nil
}

func exportError(format string, args ...any) error {
	return fmt.Errorf("the export is not a wellrox-cloud D1 dump: "+format, args...)
}

// readExport is the dump in an in-memory SQLite database, read into memory.
func readExport(ctx context.Context, path string) (*export, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read the export: %w", err)
	}
	dump := string(raw)
	// The dump runs in a database of its own: it may not reach files or code.
	for _, word := range sqlWords(dump) {
		for _, forbidden := range []string{"attach", "vacuum", "load_extension"} {
			if strings.EqualFold(word, forbidden) {
				return nil, exportError("the dump uses %s, which an export never does", word)
			}
		}
	}
	// Foreign keys are not checked: a node whose parent is gone is reported as an orphan, not a failure. The
	// dump holds the Worker's secrets (API key verifiers): it is never logged.
	source, err := sql.Open("sqlite", "file::memory:?_pragma=foreign_keys(0)")
	if err != nil {
		return nil, err
	}
	defer source.Close()
	source.SetMaxOpenConns(1)
	if _, err := source.ExecContext(ctx, dump); err != nil {
		return nil, exportError("the dump does not run: %v", err)
	}
	for _, table := range []string{"nodes", "blobs", "trash_entries"} {
		var found int64
		if err := source.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?",
			table).Scan(&found); err != nil {
			return nil, err
		}
		if found == 0 {
			return nil, exportError("table %s is missing", table)
		}
	}
	parseTime := func(value string) (int64, error) {
		moment, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return 0, exportError("invalid time %s", value)
		}
		return moment.UnixMilli(), nil
	}
	out := &export{blobs: map[string]sourceBlob{}, trash: map[string]sourceTrash{}}
	rows, err := source.QueryContext(ctx, "SELECT id, parent_id, kind, name, blob_id, created_at, updated_at, "+
		"trash_entry_id FROM nodes ORDER BY id")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var node sourceNode
		var kind, created, updated string
		if err := rows.Scan(&node.id, &node.parentID, &kind, &node.name, &node.blobID, &created, &updated,
			&node.trashEntryID); err != nil {
			rows.Close()
			return nil, err
		}
		switch kind {
		case "folder":
			node.kind = Folder
		case "file":
			node.kind = File
		default:
			rows.Close()
			return nil, exportError("unknown node kind %s", kind)
		}
		if node.createdAt, err = parseTime(created); err == nil {
			node.updatedAt, err = parseTime(updated)
		}
		if err != nil {
			rows.Close()
			return nil, err
		}
		out.nodes = append(out.nodes, node)
	}
	rows.Close()
	rows, err = source.QueryContext(ctx, "SELECT id, r2_key, size, content_type, sha256, created_at, deleted_at FROM blobs")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var blob sourceBlob
		var blobID, created string
		var deletedAt *string
		if err := rows.Scan(&blobID, &blob.key, &blob.size, &blob.contentType, &blob.sha256, &created,
			&deletedAt); err != nil {
			rows.Close()
			return nil, err
		}
		if blob.createdAt, err = parseTime(created); err != nil {
			rows.Close()
			return nil, err
		}
		blob.deleted = deletedAt != nil
		out.blobs[blobID] = blob
	}
	rows.Close()
	rows, err = source.QueryContext(ctx, "SELECT id, root_node_id, trashed_at, state FROM trash_entries")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var entry sourceTrash
		var entryID, trashed, state string
		if err := rows.Scan(&entryID, &entry.rootNodeID, &trashed, &state); err != nil {
			rows.Close()
			return nil, err
		}
		if entry.trashedAt, err = parseTime(trashed); err != nil {
			rows.Close()
			return nil, err
		}
		entry.active = state == "active"
		out.trash[entryID] = entry
	}
	rows.Close()
	found := false
	for _, node := range out.nodes {
		found = found || node.id == sourceRoot
	}
	if !found {
		return nil, exportError("the node `root` is missing")
	}
	return out, nil
}

// sqlWords is the words of SQL outside string literals, quoted names and comments ('…', "…", `…`, […], --, /* */),
// so data such as a file named attach.txt is never mistaken for a statement.
func sqlWords(text string) []string {
	var words []string
	for index := 0; index < len(text); {
		b := text[index]
		closing := byte(0)
		switch b {
		case '\'', '"', '`':
			closing = b
		case '[':
			closing = ']'
		}
		switch {
		case closing != 0:
			index++
			for index < len(text) {
				if text[index] == closing {
					// A doubled quote is a quote inside the literal.
					if closing != ']' && index+1 < len(text) && text[index+1] == closing {
						index += 2
						continue
					}
					break
				}
				index++
			}
			index++
		case strings.HasPrefix(text[index:], "--"):
			if end := strings.IndexByte(text[index:], '\n'); end >= 0 {
				index += end
			} else {
				index = len(text)
			}
		case strings.HasPrefix(text[index:], "/*"):
			if end := strings.Index(text[index+2:], "*/"); end >= 0 {
				index += end + 4
			} else {
				index = len(text)
			}
		case b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_':
			start := index
			for index < len(text) {
				c := text[index]
				if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
					break
				}
				index++
			}
			words = append(words, text[start:index])
		default:
			index++
		}
	}
	return words
}

// planImport is the nodes to write, parents first, after the trash and the bucket were checked.
func planImport(ctx context.Context, source *export, bucket ObjectSizes, now timestamp.Millis,
	report *ImportReport) ([]planned, error) {
	prefix := strings.Trim(bucket.Config().Prefix, "/")
	children := map[string][]sourceNode{}
	for _, node := range source.nodes {
		if node.parentID != nil {
			children[*node.parentID] = append(children[*node.parentID], node)
		}
	}
	var countBelow func(string) uint64
	countBelow = func(nodeID string) uint64 {
		var count uint64
		for _, child := range children[nodeID] {
			count += 1 + countBelow(child.id)
		}
		return count
	}
	reached := map[string]bool{sourceRoot: true}
	var markBelow func(string)
	markBelow = func(nodeID string) {
		for _, child := range children[nodeID] {
			if !reached[child.id] {
				reached[child.id] = true
				markBelow(child.id)
			}
		}
	}
	var plan []planned
	queue := []string{sourceRoot}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, node := range children[parent] {
			if reached[node.id] {
				continue
			}
			reached[node.id] = true
			var trashedAt *int64
			if node.trashEntryID != nil {
				entry, ok := source.trash[*node.trashEntryID]
				if !ok || !entry.active {
					// Purged (or being purged) in wellrox-cloud: its objects are gone or going.
					report.Purged += 1 + countBelow(node.id)
					markBelow(node.id)
					continue
				}
				if entry.rootNodeID == node.id {
					at := entry.trashedAt
					trashedAt = &at
				}
			}
			var blob *plannedBlob
			if node.kind == File {
				checked, err := checkBlob(ctx, source, bucket, prefix, node, report)
				if err != nil {
					return nil, err
				}
				if checked == nil {
					continue
				}
				blob = checked
			}
			name, err := ValidName(node.name)
			if err != nil {
				name = sanitizedName(node.name)
				report.NameConflicts = append(report.NameConflicts, node.name+" -> "+name+" (not a valid name)")
			}
			if trashedAt != nil {
				report.Trashed++
				if *trashedAt < int64(now)-TrashRetentionMillis {
					report.ExpiredTrash++
				}
			}
			var parentRef *string
			if parent != sourceRoot {
				value := parent
				parentRef = &value
			}
			plan = append(plan, planned{sourceRef: node.id, parentRef: parentRef, kind: node.kind, name: name,
				createdAt: node.createdAt, updatedAt: node.updatedAt, trashedAt: trashedAt, blob: blob})
			if node.kind == Folder {
				queue = append(queue, node.id)
			}
		}
	}
	for _, node := range source.nodes {
		if !reached[node.id] {
			report.Orphans++
		}
	}
	return plan, nil
}

// checkBlob is the object of a file when it can be imported; nil (and a note in the report) otherwise.
func checkBlob(ctx context.Context, source *export, bucket ObjectSizes, prefix string, node sourceNode,
	report *ImportReport) (*plannedBlob, error) {
	var blob sourceBlob
	found := false
	if node.blobID != nil {
		blob, found = source.blobs[*node.blobID]
	}
	if !found {
		report.MissingObjects = append(report.MissingObjects, "(no blob) for "+node.name)
		return nil, nil
	}
	if blob.deleted {
		report.MissingObjects = append(report.MissingObjects, blob.key+" (deleted in wellrox-cloud)")
		return nil, nil
	}
	// Drive keys are relative to the bucket's prefix; the Worker's are from the bucket root.
	key := blob.key
	if prefix != "" {
		rest, ok := strings.CutPrefix(blob.key, prefix+"/")
		if !ok {
			report.RefusedKeys = append(report.RefusedKeys, blob.key+" (outside the bucket prefix "+prefix+"/)")
			return nil, nil
		}
		key = rest
	}
	if !importableKey(key) {
		report.RefusedKeys = append(report.RefusedKeys, blob.key)
		return nil, nil
	}
	size, exists, err := bucket.Size(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("object storage failed: %w", err)
	}
	if !exists {
		report.MissingObjects = append(report.MissingObjects, blob.key)
		return nil, nil
	}
	objectSize := int64(min(size, 1<<63-1))
	if objectSize != blob.size {
		report.SizeMismatches = append(report.SizeMismatches, fmt.Sprintf("%s: export %d bytes, bucket %d bytes",
			blob.key, blob.size, objectSize))
	}
	mime := strings.ToLower(strings.TrimSpace(blob.contentType))
	if !strings.Contains(mime, "/") || len(mime) > 255 {
		mime = "application/octet-stream"
	}
	return &plannedBlob{key: key, size: objectSize, mime: mime, sha256: blob.sha256, createdAt: blob.createdAt}, nil
}

// sanitizedName is a Drive name from a name Drive does not take: /, \ and control characters become _, at most 255
// characters, never empty, . or ..
func sanitizedName(name string) string {
	var cleaned []rune
	for _, c := range strings.TrimFunc(name, unicode.IsSpace) {
		if len(cleaned) == 255 {
			break
		}
		if c == '/' || c == '\\' || unicode.IsControl(c) {
			c = '_'
		}
		cleaned = append(cleaned, c)
	}
	switch text := string(cleaned); text {
	case "", ".", "..":
		return "_"
	default:
		return text
	}
}

func writeImport(ctx context.Context, tx *sql.Tx, workspaceID id.ID, plan []planned, now timestamp.Millis,
	report *ImportReport) error {
	var exists string
	err := tx.QueryRowContext(ctx, "SELECT id FROM workspaces WHERE id = $1 AND deleted_at IS NULL", workspaceID).
		Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	// Nodes of earlier runs, by their Worker id.
	imported := map[string]id.ID{}
	rows, err := tx.QueryContext(ctx, "SELECT id, source_ref FROM drive_nodes WHERE workspace_id = $1 "+
		"AND source_kind = 'wellrox_cloud' AND source_ref IS NOT NULL", workspaceID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var nodeID id.ID
		var ref string
		if err := rows.Scan(&nodeID, &ref); err != nil {
			rows.Close()
			return err
		}
		imported[ref] = nodeID
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	target, ok := imported[sourceRoot]
	if !ok {
		name, err := FreeName(ctx, tx, workspaceID, nil, ImportFolder)
		if err != nil {
			return err
		}
		if name != ImportFolder {
			report.NameConflicts = append(report.NameConflicts, "/"+ImportFolder+" -> "+name)
		}
		target = id.New()
		if err := insertImported(ctx, tx, workspaceID, target, nil, Folder, name, nil, nil, sourceRoot, int64(now),
			int64(now), nil); err != nil {
			return err
		}
	}
	for _, node := range plan {
		if _, done := imported[node.sourceRef]; done {
			report.AlreadyImported++
			continue
		}
		parent := target
		if node.parentRef != nil {
			found, ok := imported[*node.parentRef]
			if !ok {
				// The parent was left out on this run (it is checked before its children).
				report.Orphans++
				continue
			}
			parent = found
		}
		// A trashed item does not take a name among the live items of its folder.
		name := node.name
		if node.trashedAt == nil {
			if name, err = FreeName(ctx, tx, workspaceID, &parent, node.name); err != nil {
				return err
			}
		}
		if name != node.name {
			report.NameConflicts = append(report.NameConflicts, node.name+" -> "+name)
		}
		var blobID *id.ID
		if node.blob != nil {
			var taken string
			err := tx.QueryRowContext(ctx, "SELECT id FROM drive_blobs WHERE r2_key = $1", node.blob.key).Scan(&taken)
			if err == nil {
				// Another Drive file (or a deletion in progress) uses this object.
				report.RefusedKeys = append(report.RefusedKeys, node.blob.key+" (already used by Drive)")
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			newBlob := id.New()
			if _, err := tx.ExecContext(ctx, "INSERT INTO drive_blobs (id, workspace_id, r2_key, size, mime, "+
				"content_hash, status, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, 'ready', $7, $8)",
				newBlob, workspaceID, node.blob.key, node.blob.size, node.blob.mime, node.blob.sha256,
				node.blob.createdAt, int64(now)); err != nil {
				return err
			}
			report.Files++
			report.Bytes += uint64(max(node.blob.size, 0))
			blobID = &newBlob
		}
		if node.kind == Folder {
			report.Folders++
		}
		nodeID := id.New()
		if err := insertImported(ctx, tx, workspaceID, nodeID, &parent, node.kind, name, blobID, node.blob,
			node.sourceRef, node.createdAt, node.updatedAt, node.trashedAt); err != nil {
			return err
		}
		imported[node.sourceRef] = nodeID
	}
	return nil
}

func insertImported(ctx context.Context, tx *sql.Tx, workspaceID, nodeID id.ID, parentID *id.ID, kind Kind,
	name string, blobID *id.ID, blob *plannedBlob, sourceRef string, createdAt, updatedAt int64,
	trashedAt *int64) error {
	var size *int64
	var mime *string
	if blob != nil {
		size, mime = &blob.size, &blob.mime
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO drive_nodes (id, workspace_id, parent_id, kind, name, name_lower, "+
		"blob_id, size, mime, created_at, updated_at, trashed_at, source_kind, source_ref, source_created_at, "+
		"source_modified_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'wellrox_cloud', $13, $10, $11)",
		nodeID, workspaceID, parentID, string(kind), name, strings.ToLower(name), blobID, size, mime, createdAt,
		updatedAt, trashedAt, sourceRef)
	return err
}
