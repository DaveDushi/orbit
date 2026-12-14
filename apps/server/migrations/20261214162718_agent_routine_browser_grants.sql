-- SQLite
-- A routine's browser access (desktop 0.1.21): its creator lets its runs use their Orbit desktop browser without a
-- question, read-only, on these sites (a JSON array of hosts). Agent browser control: docs/agent-browser.md.
-- Rollback: scripts/rollback/20261214162718_agent_routine_browser_grants.sqlite.sql.
CREATE TABLE agent_routine_browser_grants (
    routine_id TEXT PRIMARY KEY REFERENCES agent_routines(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sites TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
