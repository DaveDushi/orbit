-- Rollback of migration 20261217084235_agent_decision_settings on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the decision provider and the related-messages threshold (both back to their defaults).
BEGIN;
ALTER TABLE agent_model_settings DROP COLUMN thread_suggest_threshold;
ALTER TABLE agent_model_settings DROP COLUMN decision_provider;
DELETE FROM schema_migrations WHERE version = 20261217084235;
COMMIT;
