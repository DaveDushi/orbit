package chat

// files.go: the files of chat messages. The bytes go through the shared upload
// service (size limits, content sniffing, per-workspace dedup, quarantine); a chat_message_files row is a
// message's reference to a blob. A file is uploaded first, and then it is its uploader's alone; the send of the
// message attaches it. From then on it is readable by everyone who can read the conversation.

import (
	"context"
	"database/sql"
	"errors"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/previews"
)

// maxMessageFiles is the files of one message (MAX_MESSAGE_FILES).
const maxMessageFiles = 10

const (
	filesListLimit = 100
	maxDimension   = 100_000
)

// Fork (S5b drive): the columns and sources of a chat file with its preview (repositories/chat/files.rs). A
// file's preview is the one of its blob and kind. A file larger than the chat limit goes to the conversation's
// Drive folder instead (browser to bucket), and a chat_drive_files row refers to it.
const (
	fileColumns = "f.id, f.workspace_id, f.message_id, f.file_name, f.mime_type, f.size_bytes, f.width, " +
		"f.height, EXISTS (SELECT 1 FROM attachment_blobs b WHERE b.id = f.blob_id AND b.deleted_at IS NOT NULL) " +
		"AS deleted, CAST(NULL AS TEXT) AS drive_node_id, " + voiceColumns
	// voiceColumns: a voice note's length and waveform (the uploader's), and what the chat.voice job made of it.
	voiceColumns = "f.voice_duration_ms, f.voice_waveform, vn.status AS voice_status, " +
		"vn.transcript AS voice_transcript, vn.language AS voice_language, vn.blob_id AS voice_copy, " +
		"vn.duration_ms AS voice_measured"
	fileFrom = "chat_message_files f LEFT JOIN file_previews pv ON pv.source_blob_id = f.blob_id " +
		"AND pv.kind = CASE WHEN f.mime_type LIKE 'video/%' THEN 'video' ELSE 'document' END " +
		"LEFT JOIN chat_voice_notes vn ON vn.source_blob_id = f.blob_id"
	// A file in Drive is deleted for chat once it is in the trash or deleted forever.
	driveFileColumns = "f.id, f.workspace_id, f.message_id, f.file_name, f.mime_type, f.size_bytes, " +
		"CAST(NULL AS BIGINT) AS width, CAST(NULL AS BIGINT) AS height, " +
		"(n.id IS NULL OR n.trashed_at IS NOT NULL) AS deleted, f.node_id AS drive_node_id, " +
		"CAST(NULL AS BIGINT) AS voice_duration_ms, CAST(NULL AS TEXT) AS voice_waveform, " +
		"CAST(NULL AS TEXT) AS voice_status, CAST(NULL AS TEXT) AS voice_transcript, " +
		"CAST(NULL AS TEXT) AS voice_language, CAST(NULL AS TEXT) AS voice_copy, CAST(NULL AS BIGINT) AS voice_measured"
	driveFileFrom = "chat_drive_files f LEFT JOIN drive_nodes n ON n.id = f.node_id " +
		"LEFT JOIN file_previews pv ON pv.drive_blob_id = n.blob_id"
)

func chatFileURL(workspaceID, fileID id.ID) string {
	return "/api/v1/workspaces/" + workspaceID.String() + "/chat/files/" + fileID.String()
}

// conversationReadable: c is a conversation that me (a membership of the file's workspace) can read. A guest
// reads no public channel, and nobody reads a direct message the guest can no longer reach.
func conversationReadable() string {
	return "((c.kind = 'public' AND me.role <> 'guest') " +
		"OR (EXISTS (SELECT 1 FROM chat_members cm WHERE cm.conversation_id = c.id AND cm.user_id = me.user_id) " +
		"AND " + reachableDm + "))"
}

// readableFile: the rows of f that $1 may open: its uploader while it waits for its message, then everyone who can
// read the conversation. Binds $1 (the actor), $2 (the file) and $3 (the workspace).
func readableFile() string {
	return "JOIN workspaces w ON w.id = f.workspace_id AND w.deleted_at IS NULL " +
		"JOIN memberships me ON me.workspace_id = f.workspace_id AND me.user_id = $1 " +
		"LEFT JOIN chat_conversations c ON c.id = f.conversation_id " +
		"WHERE f.id = $2 AND f.workspace_id = $3 AND ( " +
		"(f.message_id IS NULL AND f.uploaded_by = me.user_id) OR " + conversationReadable() + ")"
}

