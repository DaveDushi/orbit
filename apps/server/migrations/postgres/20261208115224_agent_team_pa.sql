-- Postgres: the same change as ../20261208115224_agent_team_pa.sql.

-- The workspace's Team PA: the agent, the channel where its team beat posts (NULL: the workspace's default channel),
-- its beats per workday (1: 9:00, 2: 9:00 and 14:00 in the driver's time zone), and the owner or admin who set it, as
-- whom the team beat runs.
CREATE TABLE agent_team_pa (
    workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    conversation_id TEXT REFERENCES chat_conversations(id) ON DELETE SET NULL,
    beats_per_day BIGINT NOT NULL CHECK (beats_per_day IN (1, 2)),
    driver_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    next_beat_at BIGINT,
    last_beat_at BIGINT,
    last_outcome TEXT,
    last_error TEXT,
    updated_at BIGINT NOT NULL
);
CREATE INDEX agent_team_pa_due ON agent_team_pa (next_beat_at);

-- 1: a team beat (in the Team PA's channel); 0: a person's beat or follow-up.
ALTER TABLE agent_wake_runs ADD COLUMN team BIGINT NOT NULL DEFAULT 0;

-- Who handled what: an agent nudged about or acted on an item (task:<id>, thread:<root id>, message:<id>) for a
-- person (NULL: the team, in a channel). Another agent stays quiet about the same item for a while.
CREATE TABLE agent_nudges (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    item TEXT NOT NULL CHECK (length(item) BETWEEN 3 AND 120),
    source TEXT NOT NULL,
    created_at BIGINT NOT NULL
);
CREATE INDEX agent_nudges_item ON agent_nudges (workspace_id, item, created_at);
CREATE INDEX agent_nudges_recent ON agent_nudges (workspace_id, created_at);

-- Custom agents that may set follow-ups may hand a job over to the other PA too.
UPDATE agent_profiles SET tools = (tools::jsonb || '["handover"]'::jsonb)::text
WHERE tools::jsonb @> '["set_followup"]'::jsonb AND NOT (tools::jsonb @> '["handover"]'::jsonb);
