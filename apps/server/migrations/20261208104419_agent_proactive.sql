-- SQLite. Postgres: postgres/20261208104419_agent_proactive.sql.
--
-- Agents that act on their own: follow-ups an agent sets for itself, and a heartbeat per agent and person. Times are
-- UTC milliseconds. Both start runs through the routines loop (server/internal/scheduled/proactive.go).

-- A follow-up (a self-trigger) that an agent set in a run of `user_id`: at `next_run_at` (once: `schedule` NULL;
-- recurring: a 5-field cron in `time_zone`) the agent wakes up in the same thread (`thread_key`, `root_message_id`,
-- NULL in a DM's main list) as that person, with `note` (why it was set and what to do then).
CREATE TABLE agent_followups (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    conversation_id TEXT NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    root_message_id TEXT,
    thread_key TEXT NOT NULL,
    title TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
    note TEXT NOT NULL CHECK (length(note) BETWEEN 1 AND 4000),
    schedule TEXT,
    time_zone TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('active', 'done', 'cancelled')),
    next_run_at INTEGER,
    last_run_at INTEGER,
    last_error TEXT,
    runs INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    CHECK (status = 'active' OR next_run_at IS NULL)
);
CREATE INDEX agent_followups_due ON agent_followups (next_run_at) WHERE status = 'active';
CREATE INDEX agent_followups_person ON agent_followups (workspace_id, user_id, agent_user_id);

-- A heartbeat: the agent wakes up for `user_id` every `every_hours` from `start_hour` to `end_hour` (inclusive) in
-- `time_zone`, on weekdays (and weekends when `weekends` = 1), in their DM with it. `enabled` is 0 or 1.
CREATE TABLE agent_heartbeats (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    every_hours INTEGER NOT NULL CHECK (every_hours BETWEEN 1 AND 12),
    start_hour INTEGER NOT NULL CHECK (start_hour BETWEEN 0 AND 23),
    end_hour INTEGER NOT NULL CHECK (end_hour BETWEEN 0 AND 23),
    weekends INTEGER NOT NULL CHECK (weekends IN (0, 1)),
    time_zone TEXT NOT NULL,
    next_beat_at INTEGER,
    last_beat_at INTEGER,
    last_outcome TEXT,
    last_error TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, agent_user_id, user_id),
    CHECK (start_hour <= end_hour)
);
CREATE INDEX agent_heartbeats_due ON agent_heartbeats (next_beat_at) WHERE enabled = 1;

-- One wake-up run (`id` is the agent input's `message_id`): what the agent read (`context`) and what it did:
-- `quiet` (no message), `messaged`, `failed`.
CREATE TABLE agent_wake_runs (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('followup', 'heartbeat')),
    followup_id TEXT REFERENCES agent_followups(id) ON DELETE SET NULL,
    context TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('started', 'quiet', 'messaged', 'failed')),
    error TEXT,
    started_at INTEGER NOT NULL,
    finished_at INTEGER
);
CREATE INDEX agent_wake_runs_person ON agent_wake_runs (workspace_id, agent_user_id, user_id, started_at);
CREATE INDEX agent_wake_runs_started ON agent_wake_runs (started_at) WHERE status = 'started';

-- Custom agents that may set reminders may set follow-ups and their heartbeat too.
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM (SELECT value FROM json_each(agent_profiles.tools)
    UNION ALL SELECT 'set_followup' UNION ALL SELECT 'list_followups' UNION ALL SELECT 'update_followup'
    UNION ALL SELECT 'set_heartbeat'))
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'remind_me')
    AND NOT EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'set_followup');
