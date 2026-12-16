-- Huddles: audio calls with optional video and screen share in a channel or DM (.ai/huddles.md). The media goes
-- through Cloudflare Realtime; these tables hold who is in which huddle. Rows exist only while a huddle is live:
-- the history is in the audit log (huddle.started, huddle.ended).
-- Rollback (an older binary refuses this schema): scripts/rollback/20261216131110_huddles.sqlite.sql.
CREATE TABLE huddles (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- One live huddle for each conversation.
    conversation_id TEXT NOT NULL UNIQUE REFERENCES chat_conversations(id) ON DELETE CASCADE,
    started_by TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    peak_participants INTEGER NOT NULL DEFAULT 0,
    -- The time up to which the egress estimate of this huddle is in huddle_usage.
    usage_at INTEGER NOT NULL
);
CREATE INDEX huddles_workspace ON huddles (workspace_id);

CREATE TABLE huddle_participants (
    id TEXT PRIMARY KEY,
    huddle_id TEXT NOT NULL REFERENCES huddles(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- The Cloudflare Realtime session of this participant's connection. Server-side only: no answer carries it.
    session_id TEXT NOT NULL CHECK (length(session_id) BETWEEN 1 AND 128),
    muted INTEGER NOT NULL DEFAULT 0 CHECK (muted IN (0, 1)),
    joined_at INTEGER NOT NULL,
    -- The last heartbeat; the sweeper removes a participant without one for 45 seconds.
    last_seen_at INTEGER NOT NULL,
    UNIQUE (huddle_id, user_id)
);
CREATE INDEX huddle_participants_user ON huddle_participants (user_id, workspace_id);
CREATE INDEX huddle_participants_seen ON huddle_participants (last_seen_at);

CREATE TABLE huddle_tracks (
    -- The public id of this publication: a new one each time a participant publishes a kind again.
    id TEXT NOT NULL UNIQUE,
    participant_id TEXT NOT NULL REFERENCES huddle_participants(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('audio', 'video', 'screen')),
    -- The publication's name and media section in the participant's Cloudflare session. Server-side only.
    track_name TEXT NOT NULL CHECK (length(track_name) BETWEEN 1 AND 128),
    mid TEXT NOT NULL CHECK (length(mid) BETWEEN 1 AND 32),
    PRIMARY KEY (participant_id, kind)
);

-- The installation's Cloudflare Realtime app (Admin → Huddles). No row: huddles are off.
CREATE TABLE huddle_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    app_id TEXT NOT NULL CHECK (length(app_id) BETWEEN 1 AND 64),
    -- Sealed with the app key; associated data `huddle-settings:app-secret` and `huddle-settings:turn-token`.
    app_secret_sealed BLOB NOT NULL,
    turn_key_id TEXT CHECK (turn_key_id IS NULL OR length(turn_key_id) BETWEEN 1 AND 64),
    turn_token_sealed BLOB,
    -- New joins and video stop when the month's egress estimate reaches this (Cloudflare's free tier is 1,000 GB).
    egress_cap_gb INTEGER NOT NULL DEFAULT 900 CHECK (egress_cap_gb BETWEEN 1 AND 100000),
    updated_at INTEGER NOT NULL,
    CHECK ((turn_key_id IS NULL) = (turn_token_sealed IS NULL))
);

-- The estimate of the data Cloudflare sent to huddle clients in a month (an upper bound, see .ai/huddles.md).
CREATE TABLE huddle_usage (
    month TEXT PRIMARY KEY CHECK (length(month) = 7),
    egress_bytes INTEGER NOT NULL DEFAULT 0
);
