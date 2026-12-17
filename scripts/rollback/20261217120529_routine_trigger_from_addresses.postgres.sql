-- Rollback of migration 20261217120529_routine_trigger_from_addresses on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the "Only mail from" lists of mail triggers (they then run on every sender again).
BEGIN;
ALTER TABLE agent_routine_triggers DROP COLUMN from_addresses;
DELETE FROM schema_migrations WHERE version = 20261217120529;
COMMIT;
