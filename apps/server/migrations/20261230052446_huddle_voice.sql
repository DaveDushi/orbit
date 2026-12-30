-- SQLite
-- Donna in huddles (.ai/huddle-voice.md): the person's agent listens to a huddle through Cloudflare Realtime's
-- WebSocket adapter, transcribes it live with Workers AI, speaks only when it has something useful or is addressed,
-- and talks back as its own audio track. The transcript goes into the huddle's notes.
-- Rollback (an older binary refuses this schema): scripts/rollback/20261230052446_huddle_voice.sqlite.sql.

-- The installation's Workers AI account and API token (Admin → Huddles); the token is sealed with the app key
-- (associated data `huddle-settings:ai-token`). Both NULL: the agent cannot listen.
ALTER TABLE huddle_settings ADD COLUMN ai_account_id TEXT CHECK (ai_account_id IS NULL OR length(ai_account_id) BETWEEN 1 AND 64);
ALTER TABLE huddle_settings ADD COLUMN ai_token_sealed BLOB;

-- 1: the participant is the agent (its voice track comes from Orbit, not from a person's device). It never keeps a
-- huddle alive and gets no heartbeat from a client.
ALTER TABLE huddle_participants ADD COLUMN agent INTEGER NOT NULL DEFAULT 0 CHECK (agent IN (0, 1));

-- A workspace's choice (Settings → General → Huddle notes, owners and admins).
CREATE TABLE huddle_voice_settings (
    workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    -- The agent listens in every new huddle (anyone in the huddle can turn it off there).
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    -- The agent may speak without being asked (a useful comment, fact or correction), at most every few minutes.
    comments INTEGER NOT NULL DEFAULT 1 CHECK (comments IN (0, 1)),
    -- The language of the huddles: en (Deepgram Flux), multi or he (Deepgram Nova-3).
    language TEXT NOT NULL DEFAULT 'en' CHECK (language IN ('en', 'multi', 'he')),
    -- The month's Workers AI spend at which the agent stops listening (USD cents); the notes go on with whisper.cpp.
    monthly_cap_cents INTEGER NOT NULL DEFAULT 1000 CHECK (monthly_cap_cents BETWEEN 0 AND 100000),
    updated_at INTEGER NOT NULL
);

-- A workspace's Workers AI use in a month: audio streamed to speech-to-text, characters spoken, and the cost.
CREATE TABLE huddle_voice_usage (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    month TEXT NOT NULL CHECK (length(month) = 7),
    audio_ms INTEGER NOT NULL DEFAULT 0,
    tts_chars INTEGER NOT NULL DEFAULT 0,
    cost_micros INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, month)
);

-- The agent listening in a live huddle (goes with the huddle).
CREATE TABLE huddle_voices (
    huddle_id TEXT PRIMARY KEY REFERENCES huddles(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- The person whose agent listens (its access and its model payer): who turned it on or started the huddle.
    driver_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- The agent's bot user, and the custom agent (Team PA) for its thread key; NULL: the default agent.
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    custom_agent_id TEXT,
    -- on: listening; paused: stopped by the cost cap or an error (detail says why); the row goes when it is off.
    state TEXT NOT NULL CHECK (state IN ('on', 'paused')),
    detail TEXT,
    -- 1: "Donna, be quiet": she answers when asked but makes no comment of her own.
    quiet INTEGER NOT NULL DEFAULT 0 CHECK (quiet IN (0, 1)),
    -- The driver's DM thread with the agent where its answers are written (made on the first answer).
    thread_conversation_id TEXT,
    thread_root_id TEXT,
    thread_key TEXT,
    -- The server that runs the adapters (a lease: another server takes over when it is older than 30 s).
    runner TEXT,
    runner_seen_at INTEGER,
    started_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX huddle_voices_thread ON huddle_voices (thread_key);

-- One answer of the agent in a huddle: the run's instruction, then the spoken text.
CREATE TABLE huddle_voice_turns (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- No foreign key: the huddle's row goes when it ends, the turn stays with its thread.
    huddle_id TEXT NOT NULL,
    thread_key TEXT NOT NULL,
    -- The agent's message in the thread that its answer edits.
    message_id TEXT,
    -- asked: someone spoke to the agent; comment: the gate found something useful to say. Status: running (the
    -- agent works), answered (its answer waits for the voice), spoken, quiet (nothing to say) or failed (too late).
    reason TEXT NOT NULL CHECK (reason IN ('asked', 'comment')),
    status TEXT NOT NULL CHECK (status IN ('running', 'answered', 'spoken', 'quiet', 'failed')),
    prompt TEXT,
    answer TEXT CHECK (answer IS NULL OR length(answer) <= 4000),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX huddle_voice_turns_thread ON huddle_voice_turns (thread_key);
CREATE INDEX huddle_voice_turns_message ON huddle_voice_turns (message_id);
