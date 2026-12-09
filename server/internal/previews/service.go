package previews

// service.go: the file.preview job (previews/mod.rs PreviewService): makes a pending preview and stores its
// outputs where the source is: new blobs of the attachment store for a chat file, objects next to the file in the
// Drive bucket for a Drive file. Also the startup backfill of older chat files (file.preview.backfill).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// sourceURLLifetime is how long a Drive file's presigned URL stays valid for ffmpeg.
	sourceURLLifetime = 2 * time.Hour
	// sniffBytes is the bytes that the backfill reads to know a chat file's type.
	sniffBytes = 8 * 1024
)

// backfillExtensions: chat files stored as application/octet-stream before Orbit knew videos and office files by
// their bytes.
var backfillExtensions = []string{"mov", "qt", "mp4", "m4v", "webm", "mkv", "avi", "3gp", "xlsx", "xlsm", "xls",
	"csv", "tsv", "docx", "doc", "pptx", "ppt", "odt", "ods", "odp"}

// Buckets gives a workspace's Drive bucket (drive.Service; previews cannot import drive).
type Buckets interface {
	Bucket(workspaceID id.ID) (*files.S3Bucket, error)
}

// Service makes previews.
type Service struct {
	db       *db.Database
	uploads  *files.UploadService
	buckets  Buckets
	settings Settings
	// Fork: voice notes (voice.go).
	voiceDone func(ctx context.Context, workspaceID, blobID id.ID)
}

func NewService(database *db.Database, uploads *files.UploadService, buckets Buckets, settings Settings) *Service {
	return &Service{db: database, uploads: uploads, buckets: buckets, settings: settings}
}

// outcome is the end of one preview job: ready, failed or skipped with a detail.
type outcome struct {
	status string
	detail *string
}

func ready() outcome { return outcome{status: "ready"} }

func failedOutcome(detail string) outcome { return outcome{status: "failed", detail: &detail} }

func skipped(detail string) outcome { return outcome{status: "skipped", detail: &detail} }

// outcomeOf is a converter error: a missing tool skips the preview, a stopped job tries again later (error),
// anything else fails it.
func outcomeOf(err error) (outcome, error) {
	var tool *ToolError
	if !errors.As(err, &tool) {
		return outcome{}, err
	}
	switch tool.Kind {
	case "missing":
		return skipped(tool.Detail + " is not installed"), nil
	case "cancelled", "io":
		return outcome{}, tool
	}
	return failedOutcome(tool.Error()), nil
}

type pending struct {
	id, workspaceID id.ID
	source          Source
	kind            Kind
}

type sourceFile struct {
	name, mime string
	size       uint64
	// ownerID is the uploader, who owns the stored outputs of a chat file.
	ownerID id.ID
	// storageKey (attachment store) or objectKey (Drive bucket).
	storageKey, objectKey string
}

// Run makes a pending preview. A preview that is gone (its source was deleted) or done already is left as it is.
func (s *Service) Run(ctx context.Context, previewID id.ID) error {
	p, err := s.pending(ctx, previewID)
	if err != nil || p == nil {
		return err
	}
	source, err := s.source(ctx, p)
	if err != nil {
		return err
	}
	if source == nil {
		return s.finish(ctx, previewID, failedOutcome("the file is gone"))
	}
	directory := filepath.Join(os.TempDir(), "orbit-previews", previewID.String())
	_ = os.RemoveAll(directory)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	var result outcome
	if p.kind == Video {
		result, err = s.video(ctx, p, source, directory)
	} else {
		result, err = s.document(ctx, p, source, directory)
	}
	if err != nil {
		return err
	}
	if result.detail != nil {
		slog.Info("file preview not made", "preview_id", previewID, "status", result.status, "detail", *result.detail)
	}
	return s.finish(ctx, previewID, result)
}

// Fail marks a preview failed after its job's last try.
func (s *Service) Fail(ctx context.Context, previewID id.ID, detail string) error {
	return s.finish(ctx, previewID, failedOutcome(detail))
}

