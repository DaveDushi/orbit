-- Postgres: the same change as ../20261211095538_agent_mail_recipient_rules.sql.

ALTER TABLE agent_drive_approvals ADD COLUMN mail_recipients TEXT;
