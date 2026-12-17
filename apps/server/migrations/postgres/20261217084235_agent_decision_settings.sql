-- Postgres: the same change as apps/server/migrations/20261217084235_agent_decision_settings.sql
ALTER TABLE agent_model_settings ADD COLUMN decision_provider TEXT;
ALTER TABLE agent_model_settings ADD COLUMN thread_suggest_threshold BIGINT
    CHECK (thread_suggest_threshold IS NULL OR thread_suggest_threshold BETWEEN 0 AND 100);
