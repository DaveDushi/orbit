.bail on
-- Rollback of migration 20261223193528_connectors on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: every person's own sign-in to an agent integration, and each integration's connect mode (all go back to the
-- team's shared sign-in) and catalog entry.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_integration_user_connections;
ALTER TABLE agent_integration_oauth_states DROP COLUMN personal;
ALTER TABLE agent_integrations DROP COLUMN catalog_id;
ALTER TABLE agent_integrations DROP COLUMN connect_mode;
DELETE FROM schema_migrations WHERE version = 20261223193528;
COMMIT;
