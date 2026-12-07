-- Postgres: the same change as apps/server/migrations/20261207122823_agent_ask_choice.sql
--
-- The agent each person's Ask bar uses in a workspace (`server/internal/agent/ask.go`). No row: the default choice
-- (the default agent when it can run for the person, else the first workspace-paid agent that can).
CREATE TABLE agent_ask_choices (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (workspace_id, user_id)
);
