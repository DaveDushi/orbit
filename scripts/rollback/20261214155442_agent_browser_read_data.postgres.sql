-- Rollback of migration 20261214155442_agent_browser_read_data on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: which sites people let agents read data responses of.
BEGIN;
ALTER TABLE agent_browser_sites DROP COLUMN read_data;
DELETE FROM schema_migrations WHERE version = 20261214155442;
COMMIT;
