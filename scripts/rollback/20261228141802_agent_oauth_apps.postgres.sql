-- Rollback of migration 20261228141802_agent_oauth_apps on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the workspaces' registered OAuth apps (Google client IDs and secrets); Google sign-ins made with them end at
-- their next refresh, and the Google Analytics connector cannot connect on the older binary.
BEGIN;
DROP TABLE agent_oauth_apps;
DELETE FROM schema_migrations WHERE version = 20261228141802;
COMMIT;
