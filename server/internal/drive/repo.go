package drive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/coollabsio/orbit/server/internal/apitokens"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
	"github.com/coollabsio/orbit/server/internal/previews"
)

// Repository is DriveRepository: the tree, trash, search, uploads and chat folders.
type Repository struct{ db *db.Database }

func NewRepository(database *db.Database) *Repository { return &Repository{db: database} }

func (r *Repository) Database() *db.Database { return r.db }

// RequireActor is the caller as a member of the workspace; ErrNotFound for everybody else.
func RequireActor(ctx context.Context, q db.Querier, workspaceID, userID id.ID) (*policy.Actor, error) {
	actor, err := access.Actor(ctx, q, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	if actor == nil {
		return nil, ErrNotFound
	}
	return actor, nil
}

// RequireMember checks that the caller is a member of the workspace.
func (r *Repository) RequireMember(ctx context.Context, workspaceID, userID id.ID) error {
	_, err := RequireActor(ctx, r.db.Pool(), workspaceID, userID)
	return err
}

// Children is the live items of a folder (nil: the top level): folders first, then by sort.
func (r *Repository) Children(ctx context.Context, workspaceID, userID id.ID, parentID *id.ID, sort Sort,
	desc bool, paging Paging) (NodePage, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return NodePage{}, err
	}
	if err := liveFolder(ctx, q, workspaceID, parentID, &userID); err != nil {
		return NodePage{}, err
	}
	return ListChildren(ctx, q, workspaceID, parentID, sort, desc, paging, Visible{Member: &userID})
}

// Node is a live node and the folders above it.
func (r *Repository) Node(ctx context.Context, workspaceID, userID, nodeID id.ID) (NodeDetail, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return NodeDetail{}, err
	}
	chain, err := LiveChain(ctx, q, workspaceID, nodeID, &userID)
	if err != nil {
		return NodeDetail{}, err
	}
	node, err := LoadNode(ctx, q, workspaceID, nodeID)
	if err != nil {
		return NodeDetail{}, err
	}
	path := make([]Crumb, 0, len(chain)-1)
	for _, link := range chain[:len(chain)-1] {
		path = append(path, Crumb{ID: link.ID, Name: link.Name})
	}
	return NodeDetail{Node: node, Path: path}, nil
}

func (r *Repository) CreateFolder(ctx context.Context, workspaceID, userID id.ID, parentID *id.ID, name string,
	onConflict OnConflict, now timestamp.Millis) (Node, error) {
	name, err := ValidName(name)
	if err != nil {
		return Node{}, err
	}
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Node{}, err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return Node{}, err
	}
	if err := liveFolder(ctx, tx, workspaceID, parentID, &userID); err != nil {
		return Node{}, err
	}
	if onConflict == ConflictRename {
		if name, err = FreeName(ctx, tx, workspaceID, parentID, name); err != nil {
			return Node{}, err
		}
	} else {
		_, _, found, err := Sibling(ctx, tx, workspaceID, parentID, name, nil)
		if err != nil {
			return Node{}, err
		}
		if found {
			return Node{}, ErrNameTaken
		}
	}
	nodeID := id.New()
	if err := insertNode(ctx, tx, newNode{id: nodeID, workspaceID: workspaceID, parentID: parentID, kind: Folder,
		name: name, userID: userID}, now); err != nil {
		return Node{}, err
	}
	return commitNode(ctx, tx, workspaceID, nodeID)
}

func commitNode(ctx context.Context, tx *sql.Tx, workspaceID, nodeID id.ID) (Node, error) {
	node, err := LoadNode(ctx, tx, workspaceID, nodeID)
	if err != nil {
		return Node{}, err
	}
	return node, tx.Commit()
}

func (r *Repository) Rename(ctx context.Context, workspaceID, userID, nodeID id.ID, name string,
	now timestamp.Millis) (Node, error) {
	name, err := ValidName(name)
	if err != nil {
		return Node{}, err
	}
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Node{}, err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return Node{}, err
	}
	chain, err := LiveChain(ctx, tx, workspaceID, nodeID, &userID)
	if err != nil {
		return Node{}, err
	}
	var parentID *id.ID
	if len(chain) >= 2 {
		parentID = &chain[len(chain)-2].ID
	}
	_, _, found, err := Sibling(ctx, tx, workspaceID, parentID, name, &nodeID)
	if err != nil {
		return Node{}, err
	}
	if found {
		return Node{}, ErrNameTaken
	}
	if _, err := tx.ExecContext(ctx, "UPDATE drive_nodes SET name = $1, name_lower = $2, updated_by = $3, "+
		"updated_at = $4 WHERE id = $5", name, lower(name), userID, int64(now), nodeID); err != nil {
		return Node{}, err
	}
	return commitNode(ctx, tx, workspaceID, nodeID)
}

// Move moves a live node into a live folder (nil: the top level).
func (r *Repository) Move(ctx context.Context, workspaceID, userID, nodeID id.ID, parentID *id.ID,
	now timestamp.Millis) (Node, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Node{}, err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return Node{}, err
	}
	chain, err := LiveChain(ctx, tx, workspaceID, nodeID, &userID)
	if err != nil {
		return Node{}, err
	}
	node := chain[len(chain)-1]
	if parentID != nil {
		target, err := LiveChain(ctx, tx, workspaceID, *parentID, &userID)
		if err != nil {
			return Node{}, err
		}
		for _, link := range target {
			if link.ID == nodeID {
				return Node{}, ErrMoveCycle
			}
		}
		if target[len(target)-1].Kind != Folder {
			return Node{}, ErrNotAFolder
		}
	}
	_, _, found, err := Sibling(ctx, tx, workspaceID, parentID, node.Name, &nodeID)
	if err != nil {
		return Node{}, err
	}
	if found {
		return Node{}, ErrNameTaken
	}
	if _, err := tx.ExecContext(ctx, "UPDATE drive_nodes SET parent_id = $1, updated_by = $2, updated_at = $3 "+
		"WHERE id = $4", parentID, userID, int64(now), nodeID); err != nil {
		return Node{}, err
	}
	if err := rescope(ctx, tx, nodeID); err != nil {
		return Node{}, err
	}
	return commitNode(ctx, tx, workspaceID, nodeID)
}

// Trash moves a live node, with everything in it, to the trash.
func (r *Repository) Trash(ctx context.Context, workspaceID, userID, nodeID id.ID, now timestamp.Millis) error {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return err
	}
	if _, err := LiveChain(ctx, tx, workspaceID, nodeID, &userID); err != nil {
		return err
	}
	if err := trashNode(ctx, tx, nodeID, userID, now); err != nil {
		return err
	}
	return tx.Commit()
}

