-- Rollback of migration 20261215094157_pa_mail_checks on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the bulk marks of mails, the people's "Include my mail" switches and which wake-up runs were mail beats.
BEGIN;
ALTER TABLE agent_wake_runs DROP COLUMN mailbox_id;
ALTER TABLE agent_heartbeats DROP COLUMN include_mail;
ALTER TABLE mail_messages DROP COLUMN bulk;
DELETE FROM schema_migrations WHERE version = 20261215094157;
COMMIT;
