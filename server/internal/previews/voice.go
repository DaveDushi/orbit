package previews

// voice.go: the chat.voice job of voice notes (docs/chat-voice-notes.md). For each stored recording it measures the
// length, makes an M4A (AAC) copy when the original is not AAC (iPhones cannot play WebM, Ogg or Chrome's Opus in
// MP4), and transcribes
// it with whisper.cpp on this server (no outside service). A chat_voice_notes row holds the result; VoiceDone tells
// chat, which shows the transcript and gives the message to an agent that waits for it.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	VoiceJob = "chat.voice"
	// VoiceMaxBytes is the largest voice note a chat upload takes (5 minutes of AAC at 128 kbit/s is about 5 MB).
	VoiceMaxBytes = 10 * mib
	// VoiceMaxMillis is the longest voice note: 5 minutes, and a few seconds for the recorder's stop.
	VoiceMaxMillis = 305_000
	// VoicePlayMime is the type of every copy the job makes.
	VoicePlayMime = "audio/mp4"
	// voiceTranscriptChars is the longest transcript kept (the column's CHECK).
	voiceTranscriptChars = 20_000
	voiceDecodeTimeout   = 5 * time.Minute
)

// VoiceMimes are the stored types a voice note may have: the recorders' formats (MediaRecorder: MP4/AAC, WebM or
// Ogg with Opus; the iPhone app: M4A).
var VoiceMimes = []string{"audio/mp4", "audio/webm", "audio/ogg"}

// VoiceMime is the type a voice note is stored as, from the type its bytes were detected as: an MP4 or WebM of
// sound only is detected as a video. False for a type that is no voice note.
func VoiceMime(detected string) (string, bool) {
	switch detected {
	case "audio/mp4", "video/mp4":
		return "audio/mp4", true
	case "audio/webm", "video/webm":
		return "audio/webm", true
	case "audio/ogg":
		return "audio/ogg", true
	}
	return "", false
}

// VoiceJobKind is one voice note at a time on all servers, apart from the file previews (a long video does not
// hold up transcripts); two retries for storage outages.
func VoiceJobKind() jobs.JobKind {
	return jobs.NewJobKind(VoiceJob).WithConcurrencyLimit(1).
		WithRetryPolicy(3, []time.Duration{30 * time.Second, 5 * time.Minute})
}

// WithVoiceDone sets what runs after the job finished a voice note (also when it failed): chat publishes the
// changed messages and queues them for agents.
func (s *Service) WithVoiceDone(done func(ctx context.Context, workspaceID, blobID id.ID)) *Service {
	s.voiceDone = done
	return s
}

// QueueVoice records a pending voice note of a stored blob and queues its job in tx, unless the blob has one.
func QueueVoice(ctx context.Context, tx *sql.Tx, workspaceID, blobID id.ID, now timestamp.Millis) error {
	result, err := tx.ExecContext(ctx, "INSERT INTO chat_voice_notes (source_blob_id, workspace_id, status, "+
		"created_at, updated_at) VALUES ($1, $2, 'pending', $3, $3) ON CONFLICT (source_blob_id) DO NOTHING",
		blobID, workspaceID, int64(now))
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil || inserted != 1 {
		return err
	}
	payload, _ := json.Marshal(map[string]string{"blob_id": blobID.String()})
	_, err = jobs.EnqueueIn(ctx, tx, jobs.NewJob(VoiceJobKind(), payload, now).WithWorkspace(workspaceID.String()))
	return err
}

// voiceResult is what the job made of a voice note.
type voiceResult struct {
	status     string
	transcript *string
	language   *string
	durationMs *int64
	detail     *string
}

// VoiceHandler is the handler of chat.voice.
func (s *Service) VoiceHandler(ctx context.Context, job jobs.JobContext) error {
	var payload struct {
		BlobID string `json:"blob_id"`
	}
	_ = json.Unmarshal(job.Job.Payload, &payload)
	blobID, err := id.Parse(payload.BlobID)
	if err != nil {
		return jobs.Permanent("invalid chat.voice payload")
	}
	err = s.RunVoice(ctx, blobID)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return jobs.Retryable("voice note stopped")
	}
	slog.Warn("voice note failed", "error", err, "blob_id", blobID)
	if job.Claim.Attempt >= job.Job.MaxAttempts {
		detail := err.Error()
		if finishErr := s.finishVoice(ctx, blobID, voiceResult{status: "failed", detail: &detail}); finishErr != nil {
			return jobs.Retryable(finishErr.Error())
		}
		return jobs.Permanent(err.Error())
	}
	return jobs.Retryable(err.Error())
}

