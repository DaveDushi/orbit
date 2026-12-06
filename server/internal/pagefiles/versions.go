package pagefiles

// Fork (S5): page file versions (repositories/page_files.rs). page_files keeps the current version; every save or
// restore moves the version it replaces to page_file_versions, so a person can restore it. Content reads and saves
// (the preview panel's editor) need the file parser: see the S5 notes.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/coollabsio/orbit/server/internal/attachments"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/fileparse"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

var (
	// ErrNotEditable: only csv, tsv, text and xlsx files change.
	ErrNotEditable = errors.New("page file cannot be edited")
	// ErrDeleted: an admin deleted the stored file.
	ErrDeleted = errors.New("page file was deleted")
)

// VersionConflictError is a stale expected_version; Current is the file now.
type VersionConflictError struct{ Current PageFile }

func (*VersionConflictError) Error() string { return "stale page file version" }

// Version is one version of a page file, the current one too (PageFileVersion).
type Version struct {
	Version       uint64           `json:"version"`
	Current       bool             `json:"current"`
	SizeBytes     uint64           `json:"size_bytes"`
	CreatedBy     *id.ID           `json:"created_by"`
	CreatedByName *string          `json:"created_by_name"`
	CreatedAt     timestamp.Millis `json:"created_at"`
}

// Record is a file with where its bytes are (PageFileRecord).
type Record struct {
	File       PageFile
	StorageKey string
	Deleted    bool
	BlobID     string
	Locked     bool
}

const fileSelect = "SELECT page_files.id, page_files.page_id, page_files.file_name, page_files.mime_type, " +
	"page_files.size_bytes, page_files.created_at, page_files.version, pages.locked_at"