func (s *Service) video(ctx context.Context, p *pending, source *sourceFile, directory string) (outcome, error) {
	input, err := s.input(ctx, p, source, directory, Video, true)
	if err != nil {
		return outcome{}, err
	}
	facts, err := probe(ctx, s.settings, input)
	if err != nil {
		return outcomeOf(err)
	}
	result := ready()
	play := filepath.Join(directory, "play.mp4")
	tooLong := !facts.RemuxVideo() && facts.DurationSeconds != nil &&
		*facts.DurationSeconds > float64(s.settings.TranscodeMaxSeconds)
	if source.size > s.settings.TranscodeMaxBytes || tooLong {
		result = skipped("larger than this server converts")
	} else if err := transcode(ctx, s.settings, facts, input, play); err != nil {
		if result, err = outcomeOf(err); err != nil {
			return outcome{}, err
		}
	}
	made := result.status == "ready"
	posterPath := filepath.Join(directory, "poster.jpg")
	posterInput := input
	if made {
		posterInput = play
	}
	posterMade := true
	if err := poster(ctx, s.settings, posterInput, facts.DurationSeconds, posterPath); err != nil {
		var tool *ToolError
		if errors.As(err, &tool) && tool.Kind == "cancelled" {
			return outcome{}, err
		}
		posterMade = false
	}
	if made {
		failure, err := s.store(ctx, p, source, "play", play, "video/mp4")
		if err != nil {
			return outcome{}, err
		}
		if failure != nil {
			result = *failure
		}
	}
	if posterMade {
		if _, err := s.store(ctx, p, source, "poster", posterPath, "image/jpeg"); err != nil {
			return outcome{}, err
		}
	}
	return result, nil
}

func (s *Service) document(ctx context.Context, p *pending, source *sourceFile, directory string) (outcome, error) {
	if source.size > s.settings.DocumentMaxBytes {
		return skipped("larger than this server converts"), nil
	}
	if _, err := FindProgram(s.settings.Soffice); err != nil {
		return outcomeOf(err)
	}
	input, err := s.input(ctx, p, source, directory, Document, false)
	if err != nil {
		return outcome{}, err
	}
	pdf, err := documentToPDF(ctx, s.settings, directory, input)
	if err != nil {
		return outcomeOf(err)
	}
	failure, err := s.store(ctx, p, source, "pdf", pdf, "application/pdf")
	if err != nil {
		return outcome{}, err
	}
	if failure != nil {
		return *failure, nil
	}
	return ready(), nil
}

// input is the source for a converter: a local copy, or (for a Drive video, with urlOK) a presigned URL, so a large
// file is read as a stream and never copied to this server.
func (s *Service) input(ctx context.Context, p *pending, source *sourceFile, directory string, kind Kind,
	urlOK bool) (string, error) {
	path := filepath.Join(directory, "input."+InputExtension(kind, source.mime, source.name))
	if source.objectKey == "" {
		reader, err := s.uploads.OpenBlob(ctx, source.storageKey)
		if err != nil {
			return "", err
		}
		defer reader.Close()
		file, err := os.Create(path)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(file, reader); err != nil {
			file.Close()
			return "", err
		}
		return path, file.Close()
	}
	bucket, err := s.buckets.Bucket(p.workspaceID)
	if err != nil {
		return "", err
	}
	if urlOK {
		return bucket.PresignGet(source.objectKey, sourceURLLifetime, "")
	}
	found, err := bucket.GetToFile(ctx, source.objectKey, path)
	if err != nil {
		return "", err
	}
	if !found {
		return "", errors.New("the Drive object is gone")
	}
	return path, nil
}

