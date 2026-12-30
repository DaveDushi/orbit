-- Rollback of migration 20261230075200_huddle_voice_tips on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the private huddle tips and each person's tip switch.
BEGIN;
DROP TABLE huddle_voice_tips;
DROP TABLE huddle_voice_tip_threads;
DROP TABLE huddle_voice_tip_settings;
ALTER TABLE huddle_voice_turns DROP COLUMN user_id;
DELETE FROM schema_migrations WHERE version = 20261230075200;
COMMIT;
