package huddles

// notes_sweep.go: the sweeper's part of huddle notes. It repeats a step after the end of notes that did not happen
// (the server stopped between the commit and the message), ends a run the agent did not answer, and deletes notes
// older than their workspace's retention. It reads first and writes only what is due.

import (
	"context"
	"log/slog"
	"time"

	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// retentionEvery is how often the sweeper looks for notes past their retention.
const retentionEvery = time.Minute

// retentionBatch is how many notes one round deletes.
const retentionBatch = 200

func (s *Store) sweepNotes(ctx context.Context, now time.Time) error {
	at := now.UnixMilli()
	pool := s.db.Pool()
	missing, err := scanIDs(ctx, pool, "SELECT id FROM huddle_notes WHERE status <> 'live' AND updated_at < $1 "+
		"AND (message_id IS NULL OR (status = 'writing' AND run_message_id IS NULL)) ORDER BY updated_at LIMIT 20",
		at-retryAfter.Milliseconds())
	if err != nil {
		return err
	}
	for _, notesID := range missing {
		if err := s.afterNotes(ctx, notesID); err != nil {
			return err
		}
	}
	stale, err := scanIDs(ctx, pool, "SELECT id FROM huddle_notes WHERE status = 'writing' AND updated_at < $1 "+
		"ORDER BY updated_at LIMIT 20", at-writingTimeout.Milliseconds())
	if err != nil {
		return err
	}
	for _, notesID := range stale {
		if err := s.failNotes(ctx, notesID, "The agent did not answer."); err != nil {
			return err
		}
		if err := s.refreshMessage(ctx, notesID, false); err != nil {
			return err
		}
	}
	if s.notes != nil && s.notes.Drive != nil {
		unsaved, err := scanIDs(ctx, pool, "SELECT id FROM huddle_notes WHERE status = 'done' AND "+
			"((drive_state IS NULL AND updated_at < $1) OR (drive_state = 'saving' AND updated_at < $2)) "+
			"ORDER BY updated_at LIMIT 20", at-retryAfter.Milliseconds(), at-driveRetryAfter.Milliseconds())
		if err != nil {
			return err
		}
		for _, notesID := range unsaved {
			// A bucket that fails is tried again on a later round; it never stops the sweeper.
			if err := s.saveNotesToDrive(ctx, notesID, timestamp.Millis(at)); err != nil {
				slog.Warn("huddle notes to Drive", "notes_id", notesID, "error", err.Error())
				continue
			}
			if err := s.refreshMessage(ctx, notesID, false); err != nil {
				return err
			}
		}
	}
	if now.Sub(s.retainedAt) < retentionEvery {
		return nil
	}
	s.retainedAt = now
	return s.retain(ctx, at)
}

// retain deletes notes older than their workspace's retention; their message says that they were deleted.
func (s *Store) retain(ctx context.Context, at int64) error {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT n.id, n.workspace_id, n.message_id, n.run_message_id, "+
		"n.drive_node_id FROM huddle_notes n "+
		"JOIN huddle_notes_settings hs ON hs.workspace_id = n.workspace_id WHERE hs.retention_days IS NOT NULL "+
		"AND n.status <> 'live' AND n.started_at < $1 - hs.retention_days * 86400000 ORDER BY n.started_at LIMIT $2",
		at, retentionBatch)
	if err != nil {
		return err
	}
	type old struct {
		id, workspaceID         id.ID
		messageID, runMessageID *id.ID
		driveNodeID             *id.ID
	}
	var due []old
	for rows.Next() {
		var o old
		if err := rows.Scan(&o.id, &o.workspaceID, &o.messageID, &o.runMessageID, &o.driveNodeID); err != nil {
			rows.Close()
			return err
		}
		due = append(due, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, o := range due {
		// The conversation's message and the agent's run message (in the starter's DM) both held the notes.
		body := s.notesBody(&endedNotes{id: o.id, workspaceID: o.workspaceID, status: "deleted"}, "", "")
		for _, messageID := range []*id.ID{o.messageID, o.runMessageID} {
			if messageID == nil || *messageID == o.id {
				continue
			}
			if err := s.chat.EditHuddleNotes(ctx, o.workspaceID, *messageID, body, false); err != nil {
				return err
			}
		}
		// The Drive copy goes to the trash (deleted forever with it after 30 days).
		if o.driveNodeID != nil {
			if err := drive.TrashFile(ctx, s.db.Pool(), o.workspaceID, *o.driveNodeID, timestamp.Now()); err != nil {
				return err
			}
		}
		// Segments, people and drafts go with it (cascade).
		if _, err := s.db.Pool().ExecContext(ctx, "DELETE FROM huddle_notes WHERE id = $1", o.id); err != nil {
			return err
		}
	}
	return nil
}
