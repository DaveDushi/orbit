package huddles

// notes.go: huddle notes (.ai/huddle-notes.md), a transcript of a huddle without a recording and the notes an agent
// writes from it. Each client transcribes only its own microphone: the desktop app with its own model (text), the
// browser and the iPhone app with short audio pieces that this server transcribes with whisper.cpp and forgets. The
// server keeps text segments, never audio.
//
// Life of notes: live (a participant started them; the huddle state carries `notes`) → writing (stopped, or the huddle
// ended; an agent run writes the notes) → done, failed or empty. The conversation gets one "Huddle notes" message.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
	"github.com/coollabsio/orbit/server/internal/previews"
)

const (
	// AudioMaxBytes is the largest audio piece a client sends (20 s of Opus at 32 kbit/s is about 80 kB).
	AudioMaxBytes = 1 << 20
	// SegmentMaxChars is the longest text of one segment.
	SegmentMaxChars = 4000
	// segmentsPerCall is how many segments one call of the desktop app adds.
	segmentsPerCall = 20
	// transcribeSlots is how many pieces this server transcribes at once (2 whisper threads each); transcribeWait is
	// how long a piece waits for a slot.
	transcribeSlots = 2
	transcribeWait  = 30 * time.Second
	// writingTimeout: notes whose agent did not answer in this time failed.
	writingTimeout = 15 * time.Minute
	// retryAfter: a stopped notes' message or run that is still missing after this is made again by the sweeper.
	retryAfter = 20 * time.Second
	// promptMaxChars is the longest transcript part of the agent's instruction.
	promptMaxChars = 120_000
	// SummaryMaxChars is the longest notes kept (the column's CHECK).
	SummaryMaxChars = 40_000
)

var (
	// ErrNotesNotFound: no such notes for the caller. One answer for unknown ids and notes the caller may not read.
	ErrNotesNotFound = errors.New("huddle notes not found")
	// ErrNotesBusy: every transcription slot stayed taken; the client tries again.
	ErrNotesBusy = errors.New("transcription busy")
)

// NotesOffError: notes cannot start or take a piece now (switched off, no speech model, not live), with a reason.
type NotesOffError struct{ Detail string }

func (e *NotesOffError) Error() string { return e.Detail }

// NotesOn is a huddle's live notes, in the huddle state.
type NotesOn struct {
	ID        id.ID            `json:"id"`
	StartedBy *id.ID           `json:"started_by"`
	StartedAt timestamp.Millis `json:"started_at"`
}

// Notes is what the notes need besides the huddles: the speech settings, the agent and the web address.
type Notes struct {
	// Speech is whisper.cpp of this server (ORBIT_MEDIA_WHISPER*); without it only the desktop app's text works.
	Speech      previews.Settings
	SpeechReady bool
	// AgentEnabled: the agent service runs (a sidecar is set up); nil is off.
	AgentEnabled func() bool
	// PublicOrigin is the web app's address, for the transcript link.
	PublicOrigin string
	// Drive keeps a copy of done notes in Drive › Meetings (notes_drive.go); nil: no copies.
	Drive *drive.Service
	slots chan struct{}
}

// SetNotes gives the store what huddle notes need. Without it notes cannot start.
func (s *Store) SetNotes(notes Notes) {
	notes.slots = make(chan struct{}, transcribeSlots)
	s.notes = &notes
}

// NotesSettings is a workspace's choice about huddle notes.
type NotesSettings struct {
	Enabled bool `json:"enabled"`
	// RetentionDays: notes older than this are deleted; nil keeps them.
	RetentionDays *int64 `json:"retention_days"`
	// SaveToDrive: done notes are also saved to Drive › Meetings.
	SaveToDrive bool `json:"save_to_drive"`
	// Available: this server can take notes (a speech model is installed).
	Available bool `json:"available"`
	CanEdit   bool `json:"can_edit"`
}

func notesSettingsOf(ctx context.Context, q db.Querier, workspaceID id.ID) (bool, *int64, error) {
	var (
		enabled   int64
		retention *int64
	)
	err := q.QueryRowContext(ctx, "SELECT enabled, retention_days FROM huddle_notes_settings WHERE workspace_id = $1",
		workspaceID).Scan(&enabled, &retention)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil, nil
	}
	return enabled == 1, retention, err
}

