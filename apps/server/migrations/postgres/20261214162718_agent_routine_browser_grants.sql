-- Postgres: the same change as apps/server/migrations/20261214162718_agent_routine_browser_grants.sql
-- Rollback: scripts/rollback/20261214162718_agent_routine_browser_grants.postgres.sql.
CREATE TABLE agent_routine_browser_grants (
    routine_id TEXT PRIMARY KEY REFERENCES agent_routines(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sites TEXT NOT NULL,
    created_at BIGINT NOT NULL
);