// Restore brings a trashed item back, with everything in it, into its folder; to the top level when that folder
// is gone or in the trash. A used name gets the next free one.
func (r *Repository) Restore(ctx context.Context, workspaceID, userID, nodeID id.ID, now timestamp.Millis) (Node, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Node{}, err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return Node{}, err
	}
	links, err := Chain(ctx, tx, workspaceID, nodeID, &userID)
	if err != nil {
		return Node{}, err
	}
	if len(links) == 0 || !links[len(links)-1].Trashed {
		return Node{}, ErrNotFound
	}
	node, above := links[len(links)-1], links[:len(links)-1]
	var parentID *id.ID
	if len(above) > 0 {
		parentID = &above[len(above)-1].ID
	}
	for _, link := range above {
		if link.Trashed {
			parentID = nil
		}
	}
	name, err := FreeName(ctx, tx, workspaceID, parentID, node.Name)
	if err != nil {
		return Node{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE drive_nodes SET trashed_at = NULL, trashed_by = NULL, parent_id = $1, "+
		"name = $2, name_lower = $3, updated_by = $4, updated_at = $5 WHERE id = $6",
		parentID, name, lower(name), userID, int64(now), nodeID); err != nil {
		return Node{}, err
	}
	if err := rescope(ctx, tx, nodeID); err != nil {
		return Node{}, err
	}
	return commitNode(ctx, tx, workspaceID, nodeID)
}

// Trashed is the items that were trashed, newest first.
func (r *Repository) Trashed(ctx context.Context, workspaceID, userID id.ID, paging Paging) (NodePage, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return NodePage{}, err
	}
	b := db.NewSqlBuilder("SELECT " + nodeColumns + " FROM " + nodeFrom + " WHERE drive_nodes.workspace_id = ")
	b.PushBind(workspaceID)
	pushVisible(b, "drive_nodes", userID)
	b.Push(" AND drive_nodes.trashed_at IS NOT NULL ORDER BY drive_nodes.trashed_at DESC, drive_nodes.id DESC")
	return nodePage(ctx, q, b, paging)
}

// Purge deletes a trashed item and everything in it forever. Its objects are deleted from the bucket afterwards.
func (r *Repository) Purge(ctx context.Context, workspaceID, userID, nodeID id.ID, requestID string,
	now timestamp.Millis) error {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, err := RequireActor(ctx, tx, workspaceID, userID)
	if err != nil {
		return err
	}
	var name string
	var trashedAt sql.NullInt64
	err = tx.QueryRowContext(ctx, "SELECT name, trashed_at FROM drive_nodes WHERE id = $1 AND workspace_id = $2",
		nodeID, workspaceID).Scan(&name, &trashedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !actor.Can(policy.DrivePurge) {
		return ErrForbidden
	}
	if !trashedAt.Valid {
		return ErrNotTrashed
	}
	deleted, err := purgeTrees(ctx, tx, func(b *db.SqlBuilder) {
		b.Push("SELECT id, blob_id FROM drive_nodes WHERE id = ").PushBind(nodeID)
	}, now)
	if err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &userID, Action: "drive.purged",
		Outcome: audit.Success, ResourceType: "drive_node", ResourceID: &nodeID, RequestID: requestID,
		Metadata: map[string]any{"name": name, "nodes": deleted}, Now: now}); err != nil {
		return err
	}
	return tx.Commit()
}

// EmptyTrash deletes everything in the trash forever. It returns the number of deleted nodes.
func (r *Repository) EmptyTrash(ctx context.Context, workspaceID, userID id.ID, requestID string,
	now timestamp.Millis) (uint64, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	actor, err := RequireActor(ctx, tx, workspaceID, userID)
	if err != nil {
		return 0, err
	}
	if !actor.Can(policy.DrivePurge) {
		return 0, ErrForbidden
	}
	deleted, err := purgeTrees(ctx, tx, func(b *db.SqlBuilder) {
		b.Push("SELECT id, blob_id FROM drive_nodes WHERE trashed_at IS NOT NULL AND workspace_id = ").PushBind(workspaceID)
	}, now)
	if err != nil {
		return 0, err
	}
	if deleted > 0 {
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &userID, Action: "drive.trash_emptied",
			Outcome: audit.Success, ResourceType: "workspace", ResourceID: &workspaceID, RequestID: requestID,
			Metadata: map[string]any{"nodes": deleted}, Now: now}); err != nil {
			return 0, err
		}
	}
	return deleted, tx.Commit()
}

// Search is the live nodes whose name contains the query (any case), sorted by name.
func (r *Repository) Search(ctx context.Context, workspaceID, userID id.ID, search Search, paging Paging) (EntryPage, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return EntryPage{}, err
	}
	b := db.NewSqlBuilder("WITH RECURSIVE live(id, folder_path, depth) AS (SELECT id, CAST('' AS TEXT), 0 " +
		"FROM drive_nodes WHERE parent_id IS NULL AND trashed_at IS NULL AND workspace_id = ")
	b.PushBind(workspaceID)
	pushLiveWalk(b)
	b.Push(" SELECT " + nodeColumns + ", live.folder_path FROM " + nodeFrom +
		" JOIN live ON live.id = drive_nodes.id WHERE 1 = 1")
	pushVisible(b, "drive_nodes", userID)
	if text := strings.TrimSpace(search.Query); text != "" {
		b.Push(" AND drive_nodes.name_lower LIKE ")
		b.PushBind("%" + likeEscape(lower(text)) + "%")
		b.Push(" ESCAPE '\\'")
	}
	if search.Kind != "" {
		b.Push(" AND drive_nodes.kind = ")
		b.PushBind(string(search.Kind))
	}
	if search.MimePrefix != "" {
		b.Push(" AND drive_nodes.mime LIKE ")
		b.PushBind(likeEscape(lower(search.MimePrefix)) + "%")
		b.Push(" ESCAPE '\\'")
	}
	if search.UpdatedAfter != nil {
		b.Push(" AND drive_nodes.updated_at >= ")
		b.PushBind(int64(*search.UpdatedAfter))
	}
	if search.UpdatedBefore != nil {
		b.Push(" AND drive_nodes.updated_at < ")
		b.PushBind(int64(*search.UpdatedBefore))
	}
	b.Push(" ORDER BY drive_nodes.name_lower, drive_nodes.id")
	return entryPage(ctx, q, b, paging)
}

func filesBelowQuery(folderID, userID id.ID, selectPart string) *db.SqlBuilder {
	b := db.NewSqlBuilder("WITH RECURSIVE live(id, folder_path, depth) AS (SELECT id, CAST('' AS TEXT), 0 " +
		"FROM drive_nodes WHERE trashed_at IS NULL AND parent_id = ")
	b.PushBind(folderID)
	pushLiveWalk(b)
	b.Push(selectPart)
	pushVisible(b, "drive_nodes", userID)
	return b
}

// FilesBelow is the live files below a folder, at any depth, by path (for a ZIP download). FolderPath is relative
// to the folder.
func (r *Repository) FilesBelow(ctx context.Context, workspaceID, userID, folderID id.ID, paging Paging) (EntryPage, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return EntryPage{}, err
	}
	if err := liveFolder(ctx, q, workspaceID, &folderID, &userID); err != nil {
		return EntryPage{}, err
	}
	b := filesBelowQuery(folderID, userID, " SELECT "+nodeColumns+", live.folder_path FROM "+nodeFrom+
		" JOIN live ON live.id = drive_nodes.id WHERE drive_nodes.kind = 'file'")
	b.Push(" ORDER BY live.folder_path, drive_nodes.name_lower, drive_nodes.id")
	return entryPage(ctx, q, b, paging)
}

// FilesBelowCount is how many files FilesBelow lists for this folder: what goes to the trash with it.
func (r *Repository) FilesBelowCount(ctx context.Context, workspaceID, userID, folderID id.ID) (int64, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return 0, err
	}
	if err := liveFolder(ctx, q, workspaceID, &folderID, &userID); err != nil {
		return 0, err
	}
	b := filesBelowQuery(folderID, userID, " SELECT COUNT(*) AS files FROM drive_nodes JOIN live ON "+
		"live.id = drive_nodes.id WHERE drive_nodes.kind = 'file'")
	var count int64
	err := q.QueryRowContext(ctx, b.SQL(), b.Args()...).Scan(&count)
	return count, err
}

