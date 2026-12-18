package huddles

// notes_drive.go: huddle notes in Drive (.ai/huddle-notes.md, 3.7). When the agent's notes arrive, one Markdown file
// (the notes first, then the transcript) goes to Drive › Meetings › <conversation>. That folder is a chat folder of
// the conversation: only the people who read the conversation see it and its files (everyone for a public channel,
// the members of a private channel or a DM), the same people who read the "Huddle notes" message. The file is written
// once; the S3 call is outside every transaction. A copy that failed for a passing reason is tried again by the sweeper.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// driveRetryAfter: a copy that one server started ("saving") and did not finish is taken again after this.
	driveRetryAfter = 5 * time.Minute
	// driveFileMaxBytes is the largest notes file; a longer transcript is cut (the transcript page has all of it).
	driveFileMaxBytes = 1 << 20
)

// DriveFile is where the notes are in Drive, for a reader who sees the file there.
type DriveFile struct {
	NodeID   id.ID  `json:"node_id"`
	Name     string `json:"name"`
	FolderID *id.ID `json:"folder_id"`
	// Path is the names of the folders from the top level down (Meetings, #sales).
	Path []string `json:"path"`
}

// saveToDrive reads the workspace's setting about Drive copies.
func saveToDrive(ctx context.Context, q db.Querier, workspaceID id.ID) (bool, error) {
	var save int64
	err := q.QueryRowContext(ctx, "SELECT save_to_drive FROM huddle_notes_settings WHERE workspace_id = $1",
		workspaceID).Scan(&save)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return save == 1, err
}

// saveNotesToDrive writes done notes to Drive once. Only the server that claims the notes ("saving") writes them; a
// refusal (no storage, nobody may write there) ends as failed, any other error leaves the claim for the sweeper.
func (s *Store) saveNotesToDrive(ctx context.Context, notesID id.ID, now timestamp.Millis) error {
	if s.notes == nil || s.notes.Drive == nil {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	pool := s.db.Pool()
	claimed, err := pool.ExecContext(ctx, "UPDATE huddle_notes SET drive_state = 'saving', updated_at = $1 "+
		"WHERE id = $2 AND status = 'done' AND (drive_state IS NULL OR (drive_state = 'saving' AND updated_at < $3))",
		int64(now), notesID, int64(now)-driveRetryAfter.Milliseconds())
	if err != nil {
		return err
	}
	if rows, err := claimed.RowsAffected(); err != nil || rows == 0 {
		return err
	}
	n, err := loadEnded(ctx, pool, notesID)
	if err != nil || n == nil {
		return err
	}
	on, err := saveToDrive(ctx, pool, n.workspaceID)
	if err != nil {
		return err
	}
	state := "off"
	var nodeID *id.ID
	if on {
		node, err := s.writeNotesFile(ctx, n)
		switch {
		case err == nil:
			state, nodeID = "saved", &node.ID
		case drive.IsRefusal(err):
			slog.Warn("huddle notes: not saved to Drive", "notes_id", notesID, "error", err.Error())
			state = "failed"
		default:
			return err
		}
	}
	_, err = pool.ExecContext(ctx, "UPDATE huddle_notes SET drive_state = $1, drive_node_id = $2 WHERE id = $3",
		state, nodeID, notesID)
	return err
}

// writeNotesFile puts the notes file into the conversation's Meetings folder, as the first of starter, stopper and
// the notes' people who still reads the conversation.
func (s *Store) writeNotesFile(ctx context.Context, n *endedNotes) (drive.Node, error) {
	pool := s.db.Pool()
	var writers []id.ID
	for _, candidate := range []*id.ID{n.startedBy, n.stoppedBy} {
		if candidate != nil {
			writers = append(writers, *candidate)
		}
	}
	people, err := scanIDs(ctx, pool, "SELECT user_id FROM huddle_note_people WHERE notes_id = $1 ORDER BY user_id", n.id)
	if err != nil {
		return drive.Node{}, err
	}
	writers = append(writers, people...)
	repo := s.notes.Drive.Repository()
	for _, writer := range writers {
		folder, err := repo.MeetingsFolder(ctx, n.workspaceID, writer, n.conversationID, timestamp.Now())
		if errors.Is(err, drive.ErrNotFound) {
			continue
		}
		if err != nil {
			return drive.Node{}, err
		}
		name, text, err := s.notesFile(ctx, n)
		if err != nil {
			return drive.Node{}, err
		}
		return s.notes.Drive.PutFile(ctx, n.workspaceID, writer, &folder.ID, name, "text/markdown", []byte(text),
			drive.ConflictRename, timestamp.Now())
	}
	return drive.Node{}, drive.ErrNotFound
}

// conversationTitle is "#sales" for a channel, the members' names for a DM ("Anna, Ben").
func conversationTitle(ctx context.Context, q db.Querier, conversationID id.ID) (string, error) {
	var kind, name string
	if err := q.QueryRowContext(ctx, "SELECT kind, COALESCE(name, '') FROM chat_conversations WHERE id = $1",
		conversationID).Scan(&kind, &name); err != nil {
		return "", err
	}
	if kind != "dm" {
		return "#" + name, nil
	}
	rows, err := q.QueryContext(ctx, "SELECT u.display_name FROM chat_members m JOIN users u ON u.id = m.user_id "+
		"WHERE m.conversation_id = $1 ORDER BY lower(u.display_name), u.id", conversationID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return "", err
		}
		names = append(names, value)
	}
	if len(names) == 0 {
		return "Direct message", rows.Err()
	}
	return strings.Join(names, ", "), rows.Err()
}

