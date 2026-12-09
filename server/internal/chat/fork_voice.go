package chat

// Fork: voice notes (docs/chat-voice-notes.md). A voice note is a chat file recorded in the composer: an upload
// with ?voice_duration_ms= (and a small waveform) that must be audio of a recorder's format and at most
// previews.VoiceMaxBytes. Its chat_voice_notes row (one for each stored blob) gets an M4A copy and a transcript
// from the chat.voice job; when the job is done, VoiceReady shows them in the messages and gives a message for an
// agent to it.

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/attachments"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/previews"
)

// voiceWaveformLevels is the most levels a waveform has.
const voiceWaveformLevels = 64

// VoiceNoteRecord is a voice note: its length, waveform, what plays it and its transcript.
type VoiceNoteRecord struct {
	// The length that the server measured, else the uploader's.
	DurationMs int64 `json:"duration_ms"`
	// Up to 64 levels from 0 to 255, measured by the uploader.
	Waveform []int `json:"waveform"`
	// What players get: the M4A (AAC) copy when the server made one, else the recording. Every client plays it when
	// PlayMime is audio/mp4; a WebM or Ogg recording plays in browsers only until its copy is ready.
	PlayURL  string `json:"play_url"`
	PlayMime string `json:"play_mime"`
	// pending (being transcribed), ready, failed or skipped (this server has no transcriber).
	TranscriptStatus string  `json:"transcript_status"`
	Transcript       *string `json:"transcript"`
	// The language that the transcriber heard (ISO 639-1, like "en").
	Language *string `json:"language"`
}

// voiceRow is the voice columns of a file row (voiceColumns).
type voiceRow struct {
	duration, measured                     sql.NullInt64
	waveform, status, transcript, language sql.NullString
	copy                                   sql.NullString
}

func (v *voiceRow) dest() []any {
	return []any{&v.duration, &v.waveform, &v.status, &v.transcript, &v.language, &v.copy, &v.measured}
}

// record is the voice note of a file at url; nil when the file is no voice note.
func (v voiceRow) record(url, mimeType string) *VoiceNoteRecord {
	if !v.duration.Valid {
		return nil
	}
	record := &VoiceNoteRecord{DurationMs: v.duration.Int64, Waveform: DecodeWaveform(v.waveform.String),
		PlayURL: url, PlayMime: mimeType, TranscriptStatus: "pending"}
	if v.measured.Valid {
		record.DurationMs = v.measured.Int64
	}
	if v.copy.Valid {
		record.PlayURL, record.PlayMime = url+"/voice", previews.VoicePlayMime
	}
	if v.status.Valid {
		record.TranscriptStatus = v.status.String
	}
	if v.transcript.Valid {
		record.Transcript = &v.transcript.String
	}
	if v.language.Valid {
		record.Language = &v.language.String
	}
	return record
}

// DecodeWaveform is the levels of a stored waveform (base64url of one byte each); none for a bad value.
func DecodeWaveform(stored string) []int {
	raw, err := base64.RawURLEncoding.DecodeString(stored)
	if err != nil || len(raw) > voiceWaveformLevels {
		return []int{}
	}
	levels := make([]int, len(raw))
	for i, b := range raw {
		levels[i] = int(b)
	}
	return levels
}

// VoiceUpload is the uploader's measure of a voice note, checked.
type VoiceUpload struct {
	DurationMs int64
	waveform   string
	mimeType   string
}

var waveformPattern = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)

// ParseVoiceUpload reads voice_duration_ms and voice_waveform of the upload query; nil when it is no voice note.
func ParseVoiceUpload(query map[string][]string) (*VoiceUpload, error) {
	durations, waveforms := query["voice_duration_ms"], query["voice_waveform"]
	if len(durations) == 0 {
		if len(waveforms) > 0 {
			return nil, invalid("voice_duration_ms")
		}
		return nil, nil
	}
	if len(durations) > 1 || len(waveforms) > 1 {
		return nil, invalid("voice_duration_ms")
	}
	duration, problem := parseU64(durations[0])
	if problem != "" || duration < 1 || duration > previews.VoiceMaxMillis {
		return nil, invalid("voice_duration_ms")
	}
	voice := &VoiceUpload{DurationMs: int64(duration)}
	if len(waveforms) == 1 {
		voice.waveform = waveforms[0]
		raw, err := base64.RawURLEncoding.DecodeString(voice.waveform)
		if !waveformPattern.MatchString(voice.waveform) || err != nil || len(raw) > voiceWaveformLevels {
			return nil, invalid("voice_waveform")
		}
	}
	return voice, nil
}