// Objects is where the bytes of live files are, for download URLs. Ids that are not live files are left out.
func (r *Repository) Objects(ctx context.Context, workspaceID, userID id.ID, nodeIDs []id.ID) ([]Object, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return nil, err
	}
	objects := make([]Object, 0, len(nodeIDs))
	for _, nodeID := range nodeIDs {
		chain, err := LiveChain(ctx, q, workspaceID, nodeID, &userID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if chain[len(chain)-1].Kind != File {
			continue
		}
		object, found, err := readyObject(ctx, q, nodeID)
		if err != nil {
			return nil, err
		}
		if found {
			objects = append(objects, object)
		}
	}
	return objects, nil
}

func readyObject(ctx context.Context, q db.Querier, nodeID id.ID) (Object, bool, error) {
	object := Object{NodeID: nodeID}
	err := q.QueryRowContext(ctx, "SELECT drive_nodes.name, drive_blobs.r2_key, drive_blobs.mime FROM drive_nodes "+
		"JOIN drive_blobs ON drive_blobs.id = drive_nodes.blob_id "+
		"WHERE drive_nodes.id = $1 AND drive_blobs.status = 'ready'", nodeID).Scan(&object.Name, &object.R2Key, &object.Mime)
	if errors.Is(err, sql.ErrNoRows) {
		return object, false, nil
	}
	return object, err == nil, err
}

// BeginMedia records what a browser measured of a live image or video and where its thumbnail (and, for a video,
// its poster) go. They stay pending until FinishMedia; with failed the file gets no thumbnail.
func (r *Repository) BeginMedia(ctx context.Context, workspaceID, userID, nodeID id.ID, facts MediaFacts, failed bool,
	now timestamp.Millis) (MediaTarget, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return MediaTarget{}, err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return MediaTarget{}, err
	}
	chain, err := LiveChain(ctx, tx, workspaceID, nodeID, &userID)
	if err != nil {
		return MediaTarget{}, err
	}
	if chain[len(chain)-1].Kind != File {
		return MediaTarget{}, ErrNotMedia
	}
	var target MediaTarget
	var mime string
	if err := tx.QueryRowContext(ctx, "SELECT drive_blobs.id, drive_blobs.mime FROM drive_nodes JOIN drive_blobs "+
		"ON drive_blobs.id = drive_nodes.blob_id WHERE drive_nodes.id = $1", nodeID).Scan(&target.BlobID, &mime); err != nil {
		return MediaTarget{}, err
	}
	video := strings.HasPrefix(mime, "video/")
	if !video && !strings.HasPrefix(mime, "image/") {
		return MediaTarget{}, ErrNotMedia
	}
	key := func(kind string) *string {
		if failed {
			return nil
		}
		value := fmt.Sprintf("drive/%s/%s.%s", workspaceID, target.BlobID, kind)
		return &value
	}
	target.ThumbKey = key("thumb")
	if video {
		target.PosterKey = key("poster")
	}
	positive := func(value *int64) *int64 {
		if value == nil || *value <= 0 {
			return nil
		}
		return value
	}
	duration := facts.DurationMS
	if duration != nil && *duration < 0 {
		duration = nil
	}
	status := "pending"
	if failed {
		status = "failed"
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO drive_media (blob_id, width, height, duration_ms, thumb_key, "+
		"poster_key, status, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (blob_id) DO UPDATE SET "+
		"width = excluded.width, height = excluded.height, duration_ms = excluded.duration_ms, "+
		"thumb_key = excluded.thumb_key, poster_key = excluded.poster_key, status = excluded.status, "+
		"updated_at = excluded.updated_at", target.BlobID, positive(facts.Width), positive(facts.Height), duration,
		target.ThumbKey, target.PosterKey, status, int64(now)); err != nil {
		return MediaTarget{}, err
	}
	return target, tx.Commit()
}

// MediaTargetOf is the pending thumbnail and poster of a live file, for the member who checks them.
func (r *Repository) MediaTargetOf(ctx context.Context, workspaceID, userID, nodeID id.ID) (MediaTarget, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return MediaTarget{}, err
	}
	if _, err := LiveChain(ctx, q, workspaceID, nodeID, &userID); err != nil {
		return MediaTarget{}, err
	}
	var target MediaTarget
	err := q.QueryRowContext(ctx, "SELECT drive_media.blob_id, drive_media.thumb_key, drive_media.poster_key FROM "+
		"drive_nodes JOIN drive_media ON drive_media.blob_id = drive_nodes.blob_id WHERE drive_nodes.id = $1", nodeID).
		Scan(&target.BlobID, &target.ThumbKey, &target.PosterKey)
	if errors.Is(err, sql.ErrNoRows) {
		return MediaTarget{}, ErrNotMedia
	}
	return target, err
}

// FinishMedia keeps the thumbnail and poster that the bucket has (the caller checked them): ready with a thumbnail,
// else failed. It returns the node.
func (r *Repository) FinishMedia(ctx context.Context, workspaceID, userID, nodeID id.ID, thumbKey, posterKey *string,
	now timestamp.Millis) (Node, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Node{}, err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return Node{}, err
	}
	if _, err := LiveChain(ctx, tx, workspaceID, nodeID, &userID); err != nil {
		return Node{}, err
	}
	status := "failed"
	if thumbKey != nil {
		status = "ready"
	}
	if _, err := tx.ExecContext(ctx, "UPDATE drive_media SET thumb_key = $1, poster_key = $2, status = $3, "+
		"updated_at = $4 WHERE blob_id = (SELECT blob_id FROM drive_nodes WHERE id = $5)",
		thumbKey, posterKey, status, int64(now), nodeID); err != nil {
		return Node{}, err
	}
	return commitNode(ctx, tx, workspaceID, nodeID)
}

// BeginUpload checks the target of a new upload and records it. With ConflictFail a used name is refused now; the
// name is checked again when the upload completes.
func (r *Repository) BeginUpload(ctx context.Context, workspaceID, userID id.ID, upload NewUpload,
	now timestamp.Millis) (Upload, error) {
	name, err := ValidName(upload.Name)
	if err != nil {
		return Upload{}, err
	}
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Upload{}, err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return Upload{}, err
	}
	if err := liveFolder(ctx, tx, workspaceID, upload.ParentID, &userID); err != nil {
		return Upload{}, err
	}
	_, kind, found, err := Sibling(ctx, tx, workspaceID, upload.ParentID, name, nil)
	if err != nil {
		return Upload{}, err
	}
	if found && upload.OnConflict != ConflictRename && !(upload.OnConflict == ConflictReplace && kind == File) {
		return Upload{}, ErrNameTaken
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO drive_blobs (id, workspace_id, r2_key, size, mime, status, part_size, "+
		"upload_parent_id, upload_name, upload_conflict, created_by, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, $5, 'uploading', $6, $7, $8, $9, $10, $11, $11)",
		upload.BlobID, workspaceID, upload.R2Key, upload.Size, upload.Mime, upload.PartSize, upload.ParentID, name,
		string(upload.OnConflict), userID, int64(now)); err != nil {
		return Upload{}, err
	}
	loaded, found, err := loadUpload(ctx, tx, workspaceID, upload.BlobID)
	if err != nil {
		return Upload{}, err
	}
	if !found {
		return Upload{}, ErrNotFound
	}
	return loaded, tx.Commit()
}

