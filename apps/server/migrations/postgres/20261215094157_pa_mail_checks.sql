-- Postgres: the same change as apps/server/migrations/20261215094157_pa_mail_checks.sql
-- The PAs check mail (docs/agent.md, "Mail in the heartbeat"). mail_messages.bulk: a mailing list or marketing
-- message (List-Unsubscribe, Precedence bulk/list/junk) or a no-reply sender, set at ingest; older messages only by
-- the sender. agent_heartbeats.include_mail: the person's "Include my mail" switch (0 or 1, on by default).
-- agent_wake_runs.mailbox_id: the shared mailbox of a Team PA mail beat (posted only to its readers; no foreign key,
-- so the rollback can drop it).
-- Rollback: scripts/rollback/20261215094157_pa_mail_checks.postgres.sql.
ALTER TABLE mail_messages ADD COLUMN bulk BIGINT NOT NULL DEFAULT 0 CHECK (bulk IN (0, 1));
UPDATE mail_messages SET bulk = 1 WHERE lower(from_addr) LIKE 'noreply@%' OR lower(from_addr) LIKE 'no-reply@%'
    OR lower(from_addr) LIKE 'donotreply@%' OR lower(from_addr) LIKE 'do-not-reply@%' OR lower(from_addr) LIKE 'mailer-daemon@%';
ALTER TABLE agent_heartbeats ADD COLUMN include_mail BIGINT NOT NULL DEFAULT 1 CHECK (include_mail IN (0, 1));
ALTER TABLE agent_wake_runs ADD COLUMN mailbox_id TEXT;
