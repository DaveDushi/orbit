.bail on
-- Rollback of migration 20261215094157_pa_mail_checks on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the bulk marks of mails, the people's "Include my mail" switches and which wake-up runs were mail beats.
PRAGMA foreign_keys = ON;
BEGIN;
ALTER TABLE agent_wake_runs DROP COLUMN mailbox_id;
ALTER TABLE agent_heartbeats DROP COLUMN include_mail;
ALTER TABLE mail_messages DROP COLUMN bulk;
DELETE FROM schema_migrations WHERE version = 20261215094157;
COMMIT;