func scanFile(row interface{ Scan(...any) error }, workspaceID id.ID, extra ...any) (PageFile, bool, error) {
	var file PageFile
	var size, createdAt, version int64
	var lockedAt sql.NullInt64
	dest := append([]any{&file.ID, &file.PageID, &file.FileName, &file.MimeType, &size, &createdAt, &version,
		&lockedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return PageFile{}, false, err
	}
	file.URL = URL(workspaceID, file.PageID, file.ID)
	file.SizeBytes = uint64(max(size, 0))
	file.CreatedAt = timestamp.Millis(createdAt)
	file.Version = uint64(max(version, 1))
	file.Kind = fileparse.Classify(file.FileName, file.MimeType)
	file.CanEdit = file.Kind.Editable() && !lockedAt.Valid
	return file, lockedAt.Valid, nil
}

// List is the files of a page, oldest first.
func (s *Store) List(ctx context.Context, workspaceID, pageID, actorID id.ID) ([]PageFile, error) {
	q := s.db.Pool()
	if err := requireLivePage(ctx, q, workspaceID, pageID, actorID); err != nil && !errors.Is(err, ErrLocked) {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, fileSelect+" FROM page_files JOIN pages ON pages.id = page_files.page_id "+
		"WHERE page_files.page_id = $1 AND page_files.workspace_id = $2 ORDER BY page_files.created_at, page_files.id",
		pageID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []PageFile{}
	for rows.Next() {
		file, _, err := scanFile(rows, workspaceID)
		if err != nil {
			return nil, err
		}
		list = append(list, file)
	}
	return list, rows.Err()
}

// RecordOf is the current state of a file the actor can see.
func (s *Store) RecordOf(ctx context.Context, workspaceID, pageID, fileID, actorID id.ID) (Record, error) {
	return recordOn(ctx, s.db.Pool(), workspaceID, pageID, fileID, actorID)
}

func recordOn(ctx context.Context, q db.Querier, workspaceID, pageID, fileID, actorID id.ID) (Record, error) {
	var record Record
	var deletedAt sql.NullInt64
	file, locked, err := scanFile(q.QueryRowContext(ctx, fileSelect+", attachment_blobs.storage_key, "+
		"attachment_blobs.deleted_at, page_files.blob_id FROM page_files "+
		"JOIN attachment_blobs ON attachment_blobs.id = page_files.blob_id "+
		"AND attachment_blobs.workspace_id = page_files.workspace_id "+
		"JOIN pages ON pages.id = page_files.page_id AND pages.workspace_id = page_files.workspace_id "+
		"JOIN workspaces ON workspaces.id = page_files.workspace_id "+
		"JOIN memberships ON memberships.workspace_id = page_files.workspace_id AND memberships.user_id = $1 "+
		"WHERE page_files.id = $2 AND page_files.page_id = $3 AND page_files.workspace_id = $4 "+
		"AND pages.deleted_at IS NULL AND workspaces.deleted_at IS NULL AND "+visible(5),
		actorID, fileID, pageID, workspaceID, actorID), workspaceID, &record.StorageKey, &deletedAt, &record.BlobID)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, err
	}
	record.File, record.Locked, record.Deleted = file, locked, deletedAt.Valid
	return record, nil
}

// Versions is the versions of a file, newest first (at most 200).
func (s *Store) Versions(ctx context.Context, workspaceID, pageID, fileID, actorID id.ID) ([]Version, error) {
	record, err := s.RecordOf(ctx, workspaceID, pageID, fileID, actorID)
	if err != nil {
		return nil, err
	}
	q := s.db.Pool()
	current := Version{Version: record.File.Version, Current: true, SizeBytes: record.File.SizeBytes}
	var createdBy sql.NullString
	var createdAt int64
	if err := q.QueryRowContext(ctx, "SELECT COALESCE(updated_by, uploaded_by) AS created_by, "+
		"COALESCE(updated_at, created_at) AS created_at, (SELECT display_name FROM users WHERE users.id = "+
		"COALESCE(updated_by, uploaded_by)) AS created_by_name FROM page_files WHERE id = $1", fileID).
		Scan(&createdBy, &createdAt, &current.CreatedByName); err != nil {
		return nil, err
	}
	current.CreatedBy, current.CreatedAt = optionalID(createdBy), timestamp.Millis(createdAt)
	versions := []Version{current}
	rows, err := q.QueryContext(ctx, "SELECT version, size_bytes, created_by, created_at, (SELECT display_name "+
		"FROM users WHERE users.id = created_by) AS created_by_name FROM page_file_versions WHERE page_file_id = $1 "+
		"AND workspace_id = $2 ORDER BY version DESC LIMIT 199", fileID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var version Version
		var number, size int64
		if err := rows.Scan(&number, &size, &createdBy, &createdAt, &version.CreatedByName); err != nil {
			return nil, err
		}
		version.Version, version.SizeBytes = uint64(max(number, 0)), uint64(max(size, 0))
		version.CreatedBy, version.CreatedAt = optionalID(createdBy), timestamp.Millis(createdAt)
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

func optionalID(value sql.NullString) *id.ID {
	if !value.Valid {
		return nil
	}
	parsed, err := id.Parse(value.String)
	if err != nil {
		return nil
	}
	return &parsed
}

// DownloadVersion opens a version for actorID, with the shared download safety metadata.
func (s *Store) DownloadVersion(ctx context.Context, workspaceID, pageID, fileID id.ID, version uint64,
	actorID id.ID) (*files.BlobDownload, error) {
	download, err := s.uploads.Download(ctx, func(ctx context.Context) (files.AuthorizedAttachment, error) {
		record, err := s.RecordOf(ctx, workspaceID, pageID, fileID, actorID)
		if errors.Is(err, ErrNotFound) {
			return files.AuthorizedAttachment{}, files.ErrUnauthorized
		}
		if err != nil {
			return files.AuthorizedAttachment{}, &files.DatabaseError{Err: err}
		}
		if record.File.Version == version {
			return files.AuthorizedAttachment{StorageKey: record.StorageKey, MediaType: record.File.MimeType,
				DisplayName: record.File.FileName, Deleted: record.Deleted}, nil
		}
		var attachment files.AuthorizedAttachment
		var deletedAt sql.NullInt64
		err = s.db.Pool().QueryRowContext(ctx, "SELECT attachment_blobs.storage_key, attachment_blobs.deleted_at, "+
			"page_file_versions.mime_type, page_file_versions.file_name FROM page_file_versions "+
			"JOIN attachment_blobs ON attachment_blobs.id = page_file_versions.blob_id "+
			"WHERE page_file_versions.page_file_id = $1 AND page_file_versions.version = $2 "+
			"AND page_file_versions.workspace_id = $3", fileID, int64(min(version, 1<<63-1)), workspaceID).
			Scan(&attachment.StorageKey, &deletedAt, &attachment.MediaType, &attachment.DisplayName)
		if errors.Is(err, sql.ErrNoRows) {
			return attachment, files.ErrUnauthorized
		}
		if err != nil {
			return attachment, &files.DatabaseError{Err: err}
		}
		attachment.Deleted = deletedAt.Valid
		return attachment, nil
	})
	if errors.Is(err, files.ErrUnauthorized) {
		return nil, ErrNotFound
	}
	return download, err
}

// checkChange is what every change of a file needs, in this order: the page open for edits, an editable kind, the
// right version, and stored bytes that still exist.
func checkChange(record Record, expectedVersion uint64) error {
	switch {
	case record.Locked:
		return ErrLocked
	case !record.File.Kind.Editable():
		return ErrNotEditable
	case record.File.Version != expectedVersion:
		return &VersionConflictError{Current: record.File}
	case record.Deleted:
		return ErrDeleted
	}
	return nil
}

// replaceCurrent moves the current state of the file to its versions and makes blobID current.
func replaceCurrent(ctx context.Context, tx *sql.Tx, record Record, actorID id.ID, blobID, mimeType string,
	sizeBytes int64, now timestamp.Millis) (PageFile, error) {
	if _, err := tx.ExecContext(ctx, "INSERT INTO page_file_versions (id, workspace_id, page_file_id, version, "+
		"blob_id, file_name, mime_type, size_bytes, created_by, created_at) SELECT $1, workspace_id, id, version, "+
		"blob_id, file_name, mime_type, size_bytes, COALESCE(updated_by, uploaded_by), COALESCE(updated_at, created_at) "+
		"FROM page_files WHERE id = $2", id.New(), record.File.ID); err != nil {
		return PageFile{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE page_files SET blob_id = $1, mime_type = $2, size_bytes = $3, "+
		"version = version + 1, updated_by = $4, updated_at = $5 WHERE id = $6", blobID, mimeType, sizeBytes, actorID,
		int64(now), record.File.ID); err != nil {
		return PageFile{}, err
	}
	file := record.File
	file.MimeType, file.SizeBytes, file.Version = mimeType, uint64(max(sizeBytes, 0)), file.Version+1
	return file, nil
}

// Restore puts an old version back as a new version, so the replaced one stays restorable. It records
// page.file_restored.
func (s *Store) Restore(ctx context.Context, workspaceID, pageID, fileID id.ID, version uint64, actorID id.ID,
	expectedVersion uint64, requestID string) (PageFile, error) {
	now, err := databaseNow(ctx, s.db)
	if err != nil {
		return PageFile{}, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return PageFile{}, err
	}
	defer tx.Rollback()
	record, err := recordOn(ctx, tx, workspaceID, pageID, fileID, actorID)
	if err != nil {
		return PageFile{}, err
	}
	if err := checkChange(record, expectedVersion); err != nil {
		return PageFile{}, err
	}
	var blobID, mimeType string
	var size int64
	var deletedAt sql.NullInt64
	err = tx.QueryRowContext(ctx, "SELECT page_file_versions.blob_id, page_file_versions.mime_type, "+
		"page_file_versions.size_bytes, attachment_blobs.deleted_at FROM page_file_versions "+
		"JOIN attachment_blobs ON attachment_blobs.id = page_file_versions.blob_id "+
		"WHERE page_file_versions.page_file_id = $1 AND page_file_versions.version = $2 "+
		"AND page_file_versions.workspace_id = $3", fileID, int64(min(version, 1<<63-1)), workspaceID).
		Scan(&blobID, &mimeType, &size, &deletedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PageFile{}, ErrNotFound
	}
	if err != nil {
		return PageFile{}, err
	}
	if deletedAt.Valid {
		return PageFile{}, ErrDeleted
	}
	file, err := replaceCurrent(ctx, tx, record, actorID, blobID, mimeType, size, now)
	if err != nil {
		return PageFile{}, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "page.file_restored",
		Outcome: audit.Success, ResourceType: "page", ResourceID: &pageID, RequestID: requestID,
		Metadata: map[string]any{"file_id": fileID, "version": file.Version, "restored": version}, Now: now}); err != nil {
		return PageFile{}, err
	}
	return file, tx.Commit()
}

// Routes of the versions (registered by Register).

func (h *routes) ids(c *httpx.Ctx, names ...string) (id.ID, []id.ID, error) {
	s, err := h.auth.Require(c)
	if err != nil {
		return id.ID{}, nil, err
	}
	out := make([]id.ID, 0, len(names))
	for _, name := range names {
		parsed, err := httpx.ParseID(c.Path(name), notFound())
		if err != nil {
			return id.ID{}, nil, err
		}
		out = append(out, parsed)
	}
	return s.User.ID, out, nil
}

func (h *routes) list(c *httpx.Ctx) error {
	actorID, ids, err := h.ids(c, "workspace_id", "page_id")
	if err != nil {
		return err
	}
	items, err := h.store.List(c.Context(), ids[0], ids[1], actorID)
	if err != nil {
		return problem(err)
	}
	return c.OK(map[string]any{"items": items})
}

func (h *routes) versions(c *httpx.Ctx) error {
	actorID, ids, err := h.ids(c, "workspace_id", "page_id", "file_id")
	if err != nil {
		return err
	}
	items, err := h.store.Versions(c.Context(), ids[0], ids[1], ids[2], actorID)
	if err != nil {
		return problem(err)
	}
	return c.OK(map[string]any{"items": items})
}

func versionOf(c *httpx.Ctx) (uint64, error) {
	version, err := strconv.ParseUint(c.Path("version"), 10, 64)
	if err != nil {
		return 0, httpx.NewError(http.StatusBadRequest, "invalid_request", "Invalid request",
			"The request path is not valid for this endpoint.")
	}
	return version, nil
}

func (h *routes) downloadVersion(c *httpx.Ctx) error {
	version, err := versionOf(c)
	if err != nil {
		return err
	}
	actorID, ids, err := h.ids(c, "workspace_id", "page_id", "file_id")
	if err != nil {
		return err
	}
	download, err := h.store.DownloadVersion(c.Context(), ids[0], ids[1], ids[2], version, actorID)
	if err != nil {
		return problem(err)
	}
	return attachments.WriteDownload(c, download)
}

func (h *routes) restore(c *httpx.Ctx) error {
	version, err := versionOf(c)
	if err != nil {
		return err
	}
	var body struct {
		ExpectedVersion uint64 `json:"expected_version"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	actorID, ids, err := h.ids(c, "workspace_id", "page_id", "file_id")
	if err != nil {
		return err
	}
	file, err := h.store.Restore(c.Context(), ids[0], ids[1], ids[2], version, actorID, body.ExpectedVersion,
		c.RequestID())
	if err != nil {
		return problem(err)
	}
	return c.OK(file)
}
