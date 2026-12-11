.bail on
-- Rollback of migration 20261211095538_agent_mail_recipient_rules on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261211091804_agent_mail_send. Lost: the drivers' "Send email to …" rules (the older binary asks for every email).
PRAGMA foreign_keys = ON;
BEGIN;
DELETE FROM agent_approval_rules WHERE substr(rule_key, 1, 19) = 'orbit:mail_send:to:';
ALTER TABLE agent_drive_approvals DROP COLUMN mail_recipients;
DELETE FROM schema_migrations WHERE version = 20261211095538;
COMMIT;
