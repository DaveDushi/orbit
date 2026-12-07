-- Rollback of migration 20261207081621_agent_approval_modes on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: approval modes, "Always allow" rules and the rule offers on open questions.
PRAGMA foreign_keys = ON;
BEGIN;
ALTER TABLE agent_drive_approvals DROP COLUMN rule_label;
ALTER TABLE agent_drive_approvals DROP COLUMN rule_key;
ALTER TABLE agent_integration_approvals DROP COLUMN rule_label;
ALTER TABLE agent_integration_approvals DROP COLUMN rule_key;
DROP TABLE agent_approval_rules;
DROP TABLE agent_approval_modes;
DELETE FROM schema_migrations WHERE version = 20261207081621;
COMMIT;
