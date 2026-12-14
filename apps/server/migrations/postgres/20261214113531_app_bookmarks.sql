-- Postgres: the same change as apps/server/migrations/20261214113531_app_bookmarks.sql
-- Rollback: scripts/rollback/20261214113531_app_bookmarks.postgres.sql.
ALTER TABLE workspace_apps ADD COLUMN frame_allowed BIGINT CHECK (frame_allowed IN (0, 1));
ALTER TABLE workspace_apps ADD COLUMN frame_checked_at BIGINT;

CREATE TABLE personal_bookmarks (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    icon TEXT NOT NULL,
    url TEXT NOT NULL,
    frame_allowed BIGINT CHECK (frame_allowed IN (0, 1)),
    frame_checked_at BIGINT,
    created_at BIGINT NOT NULL
);
CREATE INDEX personal_bookmarks_owner ON personal_bookmarks (workspace_id, user_id, created_at);
