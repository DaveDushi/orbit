.bail on
-- Rollback of migration 20261208133253_chat_inbox_messages on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the inbox items of direct messages and followed threads, and the thread of chat mention items. The table keeps
-- its wider kind CHECK and the unused chat_thread_root_id column (a CHECK names it, so SQLite cannot drop it); the
-- older binary names its columns and kinds, so it does not see them.
PRAGMA foreign_keys = ON;
BEGIN;
DELETE FROM notifications WHERE kind = 'chat_message';
UPDATE notifications SET chat_thread_root_id = NULL WHERE chat_thread_root_id IS NOT NULL;
DROP INDEX notifications_chat_thread;
DELETE FROM schema_migrations WHERE version = 20261208133253;
COMMIT;
