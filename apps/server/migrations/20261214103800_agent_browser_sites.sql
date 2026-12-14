-- SQLite
-- The sites a person lets Orbit's agents use in their Orbit desktop browser ("Always allow this site") or never
-- ("deny"), per person (the browser is theirs, in every workspace). Agent browser control: docs/agent-browser.md.
-- Rollback: scripts/rollback/20261214103800_agent_browser_sites.sqlite.sql.
CREATE TABLE agent_browser_sites (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    host TEXT NOT NULL,
    rule TEXT NOT NULL CHECK (rule IN ('allow', 'deny')),
    created_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, host)
);
