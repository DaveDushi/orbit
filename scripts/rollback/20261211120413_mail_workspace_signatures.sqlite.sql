.bail on
-- Rollback of migration 20261211120413_mail_workspace_signatures on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the workspace signature template, members' signature titles and phones, and shared mailbox signatures.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE mail_mailbox_signatures;
DROP TABLE mail_signature_fields;
DROP TABLE mail_workspace_signatures;
DELETE FROM schema_migrations WHERE version = 20261211120413;
COMMIT;
