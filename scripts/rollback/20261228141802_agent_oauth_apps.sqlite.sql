.bail on
-- Rollback of migration 20261228141802_agent_oauth_apps on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the workspaces' registered OAuth apps (Google client IDs and secrets); Google sign-ins made with them end at
-- their next refresh, and the Google Analytics connector cannot connect on the older binary.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_oauth_apps;
DELETE FROM schema_migrations WHERE version = 20261228141802;
COMMIT;
