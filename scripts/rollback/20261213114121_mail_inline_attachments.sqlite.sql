.bail on
-- Rollback of migration 20261213114121_mail_inline_attachments on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Data no-op: the migration changed only data (mail_attachments.disposition 'inline' -> 'attachment' and
-- has_attachments 0 -> 1 on messages and threads), and the changed rows cannot be told apart from rows that were
-- already so. They stay as they are; an older binary reads them correctly (it lists such a part as an attachment).
-- Only the schema_migrations row is removed.
BEGIN;
DELETE FROM schema_migrations WHERE version = 20261213114121;
COMMIT;