// GetNotesSettings is the workspace's choice, for its members.
func (s *Store) GetNotesSettings(ctx context.Context, workspaceID, actorID id.ID) (*NotesSettings, error) {
	actor, err := access.ChatActor(ctx, s.db.Pool(), workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	if actor == nil {
		return nil, ErrNotFound
	}
	enabled, retention, err := notesSettingsOf(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return nil, err
	}
	save, err := saveToDrive(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return nil, err
	}
	return &NotesSettings{Enabled: enabled, RetentionDays: retention, SaveToDrive: save,
		Available: s.notes != nil && s.notes.SpeechReady, CanEdit: actor.Can(policy.ChatManage)}, nil
}

// SaveNotesSettings changes the workspace's choice: owners and admins (chat.manage). A nil saveDrive keeps the
// current choice (a client from before the setting).
func (s *Store) SaveNotesSettings(ctx context.Context, workspaceID, actorID id.ID, enabled bool, retention *int64,
	saveDrive *bool, requestID string) (*NotesSettings, error) {
	if retention != nil && (*retention < 1 || *retention > 3650) {
		return nil, &InvalidError{"retention_days"}
	}
	actor, err := access.ChatActor(ctx, s.db.Pool(), workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	if actor == nil {
		return nil, ErrNotFound
	}
	if !actor.Can(policy.ChatManage) {
		return nil, &ForbiddenError{"Only owners and admins can change huddle notes."}
	}
	now := timestamp.Now()
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if saveDrive == nil {
		current, err := saveToDrive(ctx, tx, workspaceID)
		if err != nil {
			return nil, err
		}
		saveDrive = &current
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_notes_settings (workspace_id, enabled, retention_days, "+
		"save_to_drive, updated_at) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (workspace_id) DO UPDATE SET "+
		"enabled = excluded.enabled, retention_days = excluded.retention_days, save_to_drive = excluded.save_to_drive, "+
		"updated_at = excluded.updated_at", workspaceID, flag(enabled), retention, flag(*saveDrive),
		int64(now)); err != nil {
		return nil, err
	}
	if err := recordNotes(ctx, tx, workspaceID, &actorID, "huddle.notes_settings", workspaceID, requestID,
		map[string]any{"enabled": enabled, "retention_days": retention, "save_to_drive": *saveDrive}, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetNotesSettings(ctx, workspaceID, actorID)
}

func flag(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func recordNotes(ctx context.Context, tx *sql.Tx, workspaceID id.ID, actorID *id.ID, action string, resourceID id.ID,
	requestID string, metadata map[string]any, now timestamp.Millis) error {
	return record(ctx, tx, workspaceID, actorID, action, resourceID, requestID, metadata, now)
}

// liveNotes is the id of a huddle's live notes; nil when they are off.
func liveNotes(ctx context.Context, q db.Querier, huddleID id.ID) (*id.ID, error) {
	var notesID id.ID
	err := q.QueryRowContext(ctx, "SELECT id FROM huddle_notes WHERE huddle_id = $1 AND status = 'live'", huddleID).
		Scan(&notesID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &notesID, err
}

// addPeople records who is in the huddle now as people of the notes (they may read them later).
func addPeople(ctx context.Context, tx *sql.Tx, notesID, huddleID id.ID) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO huddle_note_people (notes_id, user_id) SELECT $1, user_id "+
		"FROM huddle_participants WHERE huddle_id = $2 AND agent = 0 ON CONFLICT (notes_id, user_id) DO NOTHING", notesID, huddleID)
	return err
}

// StartNotes turns notes on in the caller's huddle. Anyone in the huddle may; notes that are on already are kept.
func (s *Store) StartNotes(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, requestID string) (*NotesOn, error) {
	p, _, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return nil, err
	}
	if s.notes == nil || !s.notes.SpeechReady {
		return nil, &NotesOffError{"This server cannot take notes: no speech model is installed."}
	}
	enabled, _, err := notesSettingsOf(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, &NotesOffError{"Huddle notes are off in this workspace (Settings → General → Huddle notes)."}
	}
	var on *NotesOn
	err = s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		huddle, err := loadHuddle(ctx, tx, workspaceID, huddleID)
		if err != nil {
			return nil, err
		}
		if huddle == nil {
			return nil, ErrNotFound
		}
		if huddle.Notes != nil {
			on = huddle.Notes
			return nil, nil
		}
		now := timestamp.Now()
		notesID := id.New()
		if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_notes (id, workspace_id, conversation_id, huddle_id, "+
			"started_by, started_at, status, updated_at) VALUES ($1, $2, $3, $4, $5, $6, 'live', $6)", notesID,
			workspaceID, p.conversationID, huddleID, actorID, int64(now)); err != nil {
			return nil, err
		}
		if err := addPeople(ctx, tx, notesID, huddleID); err != nil {
			return nil, err
		}
		if err := recordNotes(ctx, tx, workspaceID, &actorID, "huddle.notes_started", huddleID, requestID,
			map[string]any{"conversation_id": p.conversationID, "notes_id": notesID}, now); err != nil {
			return nil, err
		}
		on = &NotesOn{ID: notesID, StartedBy: &actorID, StartedAt: now}
		huddle.Notes = on
		readers, err := s.readers(ctx, tx, p.conversationID, huddleID)
		if err != nil {
			return nil, err
		}
		return []event{updated(readers, huddle)}, nil
	})
	return on, err
}

// StopNotes turns the caller's huddle's notes off; anyone in the huddle may. The agent's run starts after it.
func (s *Store) StopNotes(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, requestID string) error {
	p, _, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return err
	}
	return s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		events, err := s.endNotesIn(ctx, tx, workspaceID, huddleID, &actorID, requestID, timestamp.Now())
		if err != nil || len(events) == 0 {
			return events, err
		}
		huddle, err := loadHuddle(ctx, tx, workspaceID, huddleID)
		if err != nil || huddle == nil {
			return events, err
		}
		readers, err := s.readers(ctx, tx, p.conversationID, huddleID)
		if err != nil {
			return nil, err
		}
		return append(events, updated(readers, huddle)), nil
	})
}

