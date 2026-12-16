-- Huddle notes (.ai/huddle-notes.md): a transcript of a huddle without a recording, and the notes an agent writes
-- from it. Each client transcribes only its own microphone; the server keeps text segments, never audio.
-- Rollback (an older binary refuses this schema): scripts/rollback/20261216164532_huddle_notes.sqlite.sql.
CREATE TABLE huddle_notes (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    conversation_id TEXT NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    -- The huddle it was taken in. No foreign key: a huddle's row goes when it ends, its notes stay.
    huddle_id TEXT NOT NULL,
    started_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    started_at INTEGER NOT NULL,
    ended_at INTEGER,
    stopped_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    -- live: taking the transcript; writing: the agent writes the notes; then done, failed or empty (nothing said).
    status TEXT NOT NULL CHECK (status IN ('live', 'writing', 'done', 'failed', 'empty')),
    -- The agent that writes the notes (NULL: the default agent) and its run's first message.
    agent_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    run_message_id TEXT,
    -- The "Huddle notes" message in the conversation.
    message_id TEXT,
    summary TEXT CHECK (summary IS NULL OR length(summary) <= 40000),
    detail TEXT,
    -- The run's instruction (the transcript and the starter's notes); cleared when the notes are done.
    prompt TEXT,
    updated_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX huddle_notes_live ON huddle_notes (huddle_id) WHERE status = 'live';
CREATE INDEX huddle_notes_conversation ON huddle_notes (conversation_id, started_at);
CREATE INDEX huddle_notes_workspace ON huddle_notes (workspace_id, started_at);
CREATE INDEX huddle_notes_writing ON huddle_notes (updated_at) WHERE status = 'writing';
CREATE INDEX huddle_notes_message ON huddle_notes (message_id);
CREATE INDEX huddle_notes_run_message ON huddle_notes (run_message_id);

-- What was said: one row for each piece a client transcribed, in the speaker's own time.
CREATE TABLE huddle_note_segments (
    id TEXT PRIMARY KEY,
    notes_id TEXT NOT NULL REFERENCES huddle_notes(id) ON DELETE CASCADE,
    user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    started_at INTEGER NOT NULL,
    ended_at INTEGER NOT NULL,
    text TEXT NOT NULL CHECK (length(text) BETWEEN 1 AND 4000),
    created_at INTEGER NOT NULL
);
CREATE INDEX huddle_note_segments_order ON huddle_note_segments (notes_id, started_at, id);

-- Who was in the huddle while it took notes: they may read these notes, also from outside the conversation.
CREATE TABLE huddle_note_people (
    notes_id TEXT NOT NULL REFERENCES huddle_notes(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (notes_id, user_id)
);

-- A person's own rough notes during the huddle; only they read them (the starter's go into the agent's notes).
CREATE TABLE huddle_note_drafts (
    notes_id TEXT NOT NULL REFERENCES huddle_notes(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    body TEXT NOT NULL CHECK (length(body) <= 20000),
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (notes_id, user_id)
);

-- A workspace's choice: huddle notes on or off, and how many days notes are kept (NULL: always).
CREATE TABLE huddle_notes_settings (
    workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    retention_days INTEGER CHECK (retention_days IS NULL OR retention_days BETWEEN 1 AND 3650),
    updated_at INTEGER NOT NULL
);
