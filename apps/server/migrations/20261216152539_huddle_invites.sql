-- Huddles, part 2 (.ai/huddles.md, "Ringing and invitations"): who was asked into a live huddle. A row rings the
-- person (a DM's huddle rings its other members; "Add people" rings the chosen ones) and is the person's right to
-- join this one huddle, also when they are not in its channel or DM. The rows go with their huddle.
-- Rollback (an older binary refuses this schema): scripts/rollback/20261216152539_huddle_invites.sqlite.sql.
CREATE TABLE huddle_invites (
    huddle_id TEXT NOT NULL REFERENCES huddles(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    invited_by TEXT NOT NULL,
    -- ringing until ring_until; quiet: asked without a ring (do not disturb); then joined, declined or missed.
    state TEXT NOT NULL CHECK (state IN ('ringing', 'quiet', 'joined', 'declined', 'missed')),
    ring_until INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (huddle_id, user_id)
);
CREATE INDEX huddle_invites_ringing ON huddle_invites (ring_until) WHERE state = 'ringing';
CREATE INDEX huddle_invites_user ON huddle_invites (user_id, workspace_id);
