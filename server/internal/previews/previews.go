// Package previews is the file previews of the fork (apps/server/src/previews, docs/file-previews.md): a playable
// MP4 and a poster of a video, a PDF of an office file. A file_previews row belongs to one stored file version: a
// blob of the attachment store (chat files) or a Drive blob, so every new version gets its own preview.
//
// An upload queues its preview in its own transaction (QueueIn); the file.preview job makes it, one at a time on
// all servers, at low priority. A preview that cannot be made is failed (the converter refused the file) or
// skipped (larger than this server converts, or the converter is not installed).
package previews

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	PreviewJob  = "file.preview"
	BackfillJob = "file.preview.backfill"
)

var (
	videoExtensions    = []string{"mov", "qt", "mp4", "m4v", "webm", "mkv", "avi", "3gp"}
	documentExtensions = []string{"xlsx", "xlsm", "xls", "csv", "tsv", "docx", "doc", "pptx", "ppt", "odt", "ods",
		"odp", "rtf"}
)

// JobKind is one preview at a time on all servers; two retries for storage outages.
func JobKind() jobs.JobKind {
	return jobs.NewJobKind(PreviewJob).WithConcurrencyLimit(1).
		WithRetryPolicy(3, []time.Duration{time.Minute, 10 * time.Minute})
}

// BackfillKind is the startup backfill of previews for older chat files.
func BackfillKind() jobs.JobKind {
	return jobs.NewJobKind(BackfillJob).WithConcurrencyLimit(1).WithRetryPolicy(3, []time.Duration{5 * time.Minute})
}

// Kind is video (a playable MP4 and a poster) or document (a PDF of an office file).
type Kind string

const (
	Video    Kind = "video"
	Document Kind = "document"
)

// Status of a preview: none (not asked for yet), pending, ready, failed, skipped.
type Status string

const (
	StatusNone    Status = "none"
	StatusPending Status = "pending"
	StatusReady   Status = "ready"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
)

func parseStatus(value string) Status {
	switch Status(value) {
	case StatusPending, StatusReady, StatusFailed, StatusSkipped:
		return Status(value)
	}
	return StatusNone
}

// FilePreview is the preview of a file. Its URLs are same-origin paths, set when that output exists.
type FilePreview struct {
	Kind      Kind    `json:"kind"`
	Status    Status  `json:"status"`
	PlayURL   *string `json:"play_url"`
	PosterURL *string `json:"poster_url"`
	PDFURL    *string `json:"pdf_url"`
}

// KindOf is the kind of preview a file gets, from its type and name; false for none.
func KindOf(mime, name string) (Kind, bool) {
	extension := extensionOf(name)
	if strings.HasPrefix(mime, "video/") {
		return Video, true
	}
	office := strings.HasPrefix(mime, "application/vnd.openxmlformats-officedocument.") ||
		strings.HasPrefix(mime, "application/vnd.oasis.opendocument.")
	switch mime {
	case "application/vnd.ms-excel", "application/msword", "application/vnd.ms-powerpoint", "text/csv",
		"text/tab-separated-values", "application/rtf":
		office = true
	}
	// Drive keeps the browser's type, which is empty (octet-stream) or vague for many files.
	unknown := mime == "application/octet-stream" || mime == "" || mime == "text/plain"
	if office || (unknown && contains(documentExtensions, extension)) {
		return Document, true
	}
	if unknown && contains(videoExtensions, extension) {
		return Video, true
	}
	return "", false
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func extensionOf(name string) string {
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return ""
	}
	return strings.ToLower(name[dot+1:])
}

// InputExtension is the file extension LibreOffice and ffmpeg read a source as.
func InputExtension(kind Kind, mime, name string) string {
	extension := extensionOf(name)
	if contains(videoExtensions, extension) || contains(documentExtensions, extension) {
		return extension
	}
	switch mime {
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "xlsx"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "docx"
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return "pptx"
	case "application/vnd.oasis.opendocument.spreadsheet":
		return "ods"
	case "application/vnd.oasis.opendocument.text":
		return "odt"
	case "application/vnd.oasis.opendocument.presentation":
		return "odp"
	case "application/vnd.ms-excel":
		return "xls"
	case "application/msword":
		return "doc"
	case "application/vnd.ms-powerpoint":
		return "ppt"
	case "text/csv":
		return "csv"
	case "text/tab-separated-values":
		return "tsv"
	}
	if kind == Video {
		switch mime {
		case "video/quicktime":
			return "mov"
		case "video/webm":
			return "webm"
		case "video/x-matroska":
			return "mkv"
		}
		return "mp4"
	}
	return "bin"
}

