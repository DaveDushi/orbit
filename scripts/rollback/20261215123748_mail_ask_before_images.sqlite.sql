.bail on
-- Rollback of migration 20261215123748_mail_ask_before_images on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261215120346_agent_mail_attach (the newest migration before it). Lost: each member's "Ask before showing images".
PRAGMA foreign_keys = ON;
BEGIN;
ALTER TABLE mail_member_settings DROP COLUMN ask_before_images;
DELETE FROM schema_migrations WHERE version = 20261215123748;
COMMIT;