// SetMultipartID records the S3 multipart upload of an upload that BeginUpload recorded.
func (r *Repository) SetMultipartID(ctx context.Context, blobID id.ID, uploadID string) error {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE drive_blobs SET upload_id = $1 WHERE id = $2 AND status = 'uploading'",
		uploadID, blobID); err != nil {
		return err
	}
	return tx.Commit()
}

// Upload is an upload in progress, for the member who started it.
func (r *Repository) Upload(ctx context.Context, workspaceID, userID, blobID id.ID) (Upload, error) {
	return ownUpload(ctx, r.db.Pool(), workspaceID, userID, blobID)
}

// Uploads is the caller's uploads in progress, oldest first.
func (r *Repository) Uploads(ctx context.Context, workspaceID, userID id.ID) ([]Upload, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, "SELECT "+uploadColumns+" FROM drive_blobs WHERE workspace_id = $1 AND "+
		"created_by = $2 AND status = 'uploading' ORDER BY created_at, id LIMIT 500", workspaceID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	uploads := []Upload{}
	for rows.Next() {
		upload, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		uploads = append(uploads, upload)
	}
	return uploads, rows.Err()
}

// FinishUpload makes a completed upload a file of the drive. The bytes are in the bucket (the caller checked).
// When its folder went away meanwhile, the file goes to the top level; a name used meanwhile gets the next free one
// (with ConflictReplace, an existing file goes to the trash instead).
func (r *Repository) FinishUpload(ctx context.Context, workspaceID, userID, blobID id.ID, now timestamp.Millis) (Node, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Node{}, err
	}
	defer tx.Rollback()
	upload, err := ownUpload(ctx, tx, workspaceID, userID, blobID)
	if err != nil {
		return Node{}, err
	}
	parentID := upload.ParentID
	if err := liveFolder(ctx, tx, workspaceID, upload.ParentID, &userID); err != nil {
		if !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrNotAFolder) {
			return Node{}, err
		}
		// A file for a chat folder never lands where more people would see it.
		scope, err2 := ScopeOf(ctx, tx, upload.ParentID)
		if err2 != nil {
			return Node{}, err2
		}
		if scope != nil {
			return Node{}, err
		}
		parentID = nil
	}
	existingID, existingKind, found, err := Sibling(ctx, tx, workspaceID, parentID, upload.Name, nil)
	if err != nil {
		return Node{}, err
	}
	name := upload.Name
	if found {
		if upload.OnConflict == ConflictReplace && existingKind == File {
			if err := trashNode(ctx, tx, existingID, userID, now); err != nil {
				return Node{}, err
			}
		} else if name, err = FreeName(ctx, tx, workspaceID, parentID, upload.Name); err != nil {
			return Node{}, err
		}
	}
	nodeID := id.New()
	size, mime := upload.Size, upload.Mime
	if err := insertNode(ctx, tx, newNode{id: nodeID, workspaceID: workspaceID, parentID: parentID, kind: File,
		name: name, blobID: &blobID, size: &size, mime: &mime, userID: userID}, now); err != nil {
		return Node{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE drive_blobs SET status = 'ready', upload_id = NULL, upload_parent_id = NULL, "+
		"upload_name = NULL, upload_conflict = NULL, updated_at = $1 WHERE id = $2", int64(now), blobID); err != nil {
		return Node{}, err
	}
	if kind, ok := previews.KindOf(upload.Mime, name); ok {
		if err := previews.QueueIn(ctx, tx, workspaceID, previews.DriveBlob(blobID), kind, now); err != nil {
			return Node{}, err
		}
	}
	return commitNode(ctx, tx, workspaceID, nodeID)
}

// CancelUpload stops an upload; its parts and object are deleted afterwards (Deletions).
func (r *Repository) CancelUpload(ctx context.Context, workspaceID, userID, blobID id.ID, now timestamp.Millis) error {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := ownUpload(ctx, tx, workspaceID, userID, blobID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE drive_blobs SET status = 'deleted', updated_at = $1 WHERE id = $2",
		int64(now), blobID); err != nil {
		return err
	}
	return tx.Commit()
}

// Expire deletes trash older than TrashRetentionMillis and cancels uploads older than StaleUploadMillis, in every
// workspace. It returns the number of deleted nodes and cancelled uploads.
func (r *Repository) Expire(ctx context.Context, now timestamp.Millis) (uint64, int64, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	nodes, err := purgeTrees(ctx, tx, func(b *db.SqlBuilder) {
		b.Push("SELECT id, blob_id FROM drive_nodes WHERE trashed_at IS NOT NULL AND trashed_at < ").
			PushBind(int64(now) - TrashRetentionMillis)
	}, now)
	if err != nil {
		return 0, 0, err
	}
	result, err := tx.ExecContext(ctx, "UPDATE drive_blobs SET status = 'deleted', updated_at = $1 WHERE "+
		"status = 'uploading' AND created_at < $2", int64(now), int64(now)-StaleUploadMillis)
	if err != nil {
		return 0, 0, err
	}
	uploads, err := result.RowsAffected()
	if err != nil {
		return 0, 0, err
	}
	return nodes, uploads, tx.Commit()
}

