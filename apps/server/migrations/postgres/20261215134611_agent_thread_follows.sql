-- Postgres: the same change as apps/server/migrations/20261215134611_agent_thread_follows.sql
-- Rollback: scripts/rollback/20261215134611_agent_thread_follows.postgres.sql.
CREATE TABLE agent_thread_follows (
    conversation_id TEXT NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    root_message_id TEXT NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    active_at BIGINT NOT NULL,
    stopped_at BIGINT,
    PRIMARY KEY (conversation_id, root_message_id, agent_user_id)
);

ALTER TABLE agent_inputs ADD COLUMN followed BIGINT NOT NULL DEFAULT 0 CHECK (followed IN (0, 1));
CREATE INDEX agent_inputs_followed ON agent_inputs (root_message_id, created_at) WHERE followed = 1;

CREATE TABLE agent_reply_checks (
    message_id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    model TEXT NOT NULL,
    respond BIGINT NOT NULL CHECK (respond IN (0, 1)),
    invalid BIGINT NOT NULL CHECK (invalid IN (0, 1)),
    tokens BIGINT NOT NULL,
    created_at BIGINT NOT NULL
);
CREATE INDEX agent_reply_checks_workspace ON agent_reply_checks (workspace_id, created_at);
