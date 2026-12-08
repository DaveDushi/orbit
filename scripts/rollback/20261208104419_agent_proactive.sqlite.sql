.bail on
-- Rollback of migration 20261208104419_agent_proactive on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the agents' follow-ups, heartbeat settings and wake-up history.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_wake_runs;
DROP TABLE agent_heartbeats;
DROP TABLE agent_followups;
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM json_each(agent_profiles.tools)
    WHERE value NOT IN ('set_followup', 'list_followups', 'update_followup', 'set_heartbeat'))
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'set_followup');
DELETE FROM schema_migrations WHERE version = 20261208104419;
COMMIT;