// store keeps an output where the source is. It returns the outcome when the output cannot be kept (larger than
// the upload limit, over the workspace's storage quota).
func (s *Service) store(ctx context.Context, p *pending, source *sourceFile, role, path, mime string) (*outcome,
	error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	size := info.Size()
	extension := strings.TrimPrefix(filepath.Ext(path), ".")
	if source.objectKey != "" {
		objectKey := source.objectKey + "." + role + "." + extension
		bucket, err := s.buckets.Bucket(p.workspaceID)
		if err != nil {
			return nil, err
		}
		if err := bucket.PutFile(ctx, objectKey, path); err != nil {
			return nil, err
		}
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "INSERT INTO file_preview_outputs (preview_id, role, object_key, mime_type, "+
			"size_bytes) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (preview_id, role) DO NOTHING",
			p.id, role, objectKey, mime, size); err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	staged, err := s.uploads.StageOriginal(ctx, p.workspaceID, source.ownerID, role+"."+extension, file)
	var fileTooLarge *files.FileTooLargeError
	var requestTooLarge *files.RequestTooLargeError
	if errors.As(err, &fileTooLarge) || errors.As(err, &requestTooLarge) {
		failure := failedOutcome("the preview is larger than the upload limit")
		return &failure, nil
	}
	if err != nil {
		return nil, err
	}
	stored := func() error {
		finalization, err := s.uploads.BeginFinalization(ctx)
		if err != nil {
			return err
		}
		defer finalization.Close()
		prepared, err := finalization.Prepare(ctx, staged)
		if err != nil {
			return err
		}
		now, err := databaseNow(ctx, s.db)
		if err != nil {
			return err
		}
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		blob, err := finalization.FinalizeBlobInTransaction(ctx, tx, prepared, now)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO file_preview_outputs (preview_id, role, blob_id, mime_type, "+
			"size_bytes) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (preview_id, role) DO NOTHING",
			p.id, role, blob.ID, staged.DetectedMediaType, size); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if stored == nil {
		return nil, nil
	}
	_ = s.uploads.Discard(ctx, staged)
	var quota *files.StorageQuotaExceededError
	if errors.As(stored, &quota) {
		failure := failedOutcome("the workspace storage is full")
		return &failure, nil
	}
	return nil, stored
}

func (s *Service) pending(ctx context.Context, previewID id.ID) (*pending, error) {
	var (
		p                   = pending{id: previewID}
		sourceBlob, driveID sql.NullString
		kind                string
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT workspace_id, source_blob_id, drive_blob_id, kind FROM "+
		"file_previews WHERE id = $1 AND status = 'pending'", previewID).Scan(&p.workspaceID, &sourceBlob, &driveID,
		&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	switch {
	case sourceBlob.Valid:
		blob, err := id.Parse(sourceBlob.String)
		if err != nil {
			return nil, err
		}
		p.source = Stored(blob)
	case driveID.Valid:
		blob, err := id.Parse(driveID.String)
		if err != nil {
			return nil, err
		}
		p.source = DriveBlob(blob)
	default:
		return nil, nil
	}
	p.kind = Document
	if kind == "video" {
		p.kind = Video
	}
	return &p, nil
}

func (s *Service) source(ctx context.Context, p *pending) (*sourceFile, error) {
	var file sourceFile
	var size int64
	if !p.source.Drive {
		err := s.db.Pool().QueryRowContext(ctx, "SELECT b.storage_key, b.byte_size, f.file_name, f.mime_type, "+
			"f.uploaded_by FROM attachment_blobs b JOIN chat_message_files f ON f.blob_id = b.id "+
			"WHERE b.id = $1 AND b.deleted_at IS NULL ORDER BY f.created_at LIMIT 1", p.source.ID).
			Scan(&file.storageKey, &size, &file.name, &file.mime, &file.ownerID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		file.size = uint64(max(size, 0))
		return &file, nil
	}
	var createdBy sql.NullString
	err := s.db.Pool().QueryRowContext(ctx, "SELECT b.r2_key, b.size, b.mime, n.name, b.created_by FROM drive_blobs b "+
		"JOIN drive_nodes n ON n.blob_id = b.id WHERE b.id = $1 AND b.status = 'ready' LIMIT 1", p.source.ID).
		Scan(&file.objectKey, &size, &file.mime, &file.name, &createdBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file.size = uint64(max(size, 0))
	file.ownerID = id.New()
	if createdBy.Valid {
		if file.ownerID, err = id.Parse(createdBy.String); err != nil {
			return nil, err
		}
	}
	return &file, nil
}

func (s *Service) finish(ctx context.Context, previewID id.ID, result outcome) error {
	now, err := databaseNow(ctx, s.db)
	if err != nil {
		return err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var detail *string
	if result.detail != nil {
		text := *result.detail
		if utf8.RuneCountInString(text) > 500 {
			text = string([]rune(text)[:500])
		}
		detail = &text
	}
	if _, err := tx.ExecContext(ctx, "UPDATE file_previews SET status = $1, detail = $2, updated_at = $3 "+
		"WHERE id = $4 AND status = 'pending'", result.status, detail, int64(now), previewID); err != nil {
		return err
	}
	return tx.Commit()
}

// Backfill fixes chat files that were stored as application/octet-stream before Orbit knew videos and office
// files by their bytes, and queues a preview for every chat video that has none. Runs at every start; it does
// nothing the second time.
func (s *Service) Backfill(ctx context.Context) (fixed, queued int64, err error) {
	type candidate struct{ id, name, storageKey string }
	var candidates []candidate
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT f.id, f.file_name, b.storage_key FROM chat_message_files f "+
		"JOIN attachment_blobs b ON b.id = f.blob_id AND b.deleted_at IS NULL "+
		"WHERE f.mime_type = 'application/octet-stream' ORDER BY f.created_at")
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.name, &c.storageKey); err != nil {
			rows.Close()
			return 0, 0, err
		}
		candidates = append(candidates, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	for _, c := range candidates {
		if !contains(backfillExtensions, extensionOf(c.name)) {
			continue
		}
		head, err := s.head(ctx, c.storageKey)
		if err != nil {
			slog.Warn("a chat file could not be read to find its type", "error", err)
			continue
		}
		detected := files.DetectMediaTypeNamed(head, c.name)
		if detected == "application/octet-stream" {
			continue
		}
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return fixed, queued, err
		}
		result, err := tx.ExecContext(ctx, "UPDATE chat_message_files SET mime_type = $1 WHERE id = $2 "+
			"AND mime_type = 'application/octet-stream'", detected, c.id)
		if err != nil {
			tx.Rollback()
			return fixed, queued, err
		}
		changed, _ := result.RowsAffected()
		if err := tx.Commit(); err != nil {
			return fixed, queued, err
		}
		fixed += changed
	}
	type video struct{ workspaceID, blobID id.ID }
	var videos []video
	rows, err = s.db.Pool().QueryContext(ctx, "SELECT DISTINCT f.workspace_id, f.blob_id FROM chat_message_files f "+
		"JOIN attachment_blobs b ON b.id = f.blob_id AND b.deleted_at IS NULL "+
		"WHERE f.message_id IS NOT NULL AND f.mime_type LIKE 'video/%' "+
		"AND NOT EXISTS (SELECT 1 FROM file_previews p WHERE p.source_blob_id = f.blob_id AND p.kind = 'video')")
	if err != nil {
		return fixed, queued, err
	}
	for rows.Next() {
		var v video
		if err := rows.Scan(&v.workspaceID, &v.blobID); err != nil {
			rows.Close()
			return fixed, queued, err
		}
		videos = append(videos, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fixed, queued, err
	}
	for _, v := range videos {
		now, err := databaseNow(ctx, s.db)
		if err != nil {
			return fixed, queued, err
		}
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return fixed, queued, err
		}
		if err := QueueIn(ctx, tx, v.workspaceID, Stored(v.blobID), Video, now); err != nil {
			tx.Rollback()
			return fixed, queued, err
		}
		if err := tx.Commit(); err != nil {
			return fixed, queued, err
		}
		queued++
	}
	if fixed > 0 || queued > 0 {
		slog.Info("chat file types fixed and video previews queued", "fixed", fixed, "queued", queued)
	}
	return fixed, queued, nil
}

func (s *Service) head(ctx context.Context, storageKey string) ([]byte, error) {
	reader, err := s.uploads.OpenBlob(ctx, storageKey)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, sniffBytes))
}

// QueueBackfill queues the backfill once per start, unless one waits already.
func QueueBackfill(ctx context.Context, database *db.Database, store *jobs.JobStore) error {
	var waiting int64
	if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM jobs WHERE kind = $1 "+
		"AND state IN ('queued', 'running')", BackfillJob).Scan(&waiting); err != nil {
		return err
	}
	if waiting > 0 {
		return nil
	}
	now, err := databaseNow(ctx, database)
	if err != nil {
		return err
	}
	_, err = store.Enqueue(ctx, jobs.NewJob(BackfillKind(), json.RawMessage("{}"), now).WithPriority(jobs.PriorityLow))
	return err
}

