-- Rollback of migration 20261211095507_routine_triggers on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: every routine trigger and its events.
BEGIN;
DROP TABLE agent_routine_trigger_events;
DROP TABLE agent_routine_triggers;
ALTER TABLE agent_routine_runs DROP COLUMN event_id;
DELETE FROM schema_migrations WHERE version = 20261211095507;
COMMIT;
