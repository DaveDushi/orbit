-- SQLite. Postgres: postgres/20261208112810_agent_heartbeat_auto.sql.
--
-- The heartbeat is on by default for people who use an agent, and each beat asks a cheap model first
-- (server/internal/scheduled/proactive.go, apps/agent/src/triage.ts).

-- 'user': the person (or the agent for them) set it, and it wins; 'default': Orbit set it from the default rule.
ALTER TABLE agent_heartbeats ADD COLUMN source TEXT NOT NULL DEFAULT 'user';

-- The triage of a beat: the check model, whether it decided to act (0/1), its tokens, and 1 when its answer was not
-- valid JSON (then it did not act). No content.
ALTER TABLE agent_wake_runs ADD COLUMN triage_model TEXT;
ALTER TABLE agent_wake_runs ADD COLUMN triage_act INTEGER;
ALTER TABLE agent_wake_runs ADD COLUMN triage_tokens INTEGER;
ALTER TABLE agent_wake_runs ADD COLUMN triage_invalid INTEGER;

-- Installation admin: the ChatGPT model of the heartbeat check; NULL: the cheapest one.
ALTER TABLE agent_model_settings ADD COLUMN heartbeat_model TEXT;

-- Owners and admins: an agent's heartbeat is on by default in the workspace unless a row says 0.
CREATE TABLE agent_heartbeat_defaults (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    updated_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, agent_user_id)
);
