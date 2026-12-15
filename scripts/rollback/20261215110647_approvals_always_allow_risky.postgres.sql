-- Rollback of migration 20261215110647_approvals_always_allow_risky on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: which rules are risky, and every "Never ask".
BEGIN;
DROP TABLE agent_approval_never_ask;
ALTER TABLE agent_drive_approvals DROP COLUMN rule_risky;
ALTER TABLE agent_integration_approvals DROP COLUMN rule_risky;
ALTER TABLE agent_approval_rules DROP COLUMN risky;
DELETE FROM schema_migrations WHERE version = 20261215110647;
COMMIT;
