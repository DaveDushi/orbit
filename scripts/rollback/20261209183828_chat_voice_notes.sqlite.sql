.bail on
-- Rollback of migration 20261209183828_chat_voice_notes on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Lost: transcripts, waveforms
-- and the M4A copies of voice notes (reconcile deletes those blobs a day later). The recordings stay as audio files.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE chat_voice_notes;
ALTER TABLE chat_message_files DROP COLUMN voice_waveform;
ALTER TABLE chat_message_files DROP COLUMN voice_duration_ms;
DELETE FROM schema_migrations WHERE version = 20261209183828;
COMMIT;
