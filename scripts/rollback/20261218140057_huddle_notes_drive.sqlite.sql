.bail on
-- Rollback of migration 20261218140057_huddle_notes_drive on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the link from huddle notes to their Drive file and the "save to Drive" setting. The Drive files and the
-- Meetings folders stay (their folders then count as chat folders for uploads too).
PRAGMA foreign_keys = ON;
BEGIN;
DROP INDEX huddle_notes_drive;
ALTER TABLE huddle_notes DROP COLUMN drive_state;
ALTER TABLE huddle_notes DROP COLUMN drive_node_id;
ALTER TABLE huddle_notes_settings DROP COLUMN save_to_drive;
ALTER TABLE drive_nodes DROP COLUMN chat_meetings;
DELETE FROM schema_migrations WHERE version = 20261218140057;
COMMIT;