// Deletions is the blobs whose objects wait to be deleted from the bucket (with their thumbnail, poster and preview
// objects), oldest first.
func (r *Repository) Deletions(ctx context.Context, limit int64) ([]BlobDeletion, error) {
	q := r.db.Pool()
	rows, err := q.QueryContext(ctx, "SELECT drive_blobs.id, drive_blobs.workspace_id, drive_blobs.r2_key, "+
		"drive_blobs.upload_id, drive_media.thumb_key, drive_media.poster_key FROM drive_blobs "+
		"LEFT JOIN drive_media ON drive_media.blob_id = drive_blobs.id "+
		"WHERE drive_blobs.status = 'deleted' ORDER BY drive_blobs.updated_at, drive_blobs.id LIMIT $1", limit)
	if err != nil {
		return nil, err
	}
	var deletions []BlobDeletion
	for rows.Next() {
		var deletion BlobDeletion
		var thumb, poster sql.NullString
		if err := rows.Scan(&deletion.BlobID, &deletion.WorkspaceID, &deletion.R2Key, &deletion.UploadID, &thumb,
			&poster); err != nil {
			rows.Close()
			return nil, err
		}
		for _, key := range []sql.NullString{thumb, poster} {
			if key.Valid {
				deletion.ExtraKeys = append(deletion.ExtraKeys, key.String)
			}
		}
		deletions = append(deletions, deletion)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range deletions {
		keys, err := stringColumn(ctx, q, "SELECT o.object_key FROM file_previews p JOIN file_preview_outputs o ON "+
			"o.preview_id = p.id WHERE p.drive_blob_id = $1 AND o.object_key IS NOT NULL", deletions[i].BlobID)
		if err != nil {
			return nil, err
		}
		deletions[i].ExtraKeys = append(deletions[i].ExtraKeys, keys...)
	}
	return deletions, nil
}

func stringColumn(ctx context.Context, q db.Querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// ChatFolder is the Drive folder of a chat conversation, made when it is first needed: Uploads/#sales for a
// channel, Uploads/Anna, Ben for a direct message. Its files are seen by the people who read the conversation. Only
// a member of the conversation gets the folder.
func (r *Repository) ChatFolder(ctx context.Context, workspaceID, userID, conversationID id.ID, now timestamp.Millis) (Node, error) {
	return r.chatFolder(ctx, workspaceID, userID, conversationID, false, now)
}

// MeetingsFolder is the conversation's folder of huddle notes, made when it is first needed: Meetings/#sales,
// Meetings/Anna, Ben. Like a chat folder, it and its files are seen only by the people who read the conversation
// (everyone for a public channel, the members of a private channel or a DM). userID must read the conversation.
func (r *Repository) MeetingsFolder(ctx context.Context, workspaceID, userID, conversationID id.ID, now timestamp.Millis) (Node, error) {
	return r.chatFolder(ctx, workspaceID, userID, conversationID, true, now)
}

func (r *Repository) chatFolder(ctx context.Context, workspaceID, userID, conversationID id.ID, meetings bool,
	now timestamp.Millis) (Node, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Node{}, err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return Node{}, err
	}
	// Uploads: a member of the conversation; meetings: a reader (also of a public channel without joining it).
	reader := "EXISTS (SELECT 1 FROM chat_members m WHERE m.conversation_id = c.id AND m.user_id = $2)"
	top := UploadsFolder
	if meetings {
		reader = "(c.kind = 'public' OR " + reader + ")"
		top = MeetingsFolder
	}
	var kind, conversationName string
	var nullableName sql.NullString
	err = tx.QueryRowContext(ctx, "SELECT c.kind, c.name FROM chat_conversations c WHERE c.id = $1 AND "+
		"c.workspace_id = $3 AND c.archived_at IS NULL AND "+reader, conversationID, userID, workspaceID).
		Scan(&kind, &nullableName)
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, ErrNotFound
	}
	if err != nil {
		return Node{}, err
	}
	conversationName = nullableName.String
	folders, err := stringColumn(ctx, tx, "SELECT id FROM drive_nodes WHERE workspace_id = $1 AND chat_root = 1 AND "+
		"chat_conversation_id = $2 AND chat_meetings = $3 AND trashed_at IS NULL ORDER BY created_at, id", workspaceID,
		conversationID, flagOf(meetings))
	if err != nil {
		return Node{}, err
	}
	for _, folder := range folders {
		folderID, err := id.Parse(folder)
		if err != nil {
			return Node{}, err
		}
		if _, err := LiveChain(ctx, tx, workspaceID, folderID, &userID); err == nil {
			return commitNode(ctx, tx, workspaceID, folderID)
		} else if !errors.Is(err, ErrNotFound) {
			return Node{}, err
		}
	}
	uploads, uploadsKind, found, err := Sibling(ctx, tx, workspaceID, nil, top, nil)
	if err != nil {
		return Node{}, err
	}
	reuse := false
	if found && uploadsKind == Folder {
		scope, err := ScopeOf(ctx, tx, &uploads)
		if err != nil {
			return Node{}, err
		}
		reuse = scope == nil
	}
	if !reuse {
		name, err := FreeName(ctx, tx, workspaceID, nil, top)
		if err != nil {
			return Node{}, err
		}
		uploads = id.New()
		if err := insertNode(ctx, tx, newNode{id: uploads, workspaceID: workspaceID, kind: Folder, name: name,
			userID: userID}, now); err != nil {
			return Node{}, err
		}
	}
	var name string
	if kind == "dm" {
		names, err := stringColumn(ctx, tx, "SELECT u.display_name FROM chat_members m JOIN users u ON u.id = m.user_id "+
			"WHERE m.conversation_id = $1 ORDER BY lower(u.display_name), u.id", conversationID)
		if err != nil {
			return Node{}, err
		}
		name = strings.Join(names, ", ")
	} else {
		name = "#" + conversationName
	}
	var cleaned strings.Builder
	count := 0
	for _, c := range name {
		if count == 200 {
			break
		}
		if c == '/' || c == '\\' || isControl(c) {
			c = '-'
		}
		cleaned.WriteRune(c)
		count++
	}
	name, err = ValidName(cleaned.String())
	if err != nil {
		name = "Direct message"
	}
	if name, err = FreeName(ctx, tx, workspaceID, &uploads, name); err != nil {
		return Node{}, err
	}
	nodeID := id.New()
	if err := insertNode(ctx, tx, newNode{id: nodeID, workspaceID: workspaceID, parentID: &uploads, kind: Folder,
		name: name, userID: userID, chatRoot: &conversationID, meetings: meetings}, now); err != nil {
		return Node{}, err
	}
	return commitNode(ctx, tx, workspaceID, nodeID)
}

// RequestPreview queues the preview of a live file that has none (a file from before previews), and returns the
// file.
func (r *Repository) RequestPreview(ctx context.Context, workspaceID, userID, nodeID id.ID, now timestamp.Millis) (Node, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Node{}, err
	}
	defer tx.Rollback()
	if _, err := RequireActor(ctx, tx, workspaceID, userID); err != nil {
		return Node{}, err
	}
	if _, err := LiveChain(ctx, tx, workspaceID, nodeID, &userID); err != nil {
		return Node{}, err
	}
	node, err := LoadNode(ctx, tx, workspaceID, nodeID)
	if err != nil {
		return Node{}, err
	}
	var blobID *id.ID
	if err := tx.QueryRowContext(ctx, "SELECT blob_id FROM drive_nodes WHERE id = $1", nodeID).Scan(&blobID); err != nil {
		return Node{}, err
	}
	if node.Mime != nil && blobID != nil {
		if kind, ok := previews.KindOf(*node.Mime, node.Name); ok {
			if err := previews.QueueIn(ctx, tx, workspaceID, previews.DriveBlob(*blobID), kind, now); err != nil {
				return Node{}, err
			}
		}
	}
	return commitNode(ctx, tx, workspaceID, nodeID)
}

// PreviewOutput is the preview output role of a live file the caller sees.
func (r *Repository) PreviewOutput(ctx context.Context, workspaceID, userID, nodeID id.ID, role string) (previews.Output, error) {
	q := r.db.Pool()
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return previews.Output{}, err
	}
	if _, err := LiveChain(ctx, q, workspaceID, nodeID, &userID); err != nil {
		return previews.Output{}, err
	}
	var blobID *id.ID
	if err := q.QueryRowContext(ctx, "SELECT blob_id FROM drive_nodes WHERE id = $1", nodeID).Scan(&blobID); err != nil {
		return previews.Output{}, err
	}
	if blobID == nil {
		return previews.Output{}, ErrNotFound
	}
	output, err := previews.OutputOf(ctx, q, previews.DriveBlob(*blobID), role)
	if errors.Is(err, previews.ErrNoOutput) {
		return output, ErrNotFound
	}
	return output, err
}

// ForgetBlob drops a deleted blob whose objects are gone from the bucket.
func (r *Repository) ForgetBlob(ctx context.Context, blobID id.ID) error {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM drive_blobs WHERE id = $1 AND status = 'deleted'", blobID); err != nil {
		return err
	}
	return tx.Commit()
}

// Visible is who a listing is for: a member (nodes of chat conversations they do not read are left out), or a
// public link (Scope: only nodes of the shared node's own scope, never a chat folder nested below it).
type Visible struct {
	Member *id.ID
	Scope  *string
}

