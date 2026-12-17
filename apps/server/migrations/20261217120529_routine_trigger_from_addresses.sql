-- SQLite
-- A mail trigger's "Only mail from" list (scheduled/mail_triggers.go): JSON array of exact sender addresses, lower
-- case; empty: every sender.
ALTER TABLE agent_routine_triggers ADD COLUMN from_addresses TEXT NOT NULL DEFAULT '[]';
