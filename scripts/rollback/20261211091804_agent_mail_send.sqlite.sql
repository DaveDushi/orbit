.bail on
-- Rollback of migration 20261211091804_agent_mail_send on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261211084507_pages_parent (the newest migration before it). Lost: the mail_send tick on agents' cards (the older binary does not know it).
PRAGMA foreign_keys = ON;
BEGIN;
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM json_each(agent_profiles.tools) WHERE value <> 'mail_send')
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'mail_send');
DELETE FROM schema_migrations WHERE version = 20261211091804;
COMMIT;