// ListChildren is the live items of a folder (nil: the top level), folders first, then by sort. The caller
// checked that the folder is live.
func ListChildren(ctx context.Context, q db.Querier, workspaceID id.ID, parentID *id.ID, sort Sort, desc bool,
	paging Paging, visible Visible) (NodePage, error) {
	column := "drive_nodes.name_lower"
	switch sort {
	case SortUpdatedAt:
		column = "drive_nodes.updated_at"
	case SortSize:
		column = "drive_nodes.size"
	}
	direction := "ASC"
	if desc {
		direction = "DESC"
	}
	b := db.NewSqlBuilder("SELECT " + nodeColumns + " FROM " + nodeFrom + " WHERE drive_nodes.workspace_id = ")
	b.PushBind(workspaceID)
	pushParent(b, "drive_nodes.parent_id", parentID)
	switch {
	case visible.Member != nil:
		pushVisible(b, "drive_nodes", *visible.Member)
	case visible.Scope == nil:
		b.Push(" AND drive_nodes.chat_conversation_id IS NULL")
	default:
		b.Push(" AND (drive_nodes.chat_conversation_id IS NULL OR drive_nodes.chat_conversation_id = ")
		b.PushBind(*visible.Scope)
		b.Push(")")
	}
	b.Push(" AND drive_nodes.trashed_at IS NULL ORDER BY CASE WHEN drive_nodes.kind = 'folder' THEN 0 ELSE 1 END, " +
		column + " " + direction + ", drive_nodes.id " + direction)
	return nodePage(ctx, q, b, paging)
}

func ownUpload(ctx context.Context, q db.Querier, workspaceID, userID, blobID id.ID) (Upload, error) {
	if _, err := RequireActor(ctx, q, workspaceID, userID); err != nil {
		return Upload{}, err
	}
	upload, found, err := loadUpload(ctx, q, workspaceID, blobID)
	if err != nil {
		return Upload{}, err
	}
	// can_continue_drive_upload: only the member who started it.
	if !found || upload.CreatedBy == nil || *upload.CreatedBy != userID {
		return Upload{}, ErrNotFound
	}
	return upload, nil
}

func loadUpload(ctx context.Context, q db.Querier, workspaceID, blobID id.ID) (Upload, bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+uploadColumns+" FROM drive_blobs WHERE id = $1 AND workspace_id = $2 "+
		"AND status = 'uploading'", blobID, workspaceID)
	if err != nil {
		return Upload{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return Upload{}, false, rows.Err()
	}
	upload, err := scanUpload(rows)
	return upload, err == nil, err
}

func scanUpload(rows *sql.Rows) (Upload, error) {
	var upload Upload
	var name, conflict sql.NullString
	var createdAt int64
	err := rows.Scan(&upload.ID, &upload.R2Key, &upload.Size, &upload.Mime, &upload.UploadID, &upload.PartSize,
		&upload.ParentID, &name, &conflict, &upload.CreatedBy, &createdAt)
	upload.Name = name.String
	upload.OnConflict = parseConflict(conflict.String)
	upload.CreatedAt = timestamp.Millis(createdAt)
	return upload, err
}

// Link is one node on the way from the top level to a node.
type Link struct {
	ID      id.ID
	Name    string
	Kind    Kind
	Trashed bool
	// Scope is the chat conversation whose readers see the node.
	Scope *string
}

// Chain is the node and the folders above it, from the top level down; empty when the node is not in the
// workspace, or when viewer (a member; nil: no person, as for a public share link) cannot see it.
func Chain(ctx context.Context, q db.Querier, workspaceID, nodeID id.ID, viewer *id.ID) ([]Link, error) {
	rows, err := q.QueryContext(ctx, "WITH RECURSIVE chain(id, parent_id, name, kind, trashed_at, scope, depth) AS ( "+
		"SELECT id, parent_id, name, kind, trashed_at, chat_conversation_id, 0 FROM drive_nodes "+
		"WHERE id = $1 AND workspace_id = $2 UNION ALL "+
		"SELECT drive_nodes.id, drive_nodes.parent_id, drive_nodes.name, drive_nodes.kind, "+
		"drive_nodes.trashed_at, drive_nodes.chat_conversation_id, chain.depth + 1 FROM drive_nodes "+
		"JOIN chain ON drive_nodes.id = chain.parent_id WHERE chain.depth < $3) "+
		"SELECT id, name, kind, trashed_at, scope FROM chain ORDER BY depth DESC", nodeID, workspaceID, int64(maxDepth))
	if err != nil {
		return nil, err
	}
	var links []Link
	for rows.Next() {
		var link Link
		var kind string
		var trashedAt sql.NullInt64
		if err := rows.Scan(&link.ID, &link.Name, &kind, &trashedAt, &link.Scope); err != nil {
			rows.Close()
			return nil, err
		}
		link.Kind = Kind(kind)
		link.Trashed = trashedAt.Valid
		links = append(links, link)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if viewer != nil {
		var last string
		for _, link := range links {
			if link.Scope == nil || *link.Scope == last {
				continue
			}
			last = *link.Scope
			readable, err := conversationReadable(ctx, q, *link.Scope, *viewer)
			if err != nil {
				return nil, err
			}
			if !readable {
				return nil, nil
			}
		}
	}
	return links, nil
}

// conversationReadable: userID (a member of the conversation's workspace, not a guest) reads the conversation.
func conversationReadable(ctx context.Context, q db.Querier, conversationID string, userID id.ID) (bool, error) {
	var readable int64
	err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM chat_conversations c WHERE c.id = $1 AND (c.kind = 'public' "+
		"OR EXISTS (SELECT 1 FROM chat_members m WHERE m.conversation_id = c.id AND m.user_id = $2)) AND "+
		apitokens.DriveConversationSQL("c", userID), conversationID, userID).Scan(&readable)
	return readable > 0, err
}

// pushVisible keeps the nodes (alias) that userID can see: those outside chat folders, and those of
// conversations the user reads.
func pushVisible(b *db.SqlBuilder, alias string, userID id.ID) {
	b.Push(" AND (" + alias + ".chat_conversation_id IS NULL OR EXISTS (SELECT 1 FROM chat_conversations vc " +
		"WHERE vc.id = " + alias + ".chat_conversation_id AND (vc.kind = 'public' OR EXISTS (SELECT 1 FROM chat_members vm " +
		"WHERE vm.conversation_id = vc.id AND vm.user_id = ")
	b.PushBind(userID)
	b.Push(")) AND " + apitokens.DriveConversationSQL("vc", userID) + "))")
}

// LiveChain is Chain for a live node only.
func LiveChain(ctx context.Context, q db.Querier, workspaceID, nodeID id.ID, viewer *id.ID) ([]Link, error) {
	chain, err := Chain(ctx, q, workspaceID, nodeID, viewer)
	if err != nil {
		return nil, err
	}
	if len(chain) == 0 {
		return nil, ErrNotFound
	}
	for _, link := range chain {
		if link.Trashed {
			return nil, ErrNotFound
		}
	}
	return chain, nil
}

// liveFolder: nil (the top level) or a live folder that viewer sees.
func liveFolder(ctx context.Context, q db.Querier, workspaceID id.ID, folderID, viewer *id.ID) error {
	if folderID == nil {
		return nil
	}
	chain, err := LiveChain(ctx, q, workspaceID, *folderID, viewer)
	if err != nil {
		return err
	}
	if chain[len(chain)-1].Kind != Folder {
		return ErrNotAFolder
	}
	return nil
}

// Sibling is the id and kind of the live node with this name in the folder, other than except.
func Sibling(ctx context.Context, q db.Querier, workspaceID id.ID, parentID *id.ID, name string, except *id.ID) (id.ID, Kind, bool, error) {
	b := db.NewSqlBuilder("SELECT id, kind FROM drive_nodes WHERE workspace_id = ")
	b.PushBind(workspaceID)
	pushParent(b, "parent_id", parentID)
	b.Push(" AND trashed_at IS NULL AND name_lower = ")
	b.PushBind(lower(name))
	if except != nil {
		b.Push(" AND id <> ")
		b.PushBind(*except)
	}
	var nodeID id.ID
	var kind string
	err := q.QueryRowContext(ctx, b.SQL(), b.Args()...).Scan(&nodeID, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return id.ID{}, "", false, nil
	}
	return nodeID, Kind(kind), err == nil, err
}

// FreeName is name, or the first free "name (n)" (before the extension) in the folder.
func FreeName(ctx context.Context, q db.Querier, workspaceID id.ID, parentID *id.ID, name string) (string, error) {
	_, _, found, err := Sibling(ctx, q, workspaceID, parentID, name, nil)
	if err != nil || !found {
		return name, err
	}
	stem, extension := name, ""
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		stem, extension = name[:dot], name[dot:]
	}
	for number := 2; number <= maxNameSuffix; number++ {
		suffix := fmt.Sprintf(" (%d)%s", number, extension)
		keep := max(MaxNameChars-utf8.RuneCountInString(suffix), 0)
		candidate := takeChars(stem, keep) + suffix
		_, _, found, err := Sibling(ctx, q, workspaceID, parentID, candidate, nil)
		if err != nil {
			return "", err
		}
		if !found {
			return candidate, nil
		}
	}
	return "", ErrNameTaken
}

