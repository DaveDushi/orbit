-- Rollback of migration 20261211095538_agent_mail_recipient_rules on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the drivers' "Send email to …" rules (the older binary asks for every email).
BEGIN;
DELETE FROM agent_approval_rules WHERE substr(rule_key, 1, 19) = 'orbit:mail_send:to:';
ALTER TABLE agent_drive_approvals DROP COLUMN mail_recipients;
DELETE FROM schema_migrations WHERE version = 20261211095538;
COMMIT;
