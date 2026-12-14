-- Postgres: the same change as apps/server/migrations/20261214103800_agent_browser_sites.sql
-- Rollback: scripts/rollback/20261214103800_agent_browser_sites.postgres.sql.
CREATE TABLE agent_browser_sites (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    host TEXT NOT NULL,
    rule TEXT NOT NULL CHECK (rule IN ('allow', 'deny')),
    created_at BIGINT NOT NULL,
    PRIMARY KEY (user_id, host)
);