// endNotesIn ends a huddle's live notes inside a write (stop, or the end of the huddle): writing when something was
// said, else empty. The event it returns makes the message and the agent's run after the commit. None when the notes
// were off.
func (s *Store) endNotesIn(ctx context.Context, tx *sql.Tx, workspaceID, huddleID id.ID, actorID *id.ID,
	requestID string, now timestamp.Millis) ([]event, error) {
	notesID, err := liveNotes(ctx, tx, huddleID)
	if err != nil || notesID == nil {
		return nil, err
	}
	if err := addPeople(ctx, tx, *notesID, huddleID); err != nil {
		return nil, err
	}
	var said db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM huddle_note_segments WHERE notes_id = $1)",
		*notesID).Scan(&said); err != nil {
		return nil, err
	}
	status := "empty"
	if said {
		status = "writing"
	}
	if _, err := tx.ExecContext(ctx, "UPDATE huddle_notes SET status = $1, ended_at = $2, stopped_by = $3, "+
		"updated_at = $2 WHERE id = $4", status, int64(now), actorID, *notesID); err != nil {
		return nil, err
	}
	if err := recordNotes(ctx, tx, workspaceID, actorID, "huddle.notes_stopped", huddleID, requestID,
		map[string]any{"notes_id": *notesID, "status": status}, now); err != nil {
		return nil, err
	}
	return []event{{notes: notesID}}, nil
}

// Segment is one piece of the transcript.
type Segment struct {
	ID        id.ID            `json:"id"`
	UserID    *id.ID           `json:"user_id"`
	StartedAt timestamp.Millis `json:"started_at"`
	EndedAt   timestamp.Millis `json:"ended_at"`
	Text      string           `json:"text"`
}

// SegmentInput is a segment from a client: its text and the speaker's times.
type SegmentInput struct {
	Text      string           `json:"text"`
	StartedAt timestamp.Millis `json:"started_at"`
	EndedAt   timestamp.Millis `json:"ended_at"`
}

// notesFor is the live notes of the caller's huddle: the caller must be its live participant.
func (s *Store) notesFor(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID) (id.ID, error) {
	if _, _, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID); err != nil {
		return id.ID{}, err
	}
	notesID, err := liveNotes(ctx, s.db.Pool(), huddleID)
	if err != nil {
		return id.ID{}, err
	}
	if notesID == nil {
		return id.ID{}, &NotesOffError{"Notes are off in this huddle."}
	}
	return *notesID, nil
}

