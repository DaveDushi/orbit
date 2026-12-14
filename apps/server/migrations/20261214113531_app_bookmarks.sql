-- SQLite
-- Apps as bookmarks (docs/apps.md): whether a site may be shown in Orbit's frame (its X-Frame-Options and CSP
-- frame-ancestors, checked once by the server; NULL: not checked yet), and each person's own bookmarks in a workspace.
-- Rollback: scripts/rollback/20261214113531_app_bookmarks.sqlite.sql.
ALTER TABLE workspace_apps ADD COLUMN frame_allowed INTEGER CHECK (frame_allowed IN (0, 1));
ALTER TABLE workspace_apps ADD COLUMN frame_checked_at INTEGER;

CREATE TABLE personal_bookmarks (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    icon TEXT NOT NULL,
    url TEXT NOT NULL,
    frame_allowed INTEGER CHECK (frame_allowed IN (0, 1)),
    frame_checked_at INTEGER,
    created_at INTEGER NOT NULL
);
CREATE INDEX personal_bookmarks_owner ON personal_bookmarks (workspace_id, user_id, created_at);