// RunVoice makes a pending voice note's copy and transcript. A note that is done already is left as it is.
func (s *Service) RunVoice(ctx context.Context, blobID id.ID) error {
	var (
		workspaceID          id.ID
		storageKey, mimeType string
		ownerID              id.ID
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT v.workspace_id, b.storage_key, f.mime_type, f.uploaded_by "+
		"FROM chat_voice_notes v JOIN attachment_blobs b ON b.id = v.source_blob_id AND b.deleted_at IS NULL "+
		"JOIN chat_message_files f ON f.blob_id = v.source_blob_id "+
		"WHERE v.source_blob_id = $1 AND v.status = 'pending' ORDER BY f.created_at LIMIT 1", blobID).
		Scan(&workspaceID, &storageKey, &mimeType, &ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		gone := "the file is gone"
		return s.finishVoice(ctx, blobID, voiceResult{status: "failed", detail: &gone})
	}
	if err != nil {
		return err
	}
	directory := filepath.Join(os.TempDir(), "orbit-voice", blobID.String())
	_ = os.RemoveAll(directory)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	input := filepath.Join(directory, "input."+voiceExtension(mimeType))
	if err := s.copyBlob(ctx, storageKey, input); err != nil {
		return err
	}
	result, err := s.voice(ctx, workspaceID, ownerID, blobID, mimeType, input, directory)
	if err != nil {
		return err
	}
	if result.detail != nil {
		slog.Info("voice note transcript not made", "blob_id", blobID, "status", result.status, "detail", *result.detail)
	}
	if err := s.finishVoice(ctx, blobID, result); err != nil {
		return err
	}
	if s.voiceDone != nil {
		s.voiceDone(ctx, workspaceID, blobID)
	}
	return nil
}

func (s *Service) voice(ctx context.Context, workspaceID, ownerID, blobID id.ID, mimeType, input,
	directory string) (voiceResult, error) {
	wav := filepath.Join(directory, "speech.wav")
	if err := decodeSpeech(ctx, s.settings, input, wav); err != nil {
		result, err := outcomeOf(err)
		return voiceResult{status: result.status, detail: result.detail}, err
	}
	info, err := os.Stat(wav)
	if err != nil {
		return voiceResult{}, err
	}
	duration := WavMillis(info.Size())
	if duration > VoiceMaxMillis+30_000 {
		long := "longer than a voice note may be"
		return voiceResult{status: "failed", detail: &long, durationMs: &duration}, nil
	}
	// Chrome's "audio/mp4" is Opus in MP4: the codec decides, not the type.
	if mimeType != VoicePlayMime || audioCodec(ctx, s.settings, input) != "aac" {
		play := filepath.Join(directory, "play.m4a")
		if err := encodePlayCopy(ctx, s.settings, input, play); err != nil {
			if _, err := outcomeOf(err); err != nil {
				return voiceResult{}, err
			}
			slog.Warn("voice note copy not made", "blob_id", blobID, "error", err)
		} else if err := s.storeVoiceCopy(ctx, workspaceID, ownerID, blobID, play); err != nil {
			return voiceResult{}, err
		}
	}
	text, language, err := transcribe(ctx, s.settings, wav, directory)
	if err != nil {
		result, err := outcomeOf(err)
		return voiceResult{status: result.status, detail: result.detail, durationMs: &duration}, err
	}
	return voiceResult{status: "ready", transcript: &text, language: language, durationMs: &duration}, nil
}

func voiceExtension(mimeType string) string {
	switch mimeType {
	case "audio/webm":
		return "webm"
	case "audio/ogg":
		return "ogg"
	}
	return "m4a"
}

// WavMillis is the length of 16 kHz mono 16-bit PCM in a WAV file of size bytes (a 44-byte header).
func WavMillis(size int64) int64 {
	return max(size-44, 0) * 1000 / (16_000 * 2)
}

// decodeSpeech writes input as the WAV whisper.cpp reads: 16 kHz, mono, 16-bit, with a plain 44-byte header.
func decodeSpeech(ctx context.Context, settings Settings, input, output string) error {
	program, err := FindProgram(settings.FFmpeg)
	if err != nil {
		return err
	}
	_, err = run(ctx, nice(program, "-nostdin", "-hide_banner", "-nostats", "-loglevel", "error",
		"-protocol_whitelist", "file", "-format_whitelist", formats, "-i", input, "-map", "0:a:0", "-vn", "-sn",
		"-dn", "-map_metadata", "-1", "-fflags", "+bitexact", "-flags:a", "+bitexact", "-ac", "1", "-ar", "16000",
		"-c:a", "pcm_s16le", "-threads", "1", "-f", "wav", "-y", output), voiceDecodeTimeout)
	return err
}