// cleanSegment checks a segment's times (the speaker's clock, at most a minute off the server's) and text.
func cleanSegment(in SegmentInput, now timestamp.Millis) (SegmentInput, bool, error) {
	text := strings.Join(strings.Fields(strings.ToValidUTF8(in.Text, "")), " ")
	if utf8.RuneCountInString(text) > SegmentMaxChars {
		return in, false, &InvalidError{"text"}
	}
	if in.EndedAt < in.StartedAt || in.EndedAt-in.StartedAt > previews.ChunkMaxMillis+5_000 ||
		in.EndedAt > now+60_000 || in.StartedAt < now-15*60_000 {
		return in, false, &InvalidError{"started_at"}
	}
	in.Text = text
	return in, text != "", nil
}

// insertSegments stores the caller's segments of live notes, and the caller as one of the notes' people. Segments
// of notes that ended meanwhile are dropped.
func (s *Store) insertSegments(ctx context.Context, workspaceID, actorID, notesID id.ID, segments []SegmentInput) ([]Segment, error) {
	return s.insertSegmentsAs(ctx, workspaceID, actorID, notesID, segments, true)
}

// insertSegmentsAs is insertSegments; person: the speaker becomes one of the notes' people (not the listening agent).
func (s *Store) insertSegmentsAs(ctx context.Context, workspaceID, actorID, notesID id.ID, segments []SegmentInput,
	person bool) ([]Segment, error) {
	now := timestamp.Now()
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var live db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM huddle_notes WHERE id = $1 AND status = 'live')",
		notesID).Scan(&live); err != nil {
		return nil, err
	}
	if !live {
		return nil, &NotesOffError{"Notes are off in this huddle."}
	}
	if person {
		if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_note_people (notes_id, user_id) VALUES ($1, $2) "+
			"ON CONFLICT (notes_id, user_id) DO NOTHING", notesID, actorID); err != nil {
			return nil, err
		}
	}
	stored := []Segment{}
	if len(segments) > 0 {
		insert := db.NewSqlBuilder("INSERT INTO huddle_note_segments (id, notes_id, user_id, started_at, ended_at, " +
			"text, created_at) VALUES ")
		for i, segment := range segments {
			stored = append(stored, Segment{ID: id.New(), UserID: &actorID, StartedAt: segment.StartedAt,
				EndedAt: segment.EndedAt, Text: segment.Text})
			if i > 0 {
				insert.Push(", ")
			}
			insert.Push("(").PushBind(stored[i].ID).Push(", ").PushBind(notesID).Push(", ").PushBind(actorID).Push(", ").
				PushBind(int64(segment.StartedAt)).Push(", ").PushBind(int64(segment.EndedAt)).Push(", ").
				PushBind(segment.Text).Push(", ").PushBind(int64(now)).Push(")")
		}
		if _, err := tx.ExecContext(ctx, insert.SQL(), insert.Args()...); err != nil {
			return nil, err
		}
	}
	return stored, tx.Commit()
}

// AddSegments stores text the caller's desktop app transcribed of the caller's own microphone. An empty list only
// records the caller as one of the notes' people.
func (s *Store) AddSegments(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID,
	segments []SegmentInput) ([]Segment, error) {
	if len(segments) > segmentsPerCall {
		return nil, &InvalidError{"segments"}
	}
	notesID, err := s.notesFor(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return nil, err
	}
	if s.voiceListens(ctx, huddleID) {
		// The listening agent's live transcript has these words already.
		segments = nil
	}
	now := timestamp.Now()
	clean := make([]SegmentInput, 0, len(segments))
	for _, segment := range segments {
		segment, said, err := cleanSegment(segment, now)
		if err != nil {
			return nil, err
		}
		if said {
			clean = append(clean, segment)
		}
	}
	return s.insertSegments(ctx, workspaceID, actorID, notesID, clean)
}

