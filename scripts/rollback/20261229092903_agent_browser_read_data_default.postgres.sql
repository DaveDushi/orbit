-- Rollback of migration 20261229092903_agent_browser_read_data_default on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: each person's global "Agents may read sites' data responses" switch. Sites stay on (read_data = 1).
BEGIN;
DROP TABLE agent_browser_prefs;
ALTER TABLE agent_browser_sites ALTER COLUMN read_data SET DEFAULT 0;
DELETE FROM schema_migrations WHERE version = 20261229092903;
COMMIT;
