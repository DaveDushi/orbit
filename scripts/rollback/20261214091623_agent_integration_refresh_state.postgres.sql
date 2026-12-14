-- Rollback of migration 20261214091623_agent_integration_refresh_state on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: why an MCP server's sign-in last failed (the connections stay).
BEGIN;
ALTER TABLE agent_integrations DROP COLUMN oauth_refresh_until;
ALTER TABLE agent_integrations DROP COLUMN oauth_invalid_reason;
DELETE FROM schema_migrations WHERE version = 20261214091623;
COMMIT;