// AddAudio transcribes one audio piece of the caller's own microphone and stores its text. The audio is written to a
// private temporary folder for whisper.cpp only, and deleted before the answer. nil: nothing was said.
func (s *Store) AddAudio(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, times SegmentInput,
	mimeType string, audio io.Reader) (*Segment, error) {
	extension, ok := audioExtension(mimeType)
	if !ok {
		return nil, &InvalidError{"content_type"}
	}
	times, _, err := cleanSegment(SegmentInput{StartedAt: times.StartedAt, EndedAt: times.EndedAt}, timestamp.Now())
	if err != nil {
		return nil, err
	}
	notesID, err := s.notesFor(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return nil, err
	}
	if s.voiceListens(ctx, huddleID) {
		// The listening agent's live transcript has these words already.
		_, err := s.insertSegments(ctx, workspaceID, actorID, notesID, nil)
		return nil, err
	}
	if !s.notes.SpeechReady {
		return nil, &NotesOffError{"This server cannot transcribe: no speech model is installed."}
	}
	directory, err := os.MkdirTemp("", "orbit-huddle-notes-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	input := filepath.Join(directory, "piece."+extension)
	if err := writeLimited(input, audio, AudioMaxBytes); err != nil {
		return nil, err
	}
	// Workers AI's Whisper first when the installation has it (better text, also Hebrew); this server's whisper.cpp
	// when it fails or the workspace spent its monthly limit.
	text, err := s.transcribeWithAI(ctx, workspaceID, input, directory)
	if err != nil || text == nil {
		wait, cancel := context.WithTimeout(ctx, transcribeWait)
		defer cancel()
		select {
		case s.notes.slots <- struct{}{}:
		case <-wait.Done():
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, ErrNotesBusy
		}
		local, localErr := previews.TranscribeChunk(ctx, s.notes.Speech, input, directory)
		<-s.notes.slots
		text, err = &local, localErr
	}
	var tool *previews.ToolError
	if errors.As(err, &tool) && tool.Kind == "failed" {
		// Audio ffmpeg cannot read, or too long: the client's piece is wrong, not the server.
		slog.Info("huddle notes piece not transcribed", "detail", tool.Detail)
		return nil, &InvalidError{"audio"}
	}
	if err != nil {
		return nil, err
	}
	times.Text = strings.TrimSpace(*text)
	segments := []SegmentInput{}
	if times.Text != "" && utf8.RuneCountInString(times.Text) <= SegmentMaxChars {
		segments = append(segments, times)
	}
	stored, err := s.insertSegments(ctx, workspaceID, actorID, notesID, segments)
	if err != nil || len(stored) == 0 {
		return nil, err
	}
	return &stored[0], nil
}

// audioExtension is the file extension of an audio piece's type; false for a type that is no recorder's.
func audioExtension(mimeType string) (string, bool) {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(mimeType)), ";")
	switch strings.TrimSpace(base) {
	case "audio/webm", "video/webm":
		return "webm", true
	case "audio/ogg":
		return "ogg", true
	case "audio/mp4", "audio/m4a", "audio/x-m4a", "audio/aac":
		return "m4a", true
	}
	return "", false
}

// ErrAudioTooLarge: the piece is larger than AudioMaxBytes.
var ErrAudioTooLarge = errors.New("audio piece too large")

