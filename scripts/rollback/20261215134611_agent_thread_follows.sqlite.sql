.bail on
-- Rollback of migration 20261215134611_agent_thread_follows on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261215123748_mail_ask_before_images (the newest migration before it).
-- Lost: which threads agents follow, the follow flag of queued inputs and the log of the reply checks.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_reply_checks;
DROP INDEX agent_inputs_followed;
ALTER TABLE agent_inputs DROP COLUMN followed;
DROP TABLE agent_thread_follows;
DELETE FROM schema_migrations WHERE version = 20261215134611;
COMMIT;
