.bail on
-- Rollback of migration 20261208081835_agent_summary on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the agents' short descriptions (summary).
PRAGMA foreign_keys = ON;
BEGIN;
ALTER TABLE agent_profiles DROP COLUMN summary;
ALTER TABLE agent_default_profiles DROP COLUMN summary;
DELETE FROM schema_migrations WHERE version = 20261208081835;
COMMIT;