// Source is the stored file a preview is made of: a blob of the attachment store or a Drive blob.
type Source struct {
	ID    id.ID
	Drive bool
}

func Stored(blobID id.ID) Source    { return Source{ID: blobID} }
func DriveBlob(blobID id.ID) Source { return Source{ID: blobID, Drive: true} }
func (s Source) column() string {
	if s.Drive {
		return "drive_blob_id"
	}
	return "source_blob_id"
}

// QueueIn records a pending preview of source and queues its job in tx, unless the source has one already.
func QueueIn(ctx context.Context, tx *sql.Tx, workspaceID id.ID, source Source, kind Kind, now timestamp.Millis) error {
	previewID := id.New()
	column := source.column()
	result, err := tx.ExecContext(ctx, "INSERT INTO file_previews (id, workspace_id, "+column+", kind, status, "+
		"created_at, updated_at) VALUES ($1, $2, $3, $4, 'pending', $5, $5) ON CONFLICT ("+column+", kind) DO NOTHING",
		previewID, workspaceID, source.ID, string(kind), int64(now))
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil || inserted != 1 {
		return err
	}
	payload, _ := json.Marshal(map[string]string{"preview_id": previewID.String()})
	_, err = jobs.EnqueueIn(ctx, tx, jobs.NewJob(JobKind(), payload, now).WithWorkspace(workspaceID.String()).
		WithPriority(jobs.PriorityLow))
	return err
}

// Columns are the columns of a preview joined as pv (LEFT JOIN file_previews pv ON …), for Row.
const Columns = "pv.status AS preview_status, " +
	"EXISTS (SELECT 1 FROM file_preview_outputs po WHERE po.preview_id = pv.id AND po.role = 'play') AS preview_play, " +
	"EXISTS (SELECT 1 FROM file_preview_outputs po WHERE po.preview_id = pv.id AND po.role = 'poster') AS preview_poster, " +
	"EXISTS (SELECT 1 FROM file_preview_outputs po WHERE po.preview_id = pv.id AND po.role = 'pdf') AS preview_pdf"

// RowColumns are the scanned values of Columns.
type RowColumns struct {
	Status            sql.NullString
	Play, Poster, PDF db.Flag
}

// Dest is the scan destinations of Columns, in order.
func (r *RowColumns) Dest() []any { return []any{&r.Status, &r.Play, &r.Poster, &r.PDF} }

// FromRow is the preview of a file of type mime named name; nil for a file that gets no preview. base is the path
// that the output roles are appended to ({base}/play).
func FromRow(row RowColumns, mime, name, base string) *FilePreview {
	kind, ok := KindOf(mime, name)
	if !ok {
		return nil
	}
	status := StatusNone
	if row.Status.Valid {
		status = parseStatus(row.Status.String)
	}
	url := func(present db.Flag, role string) *string {
		if !present {
			return nil
		}
		value := base + "/" + role
		return &value
	}
	return &FilePreview{Kind: kind, Status: status, PlayURL: url(row.Play, "play"),
		PosterURL: url(row.Poster, "poster"), PDFURL: url(row.PDF, "pdf")}
}

// Output is a file a preview made: in the attachment store (StorageKey) or in the Drive bucket (ObjectKey).
type Output struct {
	StorageKey string
	ObjectKey  string
	MimeType   string
	SizeBytes  int64
}

// ErrNoOutput: the preview has no such output (or its blob is gone).
var ErrNoOutput = errors.New("preview output not found")

// OutputOf is the output role (play, poster, pdf) of the preview of source.
func OutputOf(ctx context.Context, q db.Querier, source Source, role string) (Output, error) {
	var objectKey, storageKey sql.NullString
	var sizeBytes sql.NullInt64
	var output Output
	err := q.QueryRowContext(ctx, "SELECT o.object_key, o.mime_type, o.size_bytes, b.storage_key FROM file_previews p "+
		"JOIN file_preview_outputs o ON o.preview_id = p.id "+
		"LEFT JOIN attachment_blobs b ON b.id = o.blob_id AND b.deleted_at IS NULL "+
		"WHERE p."+source.column()+" = $1 AND o.role = $2", source.ID, role).
		Scan(&objectKey, &output.MimeType, &sizeBytes, &storageKey)
	if errors.Is(err, sql.ErrNoRows) {
		return Output{}, ErrNoOutput
	}
	if err != nil {
		return Output{}, err
	}
	if objectKey.Valid {
		output.ObjectKey = objectKey.String
		return output, nil
	}
	if !storageKey.Valid {
		return Output{}, ErrNoOutput
	}
	output.StorageKey = storageKey.String
	output.SizeBytes = sizeBytes.Int64
	return output, nil
}
