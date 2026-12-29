.bail on
-- Rollback of migration 20261229142540_huddle_ring_seen on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: when a ring reached a device (the caller sees "Calling" instead of "Ringing" for the rings of live huddles).
BEGIN;
ALTER TABLE huddle_invites DROP COLUMN rung_at;
DELETE FROM schema_migrations WHERE version = 20261229142540;
COMMIT;
