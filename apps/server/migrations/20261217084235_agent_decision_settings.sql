-- SQLite
-- Decisions by a small model (agent/decide.go): which provider answers them (NULL: Anthropic, Claude Haiku with the
-- workspace's key), and the confidence in percent a related-messages suggestion needs (NULL: 60).
ALTER TABLE agent_model_settings ADD COLUMN decision_provider TEXT;
ALTER TABLE agent_model_settings ADD COLUMN thread_suggest_threshold INTEGER
    CHECK (thread_suggest_threshold IS NULL OR thread_suggest_threshold BETWEEN 0 AND 100);