// audioCodec is the codec of the first audio stream (ffprobe's name, like aac or opus); "" when it cannot be read.
func audioCodec(ctx context.Context, settings Settings, input string) string {
	program, err := FindProgram(settings.FFprobe)
	if err != nil {
		return ""
	}
	output, err := run(ctx, nice(program, "-v", "error", "-protocol_whitelist", "file", "-format_whitelist", formats,
		"-select_streams", "a:0", "-show_entries", "stream=codec_name", "-of", "csv=p=0", input), probeTimeout)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// PlayCopyArgs are the ffmpeg arguments of a voice note's M4A copy (AAC, mono, 64 kbit/s, ipod muxer: the M4A
// brand, so the upload service detects it as audio/mp4).
func PlayCopyArgs(input, output string) []string {
	return []string{"-nostdin", "-hide_banner", "-nostats", "-loglevel", "error", "-protocol_whitelist", "file",
		"-format_whitelist", formats, "-i", input, "-map", "0:a:0", "-vn", "-sn", "-dn", "-map_metadata", "-1",
		"-c:a", "aac", "-b:a", "64k", "-ac", "1", "-threads", "1", "-movflags", "+faststart", "-f", "ipod", "-y",
		output}
}

func encodePlayCopy(ctx context.Context, settings Settings, input, output string) error {
	program, err := FindProgram(settings.FFmpeg)
	if err != nil {
		return err
	}
	_, err = run(ctx, nice(program, PlayCopyArgs(input, output)...), voiceDecodeTimeout)
	return err
}

// WhisperArgs are the whisper.cpp arguments: any language, plain text without timestamps, a JSON file at
// <prefix>.json.
func WhisperArgs(settings Settings, wav, prefix string) []string {
	return []string{"-m", settings.WhisperModel, "-f", wav, "-l", "auto", "-t",
		strconv.FormatUint(uint64(settings.WhisperThreads), 10), "-nt", "-np", "-oj", "-of", prefix}
}

func transcribe(ctx context.Context, settings Settings, wav, directory string) (string, *string, error) {
	program, err := FindProgram(settings.Whisper)
	if err != nil {
		return "", nil, err
	}
	if info, err := os.Stat(settings.WhisperModel); err != nil || !info.Mode().IsRegular() {
		return "", nil, &ToolError{Kind: "missing", Detail: "the speech model " + settings.WhisperModel}
	}
	prefix := filepath.Join(directory, "transcript")
	if _, err := run(ctx, nice(program, WhisperArgs(settings, wav, prefix)...), settings.WhisperTimeout); err != nil {
		return "", nil, err
	}
	data, err := os.ReadFile(prefix + ".json")
	if err != nil {
		return "", nil, failed("whisper wrote no transcript")
	}
	return ParseWhisper(data)
}

// noise is what whisper writes for silence and sounds: [BLANK_AUDIO], (music), [ Silence ].
var noise = regexp.MustCompile(`\[[^\]]*\]|\((?:music|silence|applause|laughter|inaudible|blank_audio)[^)]*\)`)

// ParseWhisper reads whisper.cpp's JSON (-oj): the text of its segments, without noise marks, and the language it
// found.
func ParseWhisper(data []byte) (string, *string, error) {
	var output struct {
		Result struct {
			Language string `json:"language"`
		} `json:"result"`
		Transcription []struct {
			Text string `json:"text"`
		} `json:"transcription"`
	}
	if err := json.Unmarshal(data, &output); err != nil {
		return "", nil, failed("unreadable whisper output: " + err.Error())
	}
	var text strings.Builder
	for _, segment := range output.Transcription {
		text.WriteString(segment.Text)
		text.WriteByte(' ')
	}
	clean := strings.Join(strings.Fields(noise.ReplaceAllStringFunc(text.String(), func(string) string { return " " })), " ")
	clean = strings.ToValidUTF8(clean, "")
	if utf8.RuneCountInString(clean) > voiceTranscriptChars {
		clean = string([]rune(clean)[:voiceTranscriptChars])
	}
	var language *string
	if code := output.Result.Language; code != "" && len(code) <= 16 {
		language = &code
	}
	return clean, language, nil
}

func (s *Service) copyBlob(ctx context.Context, storageKey, path string) error {
	reader, err := s.uploads.OpenBlob(ctx, storageKey)
	if err != nil {
		return err
	}
	defer reader.Close()
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := file.ReadFrom(reader); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// storeVoiceCopy stores the M4A copy as a blob of the workspace (its uploader is the note's) and refers to it from
// the voice note in the same transaction, so reconcile never sees it without a reference. A copy that the storage
// refuses (quota) is left out: the original still plays in browsers.
func (s *Service) storeVoiceCopy(ctx context.Context, workspaceID, ownerID, blobID id.ID, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	staged, err := s.uploads.StageOriginal(ctx, workspaceID, ownerID, "voice-note.m4a", file)
	var fileTooLarge *files.FileTooLargeError
	var requestTooLarge *files.RequestTooLargeError
	if errors.As(err, &fileTooLarge) || errors.As(err, &requestTooLarge) {
		return nil
	}
	if err != nil {
		return err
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
		if _, err := tx.ExecContext(ctx, "UPDATE chat_voice_notes SET blob_id = $1, updated_at = $2 "+
			"WHERE source_blob_id = $3", blob.ID, int64(now), blobID); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if stored == nil {
		return nil
	}
	_ = s.uploads.Discard(ctx, staged)
	var quota *files.StorageQuotaExceededError
	if errors.As(stored, &quota) {
		slog.Info("voice note copy not stored: the workspace storage is full", "blob_id", blobID)
		return nil
	}
	return stored
}

func (s *Service) finishVoice(ctx context.Context, blobID id.ID, result voiceResult) error {
	now, err := databaseNow(ctx, s.db)
	if err != nil {
		return err
	}
	var detail *string
	if result.detail != nil {
		text := *result.detail
		if utf8.RuneCountInString(text) > 500 {
			text = string([]rune(text)[:500])
		}
		detail = &text
	}
	// One statement: no read before the write.
	_, err = s.db.Pool().ExecContext(ctx, "UPDATE chat_voice_notes SET status = $1, transcript = $2, language = $3, "+
		"duration_ms = $4, detail = $5, updated_at = $6 WHERE source_blob_id = $7 AND status = 'pending'",
		result.status, result.transcript, result.language, result.durationMs, detail, int64(now), blobID)
	return err
}

// VoiceSettingsReady says whether this server can transcribe (the program and the model are there); for logs.
func VoiceSettingsReady(settings Settings) bool {
	if _, err := FindProgram(settings.Whisper); err != nil {
		return false
	}
	info, err := os.Stat(settings.WhisperModel)
	return err == nil && info.Mode().IsRegular()
}

// ChunkMaxMillis is the longest piece of a huddle's transcript (huddle notes, .ai/huddle-notes.md).
const ChunkMaxMillis = 35_000

// TranscribeChunk is the text of a short audio piece of a huddle (huddle notes): decoded to WAV and transcribed in
// directory, which the caller deletes. The encoder's context fits the piece (whisper.cpp encodes 30 s otherwise),
// which makes a 10 s piece about a quarter faster. Empty text for silence.
func TranscribeChunk(ctx context.Context, settings Settings, input, directory string) (string, error) {
	wav := filepath.Join(directory, "speech.wav")
	if err := decodeSpeech(ctx, settings, input, wav); err != nil {
		return "", err
	}
	info, err := os.Stat(wav)
	if err != nil {
		return "", err
	}
	duration := WavMillis(info.Size())
	if duration > ChunkMaxMillis {
		return "", failed("the piece is longer than " + strconv.Itoa(ChunkMaxMillis/1000) + " s")
	}
	program, err := FindProgram(settings.Whisper)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(settings.WhisperModel); err != nil || !info.Mode().IsRegular() {
		return "", &ToolError{Kind: "missing", Detail: "the speech model " + settings.WhisperModel}
	}
	prefix := filepath.Join(directory, "transcript")
	args := append(WhisperArgs(settings, wav, prefix), "-ac", strconv.FormatInt(ChunkAudioContext(duration), 10))
	if _, err := run(ctx, nice(program, args...), settings.WhisperTimeout); err != nil {
		return "", err
	}
	data, err := os.ReadFile(prefix + ".json")
	if err != nil {
		return "", failed("whisper wrote no transcript")
	}
	text, _, err := ParseWhisper(data)
	return text, err
}

// DecodeChunk decodes a short audio piece to the 16 kHz mono WAV of speech-to-text in directory (Workers AI's Whisper
// for huddle notes, .ai/huddle-voice.md): its path and length in milliseconds.
func DecodeChunk(ctx context.Context, settings Settings, input, directory string) (string, int64, error) {
	wav := filepath.Join(directory, "speech-ai.wav")
	if err := decodeSpeech(ctx, settings, input, wav); err != nil {
		return "", 0, err
	}
	info, err := os.Stat(wav)
	if err != nil {
		return "", 0, err
	}
	duration := WavMillis(info.Size())
	if duration > ChunkMaxMillis {
		return "", 0, failed("the piece is longer than " + strconv.Itoa(ChunkMaxMillis/1000) + " s")
	}
	return wav, duration, nil
}

// ChunkAudioContext is whisper's encoder context for milliseconds of audio: one position per 20 ms, a margin, at
// least 384 and at most the whole window of 1500 (as the desktop app's audio_ctx).
func ChunkAudioContext(milliseconds int64) int64 {
	return min(max(milliseconds/20+128, 384), 1500)
}
