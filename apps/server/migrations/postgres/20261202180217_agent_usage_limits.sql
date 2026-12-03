-- Postgres: the same change as apps/server/migrations/20261202180217_agent_usage_limits.sql
CREATE TABLE agent_usage_limits (
    agent_user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    limited_at BIGINT NOT NULL,
    resets_at BIGINT
);
