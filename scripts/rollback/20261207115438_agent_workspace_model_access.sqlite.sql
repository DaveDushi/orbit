-- Rollback of migration 20261207115438_agent_workspace_model_access on SQLite, for an older binary (it refuses a newer
-- schema). Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: "Who pays" (all agents go back to personal), the workspace model keys, usage and budget notices.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_model_budget_notices;
DROP TABLE agent_model_usage;
DROP TABLE agent_model_keys;
ALTER TABLE agent_default_profiles DROP COLUMN billing;
ALTER TABLE agent_profiles DROP COLUMN billing;
DELETE FROM schema_migrations WHERE version = 20261207115438;
COMMIT;
