.bail on
-- Rollback of migration 20261211095507_routine_triggers on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261211091804_agent_mail_send (the newest migration before it). Lost: every routine trigger and its events.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_routine_trigger_events;
DROP TABLE agent_routine_triggers;
ALTER TABLE agent_routine_runs DROP COLUMN event_id;
DELETE FROM schema_migrations WHERE version = 20261211095507;
COMMIT;
