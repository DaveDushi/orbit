-- SQLite. Postgres: postgres/20261223133528_doc_comment_agents.sql.
--
-- Agents in doc comments (agent/page_runs.go). A comment that mentions an agent the commenter may use, or a reply in
-- a thread that works with an agent, queues a run here in the transaction of that comment; the driver is the
-- commenter. Orbit starts a queued run when no other run of the thread is running; `id` is then also its
-- `agent_inputs` row, `prompt` its text (the anchored text, the doc and the thread), and `thread_key` its agent
-- thread (a later run of the same driver and agent in the page thread continues it). The agent writes its answer as
-- its own comment in the thread (`result_comment_id`; `page_comments.markdown` keeps the agent's Markdown).
-- A suggested edit (tool suggest_doc_edit) replaces the anchored text only when a person with edit rights accepts
-- it in their editor, and only while the anchored text is still `old_text`.

-- The agent the thread works with (the first agent mentioned in it); no foreign key, so a rollback can drop it.
ALTER TABLE page_threads ADD COLUMN agent_user_id TEXT;
ALTER TABLE page_comments ADD COLUMN markdown TEXT;

CREATE TABLE agent_page_runs (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL REFERENCES page_threads(id) ON DELETE CASCADE,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    driver_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    comment_id TEXT REFERENCES page_comments(id) ON DELETE SET NULL,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'done', 'cancelled')),
    reason TEXT,
    prompt TEXT,
    conversation_id TEXT,
    thread_key TEXT,
    root_message_id TEXT,
    result_comment_id TEXT REFERENCES page_comments(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    started_at INTEGER,
    finished_at INTEGER
);

-- One running run per page thread, on every server.
CREATE UNIQUE INDEX agent_page_runs_one_running ON agent_page_runs (thread_id) WHERE status = 'running';
CREATE INDEX agent_page_runs_thread ON agent_page_runs (thread_id, status);
CREATE INDEX agent_page_runs_queued ON agent_page_runs (created_at) WHERE status = 'queued';
CREATE INDEX agent_page_runs_key ON agent_page_runs (thread_key);
CREATE INDEX agent_page_runs_page ON agent_page_runs (page_id);

CREATE TABLE page_thread_suggestions (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL REFERENCES page_threads(id) ON DELETE CASCADE,
    run_id TEXT REFERENCES agent_page_runs(id) ON DELETE SET NULL,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    old_text TEXT NOT NULL,
    new_text TEXT NOT NULL,
    rationale TEXT,
    status TEXT NOT NULL CHECK (status IN ('pending', 'accepted', 'rejected', 'stale', 'replaced')),
    decided_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    decided_at INTEGER,
    created_at INTEGER NOT NULL
);

CREATE INDEX page_thread_suggestions_thread ON page_thread_suggestions (thread_id, created_at);
CREATE INDEX page_thread_suggestions_page ON page_thread_suggestions (page_id);
CREATE INDEX page_thread_suggestions_run ON page_thread_suggestions (run_id);
