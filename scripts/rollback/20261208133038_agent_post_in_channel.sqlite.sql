.bail on
-- Rollback of migration 20261208133038_agent_post_in_channel on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261208123834_agent_work_days. Lost: the post_in_channel tick on agents' cards (the older binary does not know it).
PRAGMA foreign_keys = ON;
BEGIN;
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM json_each(agent_profiles.tools) WHERE value <> 'post_in_channel')
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'post_in_channel');
DELETE FROM schema_migrations WHERE version = 20261208133038;
COMMIT;
