.bail on
-- Rollback of migration 20261215120346_agent_mail_attach on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261215110647_approvals_always_allow_risky (the newest migration before it). Lost: the mail_attach tick on agents' cards (the older binary does not know it).
PRAGMA foreign_keys = ON;
BEGIN;
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM json_each(agent_profiles.tools) WHERE value <> 'mail_attach')
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'mail_attach');
DELETE FROM schema_migrations WHERE version = 20261215120346;
COMMIT;
