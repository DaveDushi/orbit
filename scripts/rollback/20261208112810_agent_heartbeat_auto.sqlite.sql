.bail on
-- Rollback of migration 20261208112810_agent_heartbeat_auto on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the default-on heartbeats (rows Orbit made; the older binary would keep them on), the beats' triage log,
-- the heartbeat check model and the admins' default switches.
PRAGMA foreign_keys = ON;
BEGIN;
DELETE FROM agent_heartbeats WHERE source = 'default';
ALTER TABLE agent_heartbeats DROP COLUMN source;
ALTER TABLE agent_wake_runs DROP COLUMN triage_model;
ALTER TABLE agent_wake_runs DROP COLUMN triage_act;
ALTER TABLE agent_wake_runs DROP COLUMN triage_tokens;
ALTER TABLE agent_wake_runs DROP COLUMN triage_invalid;
ALTER TABLE agent_model_settings DROP COLUMN heartbeat_model;
DROP TABLE agent_heartbeat_defaults;
DELETE FROM schema_migrations WHERE version = 20261208112810;
COMMIT;