// Handlers are the job handlers of file.preview and file.preview.backfill.
func (s *Service) PreviewHandler(ctx context.Context, job jobs.JobContext) error {
	var payload struct {
		PreviewID string `json:"preview_id"`
	}
	_ = json.Unmarshal(job.Job.Payload, &payload)
	previewID, err := id.Parse(payload.PreviewID)
	if err != nil {
		return jobs.Permanent("invalid file.preview payload")
	}
	err = s.Run(ctx, previewID)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return jobs.Retryable("file preview stopped")
	}
	slog.Warn("file preview failed", "error", err, "preview_id", previewID)
	if job.Claim.Attempt >= job.Job.MaxAttempts {
		if failErr := s.Fail(ctx, previewID, err.Error()); failErr != nil {
			return jobs.Retryable(failErr.Error())
		}
		return jobs.Permanent(err.Error())
	}
	return jobs.Retryable(err.Error())
}

func (s *Service) BackfillHandler(ctx context.Context, _ jobs.JobContext) error {
	if _, _, err := s.Backfill(ctx); err != nil {
		return jobs.Retryable("file preview backfill: " + err.Error())
	}
	return nil
}

// databaseNow is the database clock, so all servers agree.
func databaseNow(ctx context.Context, database *db.Database) (timestamp.Millis, error) {
	query := "SELECT CAST(strftime('%s', 'now') AS INTEGER) * 1000 + " +
		"CAST(substr(strftime('%f', 'now'), 4, 3) AS INTEGER)"
	if database.Backend() == db.Postgres {
		query = "SELECT (EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT"
	}
	var millis int64
	err := database.Pool().QueryRowContext(ctx, query).Scan(&millis)
	return timestamp.Millis(millis), err
}
