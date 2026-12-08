.bail on
-- Rollback of migration 20261208073515_agent_default_sandbox on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the default agent's Code sandbox switch in each workspace.
PRAGMA foreign_keys = ON;
BEGIN;
ALTER TABLE agent_default_profiles DROP COLUMN sandbox_shell;
DELETE FROM schema_migrations WHERE version = 20261208073515;
COMMIT;