func takeChars(text string, count int) string {
	for i := range text {
		if count == 0 {
			return text[:i]
		}
		count--
	}
	return text
}

type newNode struct {
	id, workspaceID id.ID
	parentID        *id.ID
	kind            Kind
	name            string
	// Files: the blob, its size and MIME type.
	blobID *id.ID
	size   *int64
	mime   *string
	userID id.ID
	// chatRoot: the folder of this chat conversation; every other node takes its parent's scope.
	chatRoot *id.ID
	// meetings: chatRoot is the conversation's folder of huddle notes (Meetings), not of its uploads.
	meetings bool
}

func flagOf(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func insertNode(ctx context.Context, q db.Querier, node newNode, now timestamp.Millis) error {
	chatRoot := int64(0)
	if node.chatRoot != nil {
		chatRoot = 1
	}
	_, err := q.ExecContext(ctx, "INSERT INTO drive_nodes (id, workspace_id, parent_id, kind, name, name_lower, blob_id, "+
		"size, mime, created_by, created_at, updated_by, updated_at, chat_conversation_id, chat_root, chat_meetings) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $10, $11, "+
		"COALESCE($12, (SELECT p.chat_conversation_id FROM drive_nodes p WHERE p.id = $3)), $13, $14)",
		node.id, node.workspaceID, node.parentID, string(node.kind), node.name, lower(node.name), node.blobID,
		node.size, node.mime, node.userID, int64(now), node.chatRoot, chatRoot, flagOf(node.meetings))
	return err
}

// ScopeOf is the scope of a node (any state), or nil for the top level.
func ScopeOf(ctx context.Context, q db.Querier, nodeID *id.ID) (*string, error) {
	if nodeID == nil {
		return nil, nil
	}
	var scope *string
	err := q.QueryRowContext(ctx, "SELECT chat_conversation_id FROM drive_nodes WHERE id = $1", *nodeID).Scan(&scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return scope, err
}

// rescope gives a moved or restored node, and everything below it, the scope of its new place: a chat folder keeps
// its own conversation, every other node takes its parent's.
func rescope(ctx context.Context, q db.Querier, nodeID id.ID) error {
	rows, err := q.QueryContext(ctx, "WITH RECURSIVE tree(id, scope, depth) AS ( "+
		"SELECT n.id, CASE WHEN n.chat_root = 1 THEN n.chat_conversation_id "+
		"ELSE (SELECT p.chat_conversation_id FROM drive_nodes p WHERE p.id = n.parent_id) END, 0 "+
		"FROM drive_nodes n WHERE n.id = $1 UNION ALL "+
		"SELECT c.id, CASE WHEN c.chat_root = 1 THEN c.chat_conversation_id ELSE tree.scope END, tree.depth + 1 "+
		"FROM drive_nodes c JOIN tree ON c.parent_id = tree.id WHERE tree.depth < $2) "+
		"SELECT tree.id, tree.scope FROM tree JOIN drive_nodes n ON n.id = tree.id "+
		"WHERE n.chat_conversation_id IS DISTINCT FROM tree.scope", nodeID, int64(maxDepth))
	if err != nil {
		return err
	}
	type change struct {
		id    string
		scope *string
	}
	var changes []change
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.id, &c.scope); err != nil {
			rows.Close()
			return err
		}
		changes = append(changes, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range changes {
		if _, err := q.ExecContext(ctx, "UPDATE drive_nodes SET chat_conversation_id = $1 WHERE id = $2", c.scope, c.id); err != nil {
			return err
		}
	}
	return nil
}

func trashNode(ctx context.Context, q db.Querier, nodeID, userID id.ID, now timestamp.Millis) error {
	_, err := q.ExecContext(ctx, "UPDATE drive_nodes SET trashed_at = $1, trashed_by = $2 WHERE id = $3",
		int64(now), userID, nodeID)
	return err
}

// TrashFile moves a live node to the trash without a person (the huddle notes' retention): it is deleted forever
// with the rest of the trash.
func TrashFile(ctx context.Context, q db.Querier, workspaceID, nodeID id.ID, now timestamp.Millis) error {
	_, err := q.ExecContext(ctx, "UPDATE drive_nodes SET trashed_at = $1, trashed_by = NULL WHERE id = $2 AND "+
		"workspace_id = $3 AND trashed_at IS NULL", int64(now), nodeID, workspaceID)
	return err
}

// purgeTrees deletes the trees under the nodes that seed selects (SELECT id, blob_id …) and marks their blobs for
// deletion from the bucket. It returns the number of deleted nodes.
func purgeTrees(ctx context.Context, q db.Querier, seed func(b *db.SqlBuilder), now timestamp.Millis) (uint64, error) {
	b := db.NewSqlBuilder("WITH RECURSIVE tree(id, blob_id, depth) AS (SELECT seed.id, seed.blob_id, 0 FROM (")
	seed(b)
	b.Push(fmt.Sprintf(") seed UNION ALL SELECT drive_nodes.id, drive_nodes.blob_id, tree.depth + 1 FROM drive_nodes "+
		"JOIN tree ON drive_nodes.parent_id = tree.id WHERE tree.depth < %d", maxDepth))
	// A trashed item inside another one is reached twice.
	b.Push(") SELECT DISTINCT id, blob_id FROM tree")
	rows, err := q.QueryContext(ctx, b.SQL(), b.Args()...)
	if err != nil {
		return 0, err
	}
	var nodeIDs, blobIDs []string
	for rows.Next() {
		var nodeID string
		var blobID sql.NullString
		if err := rows.Scan(&nodeID, &blobID); err != nil {
			rows.Close()
			return 0, err
		}
		nodeIDs = append(nodeIDs, nodeID)
		if blobID.Valid {
			blobIDs = append(blobIDs, blobID.String)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for start := 0; start < len(nodeIDs); start += 500 {
		chunk := nodeIDs[start:min(start+500, len(nodeIDs))]
		del := db.NewSqlBuilder("DELETE FROM drive_nodes WHERE id IN (")
		list := del.Separated(", ")
		for _, nodeID := range chunk {
			list.PushBind(nodeID)
		}
		del.Push(")")
		if _, err := q.ExecContext(ctx, del.SQL(), del.Args()...); err != nil {
			return 0, err
		}
	}
	for start := 0; start < len(blobIDs); start += 500 {
		chunk := blobIDs[start:min(start+500, len(blobIDs))]
		update := db.NewSqlBuilder("UPDATE drive_blobs SET status = 'deleted', updated_at = ")
		update.PushBind(int64(now))
		update.Push(" WHERE id IN (")
		list := update.Separated(", ")
		for _, blobID := range chunk {
			list.PushBind(blobID)
		}
		update.Push(")")
		if _, err := q.ExecContext(ctx, update.SQL(), update.Args()...); err != nil {
			return 0, err
		}
	}
	return uint64(len(nodeIDs)), nil
}

// PurgeChatFolders deletes the Drive folders of a chat conversation forever, with everything in them, trashed ones
// too. A file that someone moved out of them stays. It returns the number of deleted nodes.
func PurgeChatFolders(ctx context.Context, q db.Querier, workspaceID, conversationID id.ID, now timestamp.Millis) (uint64, error) {
	return purgeTrees(ctx, q, func(b *db.SqlBuilder) {
		b.Push("SELECT id, blob_id FROM drive_nodes WHERE chat_root = 1 AND workspace_id = ").PushBind(workspaceID).
			Push(" AND chat_conversation_id = ").PushBind(conversationID)
	}, now)
}

// pushLiveWalk is the rest of a WITH RECURSIVE live(id, folder_path, depth) walk down the live tree, after its seed.
func pushLiveWalk(b *db.SqlBuilder) {
	b.Push(fmt.Sprintf(" UNION ALL SELECT drive_nodes.id, "+
		"CASE WHEN live.folder_path = '' THEN parent.name ELSE live.folder_path || '/' || parent.name END, "+
		"live.depth + 1 FROM drive_nodes JOIN live ON drive_nodes.parent_id = live.id "+
		"JOIN drive_nodes parent ON parent.id = live.id "+
		"WHERE drive_nodes.trashed_at IS NULL AND live.depth < %d)", maxDepth))
}

func pushParent(b *db.SqlBuilder, column string, parentID *id.ID) {
	if parentID == nil {
		b.Push(" AND " + column + " IS NULL")
		return
	}
	b.Push(" AND " + column + " = ")
	b.PushBind(*parentID)
}

func pagedRows(ctx context.Context, q db.Querier, b *db.SqlBuilder, paging Paging) (*sql.Rows, error) {
	b.Push(" LIMIT ")
	b.PushBind(paging.Limit + 1)
	b.Push(" OFFSET ")
	b.PushBind(paging.Offset)
	return q.QueryContext(ctx, b.SQL(), b.Args()...)
}

func nextOffset(rows int, paging Paging) *int64 {
	if int64(rows) > paging.Limit {
		next := paging.Offset + paging.Limit
		return &next
	}
	return nil
}

func nodePage(ctx context.Context, q db.Querier, b *db.SqlBuilder, paging Paging) (NodePage, error) {
	rows, err := pagedRows(ctx, q, b, paging)
	if err != nil {
		return NodePage{}, err
	}
	defer rows.Close()
	page := NodePage{Items: []Node{}}
	count := 0
	for rows.Next() {
		count++
		if int64(count) > paging.Limit {
			continue
		}
		node, err := scanNode(rows)
		if err != nil {
			return NodePage{}, err
		}
		page.Items = append(page.Items, node)
	}
	page.NextOffset = nextOffset(count, paging)
	return page, rows.Err()
}

func entryPage(ctx context.Context, q db.Querier, b *db.SqlBuilder, paging Paging) (EntryPage, error) {
	rows, err := pagedRows(ctx, q, b, paging)
	if err != nil {
		return EntryPage{}, err
	}
	defer rows.Close()
	page := EntryPage{Items: []Entry{}}
	count := 0
	for rows.Next() {
		count++
		if int64(count) > paging.Limit {
			continue
		}
		var entry Entry
		if entry.Node, err = scanNode(rows, &entry.FolderPath); err != nil {
			return EntryPage{}, err
		}
		page.Items = append(page.Items, entry)
	}
	page.NextOffset = nextOffset(count, paging)
	return page, rows.Err()
}

// LoadNode is the node of the workspace (any state); ErrNotFound when there is none.
func LoadNode(ctx context.Context, q db.Querier, workspaceID, nodeID id.ID) (Node, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+nodeColumns+" FROM "+nodeFrom+" WHERE drive_nodes.id = $1 AND "+
		"drive_nodes.workspace_id = $2", nodeID, workspaceID)
	if err != nil {
		return Node{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return Node{}, err
		}
		return Node{}, ErrNotFound
	}
	return scanNode(rows)
}

// scanNode reads nodeColumns (and extra columns after them).
func scanNode(rows *sql.Rows, extra ...any) (Node, error) {
	var node Node
	var kind string
	var createdAt, updatedAt int64
	var trashedAt sql.NullInt64
	var width, height, duration *int64
	var mediaStatus sql.NullString
	var workspaceID string
	var preview previews.RowColumns
	dest := []any{&node.ID, &node.ParentID, &kind, &node.Name, &node.Size, &node.Mime, &node.CreatedBy, &createdAt,
		&node.UpdatedBy, &updatedAt, &trashedAt, &width, &height, &duration, &mediaStatus, &node.ThumbKey,
		&node.PosterKey, &workspaceID}
	dest = append(append(dest, preview.Dest()...), extra...)
	if err := rows.Scan(dest...); err != nil {
		return Node{}, err
	}
	node.Kind = Kind(kind)
	node.CreatedAt = timestamp.Millis(createdAt)
	node.UpdatedAt = timestamp.Millis(updatedAt)
	if trashedAt.Valid {
		trashed := timestamp.Millis(trashedAt.Int64)
		node.TrashedAt = &trashed
	}
	if mediaStatus.Valid {
		status := MediaPending
		switch mediaStatus.String {
		case "ready":
			status = MediaReady
		case "failed":
			status = MediaFailed
		}
		node.Media = &Media{Width: width, Height: height, DurationMS: duration, Status: status}
	}
	if node.Mime != nil {
		node.Preview = previews.FromRow(preview, *node.Mime, node.Name,
			fmt.Sprintf("/api/v1/workspaces/%s/drive/nodes/%s/preview", workspaceID, node.ID))
	}
	return node, nil
}

func isControl(c rune) bool { return c < 0x20 || (c >= 0x7f && c < 0xa0) }
