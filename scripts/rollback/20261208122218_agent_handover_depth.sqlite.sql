.bail on
-- Rollback of migration 20261208122218_agent_handover_depth on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261208115224_agent_team_pa. Lost: only the handover depth of follow-ups (they stay as follow-ups).
PRAGMA foreign_keys = ON;
BEGIN;
ALTER TABLE agent_followups DROP COLUMN handover_depth;
DELETE FROM schema_migrations WHERE version = 20261208122218;
COMMIT;
