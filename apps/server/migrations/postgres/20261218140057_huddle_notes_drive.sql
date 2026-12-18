-- Postgres: the same change as apps/server/migrations/20261218140057_huddle_notes_drive.sql
-- Huddle notes in Drive (.ai/huddle-notes.md, 3.7): after the agent writes the notes, a Markdown file goes to
-- Drive › Meetings › <conversation>. The conversation's folder there is a chat folder (chat_root = 1, so only the
-- readers of the conversation see it) with chat_meetings = 1, so the chat uploads (Uploads › <conversation>) never
-- land in it.
-- Rollback (an older binary refuses this schema): scripts/rollback/20261218140057_huddle_notes_drive.postgres.sql.
ALTER TABLE drive_nodes ADD COLUMN chat_meetings BIGINT NOT NULL DEFAULT 0 CHECK (chat_meetings IN (0, 1));
-- The workspace's choice: save the notes to Drive (default on).
ALTER TABLE huddle_notes_settings ADD COLUMN save_to_drive BIGINT NOT NULL DEFAULT 1 CHECK (save_to_drive IN (0, 1));
-- The notes' Drive file (no foreign key: Drive purges its own rows) and the state of the copy: NULL (not yet),
-- saving (one server writes it), saved, off (the setting was off) or failed (no storage, no access).
ALTER TABLE huddle_notes ADD COLUMN drive_node_id TEXT;
ALTER TABLE huddle_notes ADD COLUMN drive_state TEXT CHECK (drive_state IS NULL OR drive_state IN ('saving', 'saved', 'off', 'failed'));
-- Notes written before this change stay out of Drive.
UPDATE huddle_notes SET drive_state = 'off' WHERE status = 'done';
CREATE INDEX huddle_notes_drive ON huddle_notes (updated_at) WHERE status = 'done' AND (drive_state IS NULL OR drive_state = 'saving');