// errNotVoice: the upload is not audio of a recorder's format.
var errNotVoice = errors.New("not a voice note")

// FinalizeVoiceNote is FinalizeFile for a voice note: the bytes must be audio of a recorder's format (checked on the
// bytes, not the client's type) and at most previews.VoiceMaxBytes. It queues the voice note's job.
func (s *Store) FinalizeVoiceNote(ctx context.Context, workspaceID, actorID id.ID, upload *files.StagedUpload,
	voice VoiceUpload) (ChatFileRecord, error) {
	mimeType, ok := previews.VoiceMime(upload.DetectedMediaType)
	if !ok || upload.SizeBytes > previews.VoiceMaxBytes {
		return ChatFileRecord{}, errNotVoice
	}
	voice.mimeType = mimeType
	return s.finalizeFile(ctx, workspaceID, actorID, upload, nil, nil, &voice)
}

// uploadVoiceNote is the upload route for a voice note.
func (h *routes) uploadVoiceNote(c *httpx.Ctx, k call, voice VoiceUpload) error {
	staged, err := attachments.StageSingleFile(c.Context(), h.store.uploads, c.R, k.workspaceID, k.actorID)
	switch {
	case errors.Is(err, attachments.ErrUploadTooLarge):
		return uploadTooLarge()
	case errors.Is(err, attachments.ErrInvalidMultipart):
		return httpx.NewError(http.StatusBadRequest, "invalid_multipart", "Invalid multipart upload",
			"The request must contain exactly one file field named \"file\".")
	case err != nil:
		return uploadProblem(err)
	}
	defer staged.Discard(c.Context())
	file, err := h.store.FinalizeVoiceNote(c.Context(), k.workspaceID, k.actorID, staged.Upload, voice)
	if errors.Is(err, errNotVoice) {
		return httpx.NewError(http.StatusUnprocessableEntity, "invalid_voice_note", "Invalid voice note",
			"A voice note must be an MP4 (AAC), WebM or Ogg recording of at most 10 MB.")
	}
	if err != nil {
		return problem(err)
	}
	staged.Complete()
	return c.Created(file)
}

// VoicePlaySource is where the M4A copy of a voice note is, for actorID (who may read the file).
func (s *Store) VoicePlaySource(ctx context.Context, workspaceID, actorID, fileID id.ID) (FileSource, error) {
	source, err := s.FileSource(ctx, workspaceID, actorID, fileID)
	if err != nil {
		return source, err
	}
	if source.Drive || source.Deleted {
		return source, ErrNotFound
	}
	var storageKey string
	var size int64
	err = s.db.Pool().QueryRowContext(ctx, "SELECT b.storage_key, b.byte_size FROM chat_voice_notes v "+
		"JOIN attachment_blobs b ON b.id = v.blob_id AND b.deleted_at IS NULL WHERE v.source_blob_id = $1",
		source.BlobID).Scan(&storageKey, &size)
	if errors.Is(err, sql.ErrNoRows) {
		return source, ErrNotFound
	}
	if err != nil {
		return source, err
	}
	source.StorageKey, source.MimeType, source.SizeBytes = storageKey, previews.VoicePlayMime, size
	source.FileName = strings.TrimSuffix(source.FileName, extensionOf(source.FileName)) + ".m4a"
	return source, nil
}

func extensionOf(name string) string {
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		return name[dot:]
	}
	return ""
}

