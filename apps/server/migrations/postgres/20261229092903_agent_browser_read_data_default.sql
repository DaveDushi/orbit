-- Postgres: the same change as apps/server/migrations/20261229092903_agent_browser_read_data_default.sql
-- Rollback: scripts/rollback/20261229092903_agent_browser_read_data_default.postgres.sql.
UPDATE agent_browser_sites SET read_data = 1;
ALTER TABLE agent_browser_sites ALTER COLUMN read_data SET DEFAULT 1;
CREATE TABLE agent_browser_prefs (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    read_data BIGINT NOT NULL DEFAULT 1,
    updated_at BIGINT NOT NULL
);
