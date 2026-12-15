-- Postgres: the same change as ../20261215162600_routine_mail_triggers.sql.
ALTER TABLE agent_routine_triggers DROP CONSTRAINT agent_routine_triggers_verify_check;
ALTER TABLE agent_routine_triggers ADD CONSTRAINT agent_routine_triggers_verify_check
    CHECK (verify IN ('shopify', 'hmac-sha256', 'token-only', 'orbit-mail'));
ALTER TABLE agent_routine_triggers ALTER COLUMN token_hash DROP NOT NULL;
ALTER TABLE agent_routine_triggers ADD COLUMN mailbox_id TEXT REFERENCES mailboxes(id) ON DELETE CASCADE;
ALTER TABLE agent_routine_triggers ADD CONSTRAINT agent_routine_triggers_mailbox_check
    CHECK ((verify = 'orbit-mail') = (mailbox_id IS NOT NULL));
ALTER TABLE agent_routine_triggers ADD CONSTRAINT agent_routine_triggers_token_check
    CHECK (verify = 'orbit-mail' OR token_hash IS NOT NULL);
CREATE INDEX agent_routine_triggers_mailbox ON agent_routine_triggers (mailbox_id) WHERE mailbox_id IS NOT NULL;

-- No foreign key (SQLite cannot drop such a column in a rollback): a deleted routine matches no row.
ALTER TABLE agent_followups ADD COLUMN routine_id TEXT;