// scanFile reads one row of fileColumns or driveFileColumns followed by previews.Columns; it returns the
// message id (nil for an upload that waits for its message).
func scanFile(rows interface{ Scan(...any) error }) (ChatFileRecord, *id.ID, error) {
	var (
		file        ChatFileRecord
		workspaceID id.ID
		messageID   *id.ID
		deleted     db.Flag
		preview     previews.RowColumns
		voice       voiceRow
	)
	dest := []any{&file.ID, &workspaceID, &messageID, &file.FileName, &file.MimeType, &file.SizeBytes,
		&file.Width, &file.Height, &deleted, &file.DriveNodeID}
	dest = append(dest, voice.dest()...)
	if err := rows.Scan(append(dest, preview.Dest()...)...); err != nil {
		return file, nil, err
	}
	file.URL = chatFileURL(workspaceID, file.ID)
	file.Deleted = bool(deleted)
	file.Voice = voice.record(file.URL, file.MimeType)
	file.Preview = previews.FromRow(preview, file.MimeType, file.FileName, file.URL+"/preview")
	return file, messageID, nil
}

// loadFiles puts the files of each message into its record: one query per kind of file for the whole list.
func loadFiles(ctx context.Context, s *Store, q db.Querier, messages []MessageRecord) error {
	ids := make([]id.ID, len(messages))
	for i, message := range messages {
		ids[i] = message.ID
	}
	for _, source := range [][2]string{{fileColumns, fileFrom}, {driveFileColumns, driveFileFrom}} {
		if err := loadFilesFrom(ctx, s, q, messages, ids, source[0], source[1]); err != nil {
			return err
		}
	}
	return nil
}

