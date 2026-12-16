-- Rollback of migration 20261216152539_huddle_invites on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the invitations and rings of huddles that were live.
BEGIN;
DROP TABLE huddle_invites;
DELETE FROM schema_migrations WHERE version = 20261216152539;
COMMIT;
