-- Rollback of migration 20261215162600_routine_mail_triggers on Postgres, for an older binary (it refuses a newer
-- schema). Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file. Run
-- it before the rollback of 20261215134611_agent_thread_follows (the newest migration before it).
-- Lost: mail triggers (orbit-mail) and their events, and which routine set a follow-up.
BEGIN;
DELETE FROM agent_routine_triggers WHERE verify = 'orbit-mail';
DROP INDEX agent_routine_triggers_mailbox;
ALTER TABLE agent_routine_triggers DROP CONSTRAINT agent_routine_triggers_token_check;
ALTER TABLE agent_routine_triggers DROP CONSTRAINT agent_routine_triggers_mailbox_check;
ALTER TABLE agent_routine_triggers DROP COLUMN mailbox_id;
ALTER TABLE agent_routine_triggers ALTER COLUMN token_hash SET NOT NULL;
ALTER TABLE agent_routine_triggers DROP CONSTRAINT agent_routine_triggers_verify_check;
ALTER TABLE agent_routine_triggers ADD CONSTRAINT agent_routine_triggers_verify_check
    CHECK (verify IN ('shopify', 'hmac-sha256', 'token-only'));
ALTER TABLE agent_followups DROP COLUMN routine_id;
DELETE FROM schema_migrations WHERE version = 20261215162600;
COMMIT;
