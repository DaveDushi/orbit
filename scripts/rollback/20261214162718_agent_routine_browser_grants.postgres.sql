-- Rollback of migration 20261214162718_agent_routine_browser_grants on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the browser access people gave their routines.
BEGIN;
DROP TABLE agent_routine_browser_grants;
DELETE FROM schema_migrations WHERE version = 20261214162718;
COMMIT;
