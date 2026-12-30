-- Rollback of migration 20261230052446_huddle_voice on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the agent in huddles (its settings, the month's Workers AI use, the Workers AI token in Admin → Huddles,
-- and the agent's seat in live huddles). The answers it wrote stay in the DM threads.
BEGIN;
DROP TABLE huddle_voice_turns;
DROP TABLE huddle_voices;
DROP TABLE huddle_voice_usage;
DROP TABLE huddle_voice_settings;
DELETE FROM huddle_participants WHERE agent = 1;
ALTER TABLE huddle_participants DROP COLUMN agent;
ALTER TABLE huddle_settings DROP COLUMN ai_token_sealed;
ALTER TABLE huddle_settings DROP COLUMN ai_account_id;
DELETE FROM schema_migrations WHERE version = 20261230052446;
COMMIT;
