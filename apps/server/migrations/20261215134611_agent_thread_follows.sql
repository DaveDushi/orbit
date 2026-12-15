-- SQLite
-- Agents follow chat threads (docs/agent.md, "Threads the agent follows"): an agent follows a thread once it was
-- mentioned in it or replied in it, so a person's later reply there wakes it without a mention. Such a wake first asks
-- a cheap model whether to answer (agent_reply_checks keeps the model, the decision and the tokens; no content).
-- stopped_at: a person stopped it ("stop following", the thread menu); only a new mention starts it again.
-- Rollback: scripts/rollback/20261215134611_agent_thread_follows.sqlite.sql.
CREATE TABLE agent_thread_follows (
    conversation_id TEXT NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    root_message_id TEXT NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    active_at INTEGER NOT NULL,
    stopped_at INTEGER,
    PRIMARY KEY (conversation_id, root_message_id, agent_user_id)
);

ALTER TABLE agent_inputs ADD COLUMN followed INTEGER NOT NULL DEFAULT 0 CHECK (followed IN (0, 1));
CREATE INDEX agent_inputs_followed ON agent_inputs (root_message_id, created_at) WHERE followed = 1;

CREATE TABLE agent_reply_checks (
    message_id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    model TEXT NOT NULL,
    respond INTEGER NOT NULL CHECK (respond IN (0, 1)),
    invalid INTEGER NOT NULL CHECK (invalid IN (0, 1)),
    tokens INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX agent_reply_checks_workspace ON agent_reply_checks (workspace_id, created_at);
