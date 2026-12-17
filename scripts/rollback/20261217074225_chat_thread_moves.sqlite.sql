.bail on
-- Rollback of migration 20261217074225_chat_thread_moves on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the "moved by" mark of messages moved into a thread (the messages stay in their threads).
PRAGMA foreign_keys = ON;
BEGIN;
ALTER TABLE chat_messages DROP COLUMN moved_at;
ALTER TABLE chat_messages DROP COLUMN moved_by;
DELETE FROM schema_migrations WHERE version = 20261217074225;
COMMIT;
