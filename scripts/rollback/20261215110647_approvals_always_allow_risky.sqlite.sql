.bail on
-- Rollback of migration 20261215110647_approvals_always_allow_risky on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Kept: every Always allow rule (an older binary ignores the rules of risky actions: they ask again).
-- Lost: which rules are risky, and every "Never ask".
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_approval_never_ask;
ALTER TABLE agent_drive_approvals DROP COLUMN rule_risky;
ALTER TABLE agent_integration_approvals DROP COLUMN rule_risky;
ALTER TABLE agent_approval_rules DROP COLUMN risky;
DELETE FROM schema_migrations WHERE version = 20261215110647;
COMMIT;
