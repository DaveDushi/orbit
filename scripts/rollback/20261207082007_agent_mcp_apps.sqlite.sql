-- Rollback of migration 20261207082007_agent_mcp_apps on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261207081621_agent_approval_modes (newest first; deploy/fast-deploy.sh --rollback does this).
-- Lost: MCP App views and resources. Messages that hold an `mcp_app` block stay (an older binary shows an unknown block).
PRAGMA foreign_keys = ON;
BEGIN;
DROP INDEX agent_mcp_app_views_thread;
DROP INDEX agent_mcp_app_views_message;
DROP TABLE agent_mcp_app_views;
DROP TABLE agent_mcp_app_resources;
DELETE FROM schema_migrations WHERE version = 20261207082007;
COMMIT;
