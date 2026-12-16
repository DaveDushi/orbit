-- Postgres: the same change as apps/server/migrations/20261216152539_huddle_invites.sql
-- Who was asked into a live huddle: the ring and the right to join that one huddle.
-- Rollback: scripts/rollback/20261216152539_huddle_invites.postgres.sql.
CREATE TABLE huddle_invites (
    huddle_id TEXT NOT NULL REFERENCES huddles(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    invited_by TEXT NOT NULL,
    -- ringing until ring_until; quiet: asked without a ring (do not disturb); then joined, declined or missed.
    state TEXT NOT NULL CHECK (state IN ('ringing', 'quiet', 'joined', 'declined', 'missed')),
    ring_until BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    PRIMARY KEY (huddle_id, user_id)
);
CREATE INDEX huddle_invites_ringing ON huddle_invites (ring_until) WHERE state = 'ringing';
CREATE INDEX huddle_invites_user ON huddle_invites (user_id, workspace_id);
