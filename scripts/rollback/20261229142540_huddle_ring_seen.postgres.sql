-- Rollback of migration 20261229142540_huddle_ring_seen on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: when a ring reached a device (the caller sees "Calling" instead of "Ringing" for the rings of live huddles).
BEGIN;
ALTER TABLE huddle_invites DROP COLUMN rung_at;
DELETE FROM schema_migrations WHERE version = 20261229142540;
COMMIT;
