.bail on
-- Rollback of migration 20261208115224_agent_team_pa on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the Team PA setting, the team beats' marks on wake runs (they stay as rows) and the shared "who handled it" log.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_nudges;
DROP TABLE agent_team_pa;
DELETE FROM agent_wake_runs WHERE team = 1;
ALTER TABLE agent_wake_runs DROP COLUMN team;
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM json_each(agent_profiles.tools) WHERE value <> 'handover')
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'handover');
DELETE FROM schema_migrations WHERE version = 20261208115224;
COMMIT;
