-- Postgres: the same change as apps/server/migrations/20261230075200_huddle_voice_tips.sql
-- Private tips in huddles (.ai/huddle-voice.md, "Donna tips"): a person's own agent reads the huddle's live transcript
-- and writes short text tips that only that person sees. Never spoken, never in the call, the conversation or the
-- shared notes.
-- Rollback (an older binary refuses this schema): scripts/rollback/20261230075200_huddle_voice_tips.sqlite.sql.

-- A person's switch (off by default), remembered per workspace.
CREATE TABLE huddle_voice_tip_settings (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    enabled BIGINT NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (workspace_id, user_id)
);

-- A person's DM thread with their agent where its tip runs of one huddle happen (made on the first tip run).
CREATE TABLE huddle_voice_tip_threads (
    huddle_id TEXT NOT NULL REFERENCES huddles(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    conversation_id TEXT NOT NULL,
    root_id TEXT NOT NULL,
    thread_key TEXT NOT NULL,
    PRIMARY KEY (huddle_id, user_id)
);

-- The tips; only their person reads them.
CREATE TABLE huddle_voice_tips (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- No foreign key: the huddle's row goes when it ends, the tips stay with their person.
    huddle_id TEXT NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    text TEXT NOT NULL CHECK (length(text) BETWEEN 1 AND 2000),
    created_at BIGINT NOT NULL
);
CREATE INDEX huddle_voice_tips_owner ON huddle_voice_tips (user_id, huddle_id, created_at);

-- A tip run's person (NULL: the team agent's spoken answer).
ALTER TABLE huddle_voice_turns ADD COLUMN user_id TEXT;
