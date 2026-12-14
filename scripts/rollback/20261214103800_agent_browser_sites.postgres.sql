-- Rollback of migration 20261214103800_agent_browser_sites on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the sites people allowed or denied for agents in their Orbit desktop browser.
BEGIN;
DROP TABLE agent_browser_sites;
DELETE FROM schema_migrations WHERE version = 20261214103800;
COMMIT;
