-- SQLite. Postgres: postgres/20261211095538_agent_mail_recipient_rules.sql.
-- mail_send's "Always allow" per recipient (agent/mail_send.go): an email's question stores the recipients it offers
-- (RecipientOffer as JSON). The rules themselves are agent_approval_rules rows (orbit:mail_send:to:<agent>:<address>).
ALTER TABLE agent_drive_approvals ADD COLUMN mail_recipients TEXT;