// voicePlay is GET …/chat/files/{file_id}/voice: the M4A copy of a voice note (one Range is answered with 206).
func (h *routes) voicePlay(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	fileID, err := pathID(c, "file_id")
	if err != nil {
		return err
	}
	source, err := h.store.VoicePlaySource(c.Context(), k.workspaceID, k.actorID, fileID)
	if err != nil {
		return problem(err)
	}
	download, err := h.store.uploads.Download(c.Context(), func(context.Context) (files.AuthorizedAttachment, error) {
		return files.AuthorizedAttachment{StorageKey: source.StorageKey, MediaType: source.MimeType,
			DisplayName: source.FileName}, nil
	})
	if err != nil {
		return problem(err)
	}
	return attachments.WriteRangedDownload(c, download, uint64(max(source.SizeBytes, 0)))
}

// VoiceAgentMentions is the agents that a voice note's transcript names ("Donna, can you …"), among the agents its
// author may use in the workspace. The agent package sets it; without it a transcript starts no agent.
var VoiceAgentMentions = func(ctx context.Context, tx *sql.Tx, workspaceID, authorID id.ID, transcript string) ([]id.ID,
	error) {
	return nil, nil
}

// VoiceReady runs after the chat.voice job finished a blob: every message with that voice note shows its transcript
// and copy (message.updated), and a message whose transcript names an agent, and that is no agent's input yet,
// becomes one. Failures are logged: the transcript is stored, and the next read shows it.
func (s *Store) VoiceReady(ctx context.Context, workspaceID, blobID id.ID) {
	h := &routes{store: s, hub: live.Of(s.db)}
	_, _, err := publish(ctx, h, workspaceID, id.ID{}, func(ctx context.Context) (*Written[struct{}], error) {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		messageIDs, err := scanIDList(ctx, tx, "SELECT DISTINCT f.message_id FROM chat_message_files f "+
			"JOIN chat_messages m ON m.id = f.message_id AND m.deleted_at IS NULL "+
			"WHERE f.blob_id = $1 AND f.workspace_id = $2", blobID, workspaceID)
		if err != nil {
			return nil, err
		}
		var transcript sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT transcript FROM chat_voice_notes WHERE source_blob_id = $1",
			blobID).Scan(&transcript); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		e := &events{}
		for _, messageID := range messageIDs {
			message, err := s.loadMessage(ctx, tx, messageID)
			if err != nil {
				return nil, err
			}
			if message == nil {
				continue
			}
			e.conversation(message.ConversationID, MessageUpdated{Message: *message})
			if transcript.String != "" {
				if err := s.voiceAgentInput(ctx, tx, workspaceID, message, transcript.String); err != nil {
					return nil, err
				}
			}
		}
		return finish(ctx, tx, e, struct{}{})
	})
	if err != nil {
		slog.Warn("voice note ready", "error", err.Error(), "blob_id", blobID)
	}
}

// voiceAgentInput gives a voice note whose transcript names an agent to that agent, as a typed mention would.
func (s *Store) voiceAgentInput(ctx context.Context, tx *sql.Tx, workspaceID id.ID, message *MessageRecord,
	transcript string) error {
	var queued db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_inputs WHERE message_id = $1)",
		message.ID).Scan(&queued); err != nil {
		return err
	}
	if queued {
		return nil
	}
	agents, err := VoiceAgentMentions(ctx, tx, workspaceID, message.AuthorID, transcript)
	if err != nil || len(agents) == 0 {
		return err
	}
	var kind string
	if err := tx.QueryRowContext(ctx, "SELECT kind FROM chat_conversations WHERE id = $1", message.ConversationID).
		Scan(&kind); err != nil {
		return err
	}
	spoken := *message
	spoken.Mentions.UserIDs = slices.Concat(agents, message.Mentions.UserIDs)
	return RecordAgentInput(ctx, tx, AgentInput{WorkspaceID: workspaceID, ConversationID: message.ConversationID,
		IsDm: kind == string(KindDm), Message: &spoken, TypedByPerson: true})
}

func scanIDList(ctx context.Context, q db.Querier, query string, args ...any) ([]id.ID, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []id.ID
	for rows.Next() {
		var value id.ID
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		ids = append(ids, value)
	}
	return ids, rows.Err()
}