// notesFile is the file's name ("#sales — 2026-12-18 14.05 UTC.md") and its Markdown: title, when, who, links,
// the agent's notes, then the transcript.
func (s *Store) notesFile(ctx context.Context, n *endedNotes) (string, string, error) {
	pool := s.db.Pool()
	title, err := conversationTitle(ctx, pool, n.conversationID)
	if err != nil {
		return "", "", err
	}
	started := time.UnixMilli(n.startedAt).UTC()
	ended := started
	if n.endedAt != nil {
		ended = time.UnixMilli(*n.endedAt).UTC()
	}
	name := strings.Map(func(c rune) rune {
		if c == '/' || c == '\\' || c < 0x20 || (c >= 0x7f && c < 0xa0) {
			return '-'
		}
		return c
	}, title)
	if len([]rune(name)) > 200 {
		name = string([]rune(name)[:200])
	}
	name += " — " + started.Format("2006-01-02 15.04") + " UTC.md"

	names := map[id.ID]string{}
	rows, err := pool.QueryContext(ctx, "SELECT u.id, u.display_name FROM users u WHERE u.id IN "+
		"(SELECT user_id FROM huddle_note_people WHERE notes_id = $1 UNION SELECT user_id FROM huddle_note_segments "+
		"WHERE notes_id = $1 AND user_id IS NOT NULL) ORDER BY lower(u.display_name), u.id", n.id)
	if err != nil {
		return "", "", err
	}
	var people []string
	for rows.Next() {
		var (
			userID id.ID
			value  string
		)
		if err := rows.Scan(&userID, &value); err != nil {
			rows.Close()
			return "", "", err
		}
		names[userID] = value
		people = append(people, value)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	segments, err := segmentsOf(ctx, pool, n.id)
	if err != nil {
		return "", "", err
	}

	var text strings.Builder
	fmt.Fprintf(&text, "# %s — %s UTC\n\n", title, started.Format("2006-01-02 15:04"))
	fmt.Fprintf(&text, "- **When:** %s to %s UTC (%d min)\n", started.Format("2006-01-02 15:04"), ended.Format("15:04"),
		max((ended.UnixMilli()-n.startedAt)/60_000, 1))
	if len(people) > 0 {
		fmt.Fprintf(&text, "- **People:** %s\n", strings.Join(people, ", "))
	}
	origin := ""
	if s.notes != nil {
		origin = strings.TrimRight(s.notes.PublicOrigin, "/")
	}
	if n.messageID != nil && *n.messageID != n.id {
		fmt.Fprintf(&text, "- **Conversation:** [the notes in %s](%s/chat/%s?m=%s)\n", title, origin, n.conversationID,
			*n.messageID)
	}
	fmt.Fprintf(&text, "- **Transcript page:** %s\n\n", s.notesLink(n.workspaceID, n.id))
	if n.summary != nil {
		text.WriteString(strings.TrimSpace(*n.summary))
		text.WriteString("\n\n")
	}
	text.WriteString("## Transcript\n\n")
	if len(segments) == 0 {
		text.WriteString("Nothing was transcribed.\n")
	}
	for _, segment := range segments {
		line := segmentLine(segment, names, n.startedAt)
		if text.Len()+len(line) > driveFileMaxBytes-200 {
			text.WriteString("\n_The rest of the transcript is on the transcript page: the file would be too large._\n")
			break
		}
		text.WriteString(line)
	}
	return name, text.String(), nil
}

func segmentLine(segment Segment, names map[id.ID]string, startedAt int64) string {
	speaker := "Someone"
	if segment.UserID != nil && names[*segment.UserID] != "" {
		speaker = names[*segment.UserID]
	}
	offset := max(int64(segment.StartedAt)-startedAt, 0) / 1000
	return fmt.Sprintf("**[%02d:%02d] %s:** %s\n\n", offset/60, offset%60, speaker, segment.Text)
}

// driveFileOf is the notes' Drive file as viewer sees it, or nil when it is gone, in the trash or not visible to
// viewer. Without a viewer (the conversation's message) only a file outside other conversations' folders counts: a
// file moved into another chat folder would show that folder's names to this conversation.
func (s *Store) driveFileOf(ctx context.Context, workspaceID id.ID, nodeID *id.ID, viewer *id.ID,
	conversationID id.ID) (*DriveFile, error) {
	if nodeID == nil {
		return nil, nil
	}
	pool := s.db.Pool()
	if viewer != nil {
		if _, err := drive.RequireActor(ctx, pool, workspaceID, *viewer); errors.Is(err, drive.ErrNotFound) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
	}
	chain, err := drive.LiveChain(ctx, pool, workspaceID, *nodeID, viewer)
	if errors.Is(err, drive.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if viewer == nil {
		for _, link := range chain {
			if link.Scope != nil && *link.Scope != conversationID.String() {
				return nil, nil
			}
		}
	}
	file := &DriveFile{NodeID: *nodeID, Name: chain[len(chain)-1].Name, Path: []string{}}
	for _, link := range chain[:len(chain)-1] {
		file.Path = append(file.Path, link.Name)
		folderID := link.ID
		file.FolderID = &folderID
	}
	return file, nil
}

// driveLine is the message's link to the notes' folder: "[Saved to Drive › Meetings › #sales](…/drive/<folder>)".
func (s *Store) driveLine(ctx context.Context, n *endedNotes) string {
	file, err := s.driveFileOf(ctx, n.workspaceID, n.driveNodeID, nil, n.conversationID)
	if err != nil || file == nil {
		return ""
	}
	origin := ""
	if s.notes != nil {
		origin = strings.TrimRight(s.notes.PublicOrigin, "/")
	}
	path := origin + "/drive"
	if file.FolderID != nil {
		path += "/" + file.FolderID.String()
	}
	label := strings.NewReplacer("[", "(", "]", ")").Replace(strings.Join(append([]string{"Saved to Drive"}, file.Path...), " › "))
	return fmt.Sprintf("[%s](%s)", label, path)
}