func loadFilesFrom(ctx context.Context, s *Store, q db.Querier, messages []MessageRecord, ids []id.ID, columns,
	from string) error {
	rows, err := q.QueryContext(ctx, "SELECT "+columns+", "+previews.Columns+" FROM "+from+" WHERE f.message_id "+
		s.inIDs(1)+" ORDER BY f.created_at, f.id", idList(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		file, messageID, err := scanFile(rows)
		if err != nil {
			return err
		}
		if messageID == nil {
			continue
		}
		for i := range messages {
			if messages[i].ID == *messageID {
				messages[i].Attachments = append(messages[i].Attachments, file)
				break
			}
		}
	}
	return rows.Err()
}

// loadFile is one chat file with its preview, by id (no access check: the caller made or checked it).
func loadFile(ctx context.Context, q db.Querier, columns, from string, fileID id.ID) (ChatFileRecord, error) {
	file, _, err := scanFile(q.QueryRowContext(ctx, "SELECT "+columns+", "+previews.Columns+" FROM "+from+
		" WHERE f.id = $1", fileID))
	if errors.Is(err, sql.ErrNoRows) {
		return file, ErrNotFound
	}
	return file, err
}

// attachFiles attaches uploaded files to a new message. Each must be the author's own upload in the
// conversation's workspace that no message has yet; a file kept in Drive must be in the conversation's own Drive
// folder.
func attachFiles(ctx context.Context, s *Store, q db.Querier, message *MessageRecord, fileIDs []id.ID) error {
	if len(fileIDs) == 0 {
		return nil
	}
	var attached int64
	for _, target := range [][2]string{{"chat_message_files", ""}, {"chat_drive_files",
		" AND EXISTS (SELECT 1 FROM drive_nodes n WHERE n.id = chat_drive_files.node_id " +
			"AND n.chat_conversation_id = $2)"}} {
		result, err := q.ExecContext(ctx,
			"UPDATE "+target[0]+" SET message_id = $1, conversation_id = $2 "+
				"WHERE id "+s.inIDs(3)+" AND uploaded_by = $4 AND message_id IS NULL "+
				"AND workspace_id = (SELECT workspace_id FROM chat_conversations WHERE id = $5)"+target[1],
			message.ID, message.ConversationID, idList(fileIDs), message.AuthorID, message.ConversationID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		attached += count
	}
	if attached != int64(len(fileIDs)) {
		return invalid("file_ids")
	}
	return loadMessageFiles(ctx, s, q, message)
}

// copyFiles gives a forward the files of the message it copies: new rows that point at the same blobs (or Drive
// files), in the same order, so they are read with the access of the forward's own conversation and stay when the
// original goes. The forwarder is their uploader.
func copyFiles(ctx context.Context, s *Store, q db.Querier, source *MessageRecord, message *MessageRecord) error {
	if len(source.Attachments) == 0 {
		return nil
	}
	// New ids ascend, so `ORDER BY created_at, id` keeps the order of the original.
	for _, file := range source.Attachments {
		copy := "INSERT INTO chat_message_files (id, workspace_id, message_id, conversation_id, blob_id, " +
			"file_name, mime_type, size_bytes, width, height, uploaded_by, created_at, voice_duration_ms, " +
			"voice_waveform) SELECT $1, workspace_id, $2, $3, blob_id, file_name, mime_type, size_bytes, width, " +
			"height, $4, $5, voice_duration_ms, voice_waveform FROM chat_message_files WHERE id = $6 AND message_id = $7"
		inDrive := file.DriveNodeID != nil
		if !inDrive {
			// A Drive file whose node was deleted forever has no drive_node_id any more, but is still a Drive file.
			var count int64
			if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM chat_drive_files WHERE id = $1", file.ID).
				Scan(&count); err != nil {
				return err
			}
			inDrive = count > 0
		}
		if inDrive {
			copy = "INSERT INTO chat_drive_files (id, workspace_id, message_id, conversation_id, node_id, " +
				"file_name, mime_type, size_bytes, uploaded_by, created_at) " +
				"SELECT $1, workspace_id, $2, $3, node_id, file_name, mime_type, size_bytes, " +
				"$4, $5 FROM chat_drive_files WHERE id = $6 AND message_id = $7"
		}
		if _, err := q.ExecContext(ctx, copy, id.New(), message.ID, message.ConversationID, message.AuthorID,
			message.CreatedAt, file.ID, source.ID); err != nil {
			return err
		}
	}
	return loadMessageFiles(ctx, s, q, message)
}

func loadMessageFiles(ctx context.Context, s *Store, q db.Querier, message *MessageRecord) error {
	one := []MessageRecord{*message}
	if err := loadFiles(ctx, s, q, one); err != nil {
		return err
	}
	*message = one[0]
	return nil
}

// AuthorizeUpload succeeds for a member of the live workspace. Run before reading an upload body.
func (s *Store) AuthorizeUpload(ctx context.Context, workspaceID, actorID id.ID) error {
	_, err := loadActor(ctx, s.db.Pool(), workspaceID, actorID)
	return err
}

// dimension is a measure of the uploader in range, or nil.
func dimension(value *uint32) *int64 {
	if value == nil || *value < 1 || *value > maxDimension {
		return nil
	}
	v := int64(*value)
	return &v
}

// FinalizeFile turns a staged upload into a chat file that waits for its message. width and height are the
// uploader's measure of an image. The caller discards the staged upload when this fails.
func (s *Store) FinalizeFile(ctx context.Context, workspaceID, actorID id.ID, upload *files.StagedUpload, width,
	height *uint32) (ChatFileRecord, error) {
	return s.finalizeFile(ctx, workspaceID, actorID, upload, width, height, nil)
}

func (s *Store) finalizeFile(ctx context.Context, workspaceID, actorID id.ID, upload *files.StagedUpload, width,
	height *uint32, voice *VoiceUpload) (ChatFileRecord, error) {
	if upload.WorkspaceID != workspaceID || upload.OwnerID != actorID {
		return ChatFileRecord{}, ErrNotFound
	}
	finalization, err := s.uploads.BeginFinalization(ctx)
	if err != nil {
		return ChatFileRecord{}, err
	}
	defer finalization.Close()
	// Checked again in the transaction; here it keeps a refused request from storing its bytes.
	if _, err := loadActor(ctx, s.db.Pool(), workspaceID, actorID); err != nil {
		return ChatFileRecord{}, err
	}
	prepared, err := finalization.Prepare(ctx, upload)
	if err != nil {
		return ChatFileRecord{}, err
	}
	now, err := databaseNow(ctx, s.db)
	if err != nil {
		return ChatFileRecord{}, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return ChatFileRecord{}, err
	}
	defer tx.Rollback()
	if _, err := loadActor(ctx, tx, workspaceID, actorID); err != nil {
		return ChatFileRecord{}, err
	}
	blob, err := finalization.FinalizeBlobInTransaction(ctx, tx, prepared, now)
	if err != nil {
		return ChatFileRecord{}, err
	}
	fileID := id.New()
	size := int64(upload.SizeBytes)
	w, h := dimension(width), dimension(height)
	mimeType := upload.DetectedMediaType
	var voiceDuration *int64
	var voiceWaveform *string
	if voice != nil {
		mimeType, voiceDuration, voiceWaveform = voice.mimeType, &voice.DurationMs, &voice.waveform
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO chat_message_files (id, workspace_id, blob_id, file_name, mime_type, size_bytes, "+
			"width, height, uploaded_by, created_at, voice_duration_ms, voice_waveform) "+
			"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)",
		fileID, workspaceID, blob.ID, upload.DisplayName, mimeType, size, w, h, actorID, now, voiceDuration,
		voiceWaveform); err != nil {
		return ChatFileRecord{}, err
	}
	if voice != nil {
		if err := previews.QueueVoice(ctx, tx, workspaceID, blob.ID, now); err != nil {
			return ChatFileRecord{}, err
		}
	} else if kind, ok := previews.KindOf(upload.DetectedMediaType, upload.DisplayName); ok {
		if err := previews.QueueIn(ctx, tx, workspaceID, previews.Stored(blob.ID), kind, now); err != nil {
			return ChatFileRecord{}, err
		}
	}
	file, err := loadFile(ctx, tx, fileColumns, fileFrom, fileID)
	if err != nil {
		return ChatFileRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChatFileRecord{}, err
	}
	return file, nil
}

// AttachDriveUpload makes a big file that the actor just uploaded to a conversation's Drive folder a chat file
// that waits for its message (file_ids of the send). Only the uploader's own live file in a chat folder of a
// conversation they are a member of.
func (s *Store) AttachDriveUpload(ctx context.Context, workspaceID, actorID, nodeID id.ID) (ChatFileRecord, error) {
	now, err := databaseNow(ctx, s.db)
	if err != nil {
		return ChatFileRecord{}, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return ChatFileRecord{}, err
	}
	defer tx.Rollback()
	if _, err := loadActor(ctx, tx, workspaceID, actorID); err != nil {
		return ChatFileRecord{}, err
	}
	var (
		name string
		mime sql.NullString
		size sql.NullInt64
	)
	err = tx.QueryRowContext(ctx, "SELECT n.name, n.mime, n.size FROM drive_nodes n "+
		"WHERE n.id = $1 AND n.workspace_id = $2 AND n.kind = 'file' AND n.trashed_at IS NULL "+
		"AND n.created_by = $3 AND n.chat_conversation_id IS NOT NULL "+
		"AND EXISTS (SELECT 1 FROM chat_members m WHERE m.conversation_id = n.chat_conversation_id "+
		"AND m.user_id = $3)", nodeID, workspaceID, actorID).Scan(&name, &mime, &size)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatFileRecord{}, ErrNotFound
	}
	if err != nil {
		return ChatFileRecord{}, err
	}
	if !mime.Valid {
		mime.String = "application/octet-stream"
	}
	fileID := id.New()
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO chat_drive_files (id, workspace_id, node_id, file_name, mime_type, size_bytes, "+
			"uploaded_by, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)",
		fileID, workspaceID, nodeID, name, mime.String, size.Int64, actorID, now); err != nil {
		return ChatFileRecord{}, err
	}
	file, err := loadFile(ctx, tx, driveFileColumns, driveFileFrom, fileID)
	if err != nil {
		return ChatFileRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChatFileRecord{}, err
	}
	return file, nil
}

// FileSource is where the bytes of a chat file are, for a reader (ChatFileSource): in the attachment store
// (StorageKey) or in the Drive bucket (Drive; DriveBlobID and ObjectKey are nil once the Drive file is in the
// trash or gone).
type FileSource struct {
	Drive       bool
	BlobID      id.ID
	StorageKey  string
	DriveBlobID *id.ID
	ObjectKey   *string
	FileName    string
	MimeType    string
	SizeBytes   int64
	// An admin deleted the stored blob.
	Deleted bool
}

// FileSource is where a chat file's bytes are, for actorID: its uploader while it waits for its message, then
// everyone who can read the conversation.
func (s *Store) FileSource(ctx context.Context, workspaceID, actorID, fileID id.ID) (FileSource, error) {
	var (
		source    FileSource
		deletedAt *int64
	)
	err := s.db.Pool().QueryRowContext(ctx,
		"SELECT b.id AS blob_id, b.storage_key, b.deleted_at, f.mime_type, f.file_name, f.size_bytes "+
			"FROM chat_message_files f "+
			"JOIN attachment_blobs b ON b.id = f.blob_id AND b.workspace_id = f.workspace_id "+readableFile(),
		actorID, fileID, workspaceID).Scan(&source.BlobID, &source.StorageKey, &deletedAt, &source.MimeType,
		&source.FileName, &source.SizeBytes)
	if err == nil {
		source.Deleted = deletedAt != nil
		return source, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return source, err
	}
	source = FileSource{Drive: true}
	err = s.db.Pool().QueryRowContext(ctx,
		"SELECT f.file_name, f.mime_type, b.id AS blob_id, b.r2_key FROM chat_drive_files f "+
			"LEFT JOIN drive_nodes n ON n.id = f.node_id AND n.trashed_at IS NULL "+
			"LEFT JOIN drive_blobs b ON b.id = n.blob_id AND b.status = 'ready' "+readableFile(),
		actorID, fileID, workspaceID).Scan(&source.FileName, &source.MimeType, &source.DriveBlobID,
		&source.ObjectKey)
	if errors.Is(err, sql.ErrNoRows) {
		return source, ErrNotFound
	}
	return source, err
}

// DownloadFile opens a stored chat file for actorID (see FileSource). A file kept in Drive is ErrNotFound here:
// it is sent from the bucket.
func (s *Store) DownloadFile(ctx context.Context, workspaceID, actorID, fileID id.ID) (*files.BlobDownload, error) {
	source, err := s.FileSource(ctx, workspaceID, actorID, fileID)
	if err != nil {
		return nil, err
	}
	if source.Drive {
		return nil, ErrNotFound
	}
	return s.uploads.Download(ctx, func(context.Context) (files.AuthorizedAttachment, error) {
		return files.AuthorizedAttachment{StorageKey: source.StorageKey, MediaType: source.MimeType,
			DisplayName: source.FileName, Deleted: source.Deleted}, nil
	})
}

// previewSource is the stored version a chat file's preview is made of; false when its bytes are gone.
func (source FileSource) previewSource() (previews.Source, bool) {
	switch {
	case !source.Drive && !source.Deleted:
		return previews.Stored(source.BlobID), true
	case source.Drive && source.DriveBlobID != nil:
		return previews.DriveBlob(*source.DriveBlobID), true
	}
	return previews.Source{}, false
}

// FilePreview is the preview of a chat file actorID can open; with request, it queues it first when the file has
// none (a file from before previews). nil for a file that gets no preview.
func (s *Store) FilePreview(ctx context.Context, workspaceID, actorID, fileID id.ID, request bool) (*previews.FilePreview,
	error) {
	source, err := s.FileSource(ctx, workspaceID, actorID, fileID)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	columns, from := fileColumns, fileFrom
	if source.Drive {
		columns, from = driveFileColumns, driveFileFrom
	}
	file, err := loadFile(ctx, tx, columns, from, fileID)
	if err != nil {
		return nil, err
	}
	if blob, ok := source.previewSource(); request && ok && file.Preview != nil &&
		file.Preview.Status == previews.StatusNone {
		now, err := databaseNow(ctx, s.db)
		if err != nil {
			return nil, err
		}
		if err := previews.QueueIn(ctx, tx, workspaceID, blob, file.Preview.Kind, now); err != nil {
			return nil, err
		}
		if file, err = loadFile(ctx, tx, columns, from, fileID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return file.Preview, nil
}

// PreviewOutput is the preview output role (play, poster, pdf) of a chat file actorID can open, and the file's
// name.
func (s *Store) PreviewOutput(ctx context.Context, workspaceID, actorID, fileID id.ID, role string) (previews.Output,
	string, error) {
	source, err := s.FileSource(ctx, workspaceID, actorID, fileID)
	if err != nil {
		return previews.Output{}, "", err
	}
	blob, ok := source.previewSource()
	if !ok {
		return previews.Output{}, "", ErrNotFound
	}
	output, err := previews.OutputOf(ctx, s.db.Pool(), blob, role)
	if errors.Is(err, previews.ErrNoOutput) {
		return output, "", ErrNotFound
	}
	return output, source.FileName, err
}

// ListFiles is the messages of a conversation that have files, newest first.
func (s *Store) ListFiles(ctx context.Context, workspaceID, actorID, conversationID id.ID) ([]MessageRecord, error) {
	tx, err := s.db.Transaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := loadAccess(ctx, tx, workspaceID, actorID, conversationID); err != nil {
		return nil, err
	}
	return s.queryMessages(ctx, tx, messageSelect+" WHERE m.id IN (SELECT message_id FROM (SELECT message_id "+
		"FROM chat_message_files WHERE conversation_id = $1 UNION SELECT message_id FROM chat_drive_files "+
		"WHERE conversation_id = $1) files ORDER BY message_id DESC LIMIT $2) ORDER BY m.id DESC",
		conversationID, int64(filesListLimit))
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
