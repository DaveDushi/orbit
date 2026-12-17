-- Rollback of migration 20261217074225_chat_thread_moves on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the "moved by" mark of messages moved into a thread (the messages stay in their threads).
BEGIN;
ALTER TABLE chat_messages DROP COLUMN moved_at;
ALTER TABLE chat_messages DROP COLUMN moved_by;
DELETE FROM schema_migrations WHERE version = 20261217074225;
COMMIT;