func writeLimited(path string, from io.Reader, limit int64) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(file, io.LimitReader(from, limit+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if n > limit {
		return ErrAudioTooLarge
	}
	if n == 0 {
		return &InvalidError{"audio"}
	}
	return nil
}

// NotesView is huddle notes for a reader.
type NotesView struct {
	ID             id.ID             `json:"id"`
	ConversationID id.ID             `json:"conversation_id"`
	HuddleID       id.ID             `json:"huddle_id"`
	StartedBy      *id.ID            `json:"started_by"`
	StartedAt      timestamp.Millis  `json:"started_at"`
	EndedAt        *timestamp.Millis `json:"ended_at"`
	StoppedBy      *id.ID            `json:"stopped_by"`
	Status         string            `json:"status"`
	AgentUserID    *id.ID            `json:"agent_user_id"`
	MessageID      *id.ID            `json:"message_id"`
	Summary        *string           `json:"summary"`
	Detail         *string           `json:"detail"`
	People         []id.ID           `json:"people"`
	// DriveFile is the notes' file in Drive when the reader sees it there.
	DriveFile *DriveFile `json:"drive_file"`
	// Segments is the transcript in time order; absent in a list.
	Segments []Segment `json:"segments,omitempty"`

	driveNodeID *id.ID
}

const notesColumns = "n.id, n.conversation_id, n.huddle_id, n.started_by, n.started_at, n.ended_at, n.stopped_by, " +
	"n.status, n.agent_user_id, n.message_id, n.summary, n.detail, n.drive_node_id"

func scanNotes(rows interface{ Scan(...any) error }) (NotesView, error) {
	var (
		v                  NotesView
		startedAt          int64
		endedAt            *int64
		agentID, messageID *id.ID
	)
	err := rows.Scan(&v.ID, &v.ConversationID, &v.HuddleID, &v.StartedBy, &startedAt, &endedAt, &v.StoppedBy,
		&v.Status, &agentID, &messageID, &v.Summary, &v.Detail, &v.driveNodeID)
	v.StartedAt = timestamp.Millis(startedAt)
	if endedAt != nil {
		at := timestamp.Millis(*endedAt)
		v.EndedAt = &at
	}
	v.AgentUserID, v.MessageID, v.People = agentID, messageID, []id.ID{}
	return v, err
}

// mayRead: the caller may read notes of this conversation and huddle: a reader of the conversation (chat's rules),
// or one of the notes' people who is still a member of the workspace.
func (s *Store) mayRead(ctx context.Context, q db.Querier, workspaceID, actorID, conversationID, notesID id.ID) (bool, error) {
	if _, err := s.chat.HuddleAccess(ctx, q, workspaceID, actorID, conversationID); err == nil {
		return true, nil
	} else if !errors.Is(err, chat.ErrNotFound) {
		return false, err
	}
	if err := s.chat.RequireMember(ctx, workspaceID, actorID); err != nil {
		if errors.Is(err, chat.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	var person db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM huddle_note_people WHERE notes_id = $1 AND user_id = $2)",
		notesID, actorID).Scan(&person)
	return bool(person), err
}

// GetNotes is notes with their transcript, for a caller who may read them; ErrNotesNotFound for everyone else.
func (s *Store) GetNotes(ctx context.Context, workspaceID, actorID, notesID id.ID) (*NotesView, error) {
	pool := s.db.Pool()
	view, err := scanNotes(pool.QueryRowContext(ctx, "SELECT "+notesColumns+" FROM huddle_notes n "+
		"WHERE n.id = $1 AND n.workspace_id = $2", notesID, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotesNotFound
	}
	if err != nil {
		return nil, err
	}
	ok, err := s.mayRead(ctx, pool, workspaceID, actorID, view.ConversationID, notesID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotesNotFound
	}
	if view.People, err = scanIDs(ctx, pool, "SELECT user_id FROM huddle_note_people WHERE notes_id = $1 ORDER BY user_id",
		notesID); err != nil {
		return nil, err
	}
	if view.DriveFile, err = s.driveFileOf(ctx, workspaceID, view.driveNodeID, &actorID, view.ConversationID); err != nil {
		return nil, err
	}
	view.Segments, err = segmentsOf(ctx, pool, notesID)
	return &view, err
}

func segmentsOf(ctx context.Context, q db.Querier, notesID id.ID) ([]Segment, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, user_id, started_at, ended_at, text FROM huddle_note_segments "+
		"WHERE notes_id = $1 ORDER BY started_at, id", notesID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	segments := []Segment{}
	for rows.Next() {
		var (
			segment    Segment
			start, end int64
		)
		if err := rows.Scan(&segment.ID, &segment.UserID, &start, &end, &segment.Text); err != nil {
			return nil, err
		}
		segment.StartedAt, segment.EndedAt = timestamp.Millis(start), timestamp.Millis(end)
		segments = append(segments, segment)
	}
	return segments, rows.Err()
}

func scanIDs(ctx context.Context, q db.Querier, query string, args ...any) ([]id.ID, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []id.ID{}
	for rows.Next() {
		var value id.ID
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		ids = append(ids, value)
	}
	return ids, rows.Err()
}

// ListNotes is the notes the caller may read, newest first, without transcripts: of one conversation, or all.
func (s *Store) ListNotes(ctx context.Context, workspaceID, actorID id.ID, conversationID *id.ID, limit int) ([]NotesView, error) {
	if err := s.chat.RequireMember(ctx, workspaceID, actorID); err != nil {
		if errors.Is(err, chat.ErrNotFound) {
			return nil, ErrNotesNotFound
		}
		return nil, err
	}
	readable, err := s.chat.ReadableConversations(ctx, workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	query := db.NewSqlBuilder("SELECT " + notesColumns + " FROM huddle_notes n WHERE n.workspace_id = ")
	query.PushBind(workspaceID)
	if conversationID != nil {
		query.Push(" AND n.conversation_id = ").PushBind(*conversationID)
	}
	// Readable conversations are filtered below; the people of notes elsewhere read only those.
	query.Push(" ORDER BY n.started_at DESC, n.id DESC")
	rows, err := s.db.Pool().QueryContext(ctx, query.SQL(), query.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []NotesView{}
	var people []id.ID
	for rows.Next() && len(list) < limit {
		view, err := scanNotes(rows)
		if err != nil {
			return nil, err
		}
		if _, ok := readable[view.ConversationID]; !ok {
			if people == nil {
				if people, err = scanIDs(ctx, s.db.Pool(), "SELECT notes_id FROM huddle_note_people WHERE user_id = $1",
					actorID); err != nil {
					return nil, err
				}
			}
			if !containsID(people, view.ID) {
				continue
			}
		}
		if view.DriveFile, err = s.driveFileOf(ctx, workspaceID, view.driveNodeID, &actorID, view.ConversationID); err != nil {
			return nil, err
		}
		list = append(list, view)
	}
	return list, rows.Err()
}

func containsID(ids []id.ID, want id.ID) bool {
	for _, value := range ids {
		if value == want {
			return true
		}
	}
	return false
}

// Draft is a person's own rough notes.
type Draft struct {
	Body      string            `json:"body"`
	UpdatedAt *timestamp.Millis `json:"updated_at"`
}

// GetDraft is the caller's own rough notes of notes they may read.
func (s *Store) GetDraft(ctx context.Context, workspaceID, actorID, notesID id.ID) (*Draft, error) {
	if _, err := s.readableNotes(ctx, workspaceID, actorID, notesID); err != nil {
		return nil, err
	}
	var (
		draft Draft
		at    int64
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT body, updated_at FROM huddle_note_drafts WHERE notes_id = $1 "+
		"AND user_id = $2", notesID, actorID).Scan(&draft.Body, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return &Draft{}, nil
	}
	stamp := timestamp.Millis(at)
	draft.UpdatedAt = &stamp
	return &draft, err
}

// SaveDraft keeps the caller's rough notes while the notes are live or being written.
func (s *Store) SaveDraft(ctx context.Context, workspaceID, actorID, notesID id.ID, body string) (*Draft, error) {
	if utf8.RuneCountInString(body) > 20_000 {
		return nil, &InvalidError{"body"}
	}
	status, err := s.readableNotes(ctx, workspaceID, actorID, notesID)
	if err != nil {
		return nil, err
	}
	if status != "live" && status != "writing" {
		return nil, &ForbiddenError{"These notes are written: rough notes can no longer change."}
	}
	now := timestamp.Now()
	if _, err := s.db.Pool().ExecContext(ctx, "INSERT INTO huddle_note_drafts (notes_id, user_id, body, updated_at) "+
		"VALUES ($1, $2, $3, $4) ON CONFLICT (notes_id, user_id) DO UPDATE SET body = excluded.body, "+
		"updated_at = excluded.updated_at", notesID, actorID, body, int64(now)); err != nil {
		return nil, err
	}
	return &Draft{Body: body, UpdatedAt: &now}, nil
}

// readableNotes is the status of notes the caller may read; ErrNotesNotFound otherwise.
func (s *Store) readableNotes(ctx context.Context, workspaceID, actorID, notesID id.ID) (string, error) {
	var (
		conversationID id.ID
		status         string
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT conversation_id, status FROM huddle_notes WHERE id = $1 "+
		"AND workspace_id = $2", notesID, workspaceID).Scan(&conversationID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotesNotFound
	}
	if err != nil {
		return "", err
	}
	ok, err := s.mayRead(ctx, s.db.Pool(), workspaceID, actorID, conversationID, notesID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotesNotFound
	}
	return status, nil
}

// notesLink is the web app's page of notes.
func (s *Store) notesLink(workspaceID, notesID id.ID) string {
	origin := ""
	if s.notes != nil {
		origin = strings.TrimRight(s.notes.PublicOrigin, "/")
	}
	_ = workspaceID
	return fmt.Sprintf("%s/chat/huddle-notes/%s", origin, notesID)
}
