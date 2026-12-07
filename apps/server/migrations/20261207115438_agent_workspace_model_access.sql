-- SQLite. Postgres: postgres/20261207115438_agent_workspace_model_access.sql.
--
-- Workspace agents: an agent card is paid by the person who asks (`personal`, each person's ChatGPT) or by the
-- workspace (`workspace`, a model key that an owner or admin sets). See `server/internal/agent/model_access.go`.
ALTER TABLE agent_profiles ADD COLUMN billing TEXT NOT NULL DEFAULT 'personal' CHECK (billing IN ('personal', 'workspace'));
ALTER TABLE agent_default_profiles ADD COLUMN billing TEXT NOT NULL DEFAULT 'personal' CHECK (billing IN ('personal', 'workspace'));

-- A workspace's model key per provider (only `anthropic` now), sealed with the app key. Only Orbit's model proxy
-- opens it; the sidecar and the browser never see it (`last4` is shown). `budget_micros`: the monthly limit in
-- millionths of a US dollar, NULL for none.
CREATE TABLE agent_model_keys (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    provider TEXT NOT NULL CHECK (provider IN ('anthropic')),
    sealed BLOB NOT NULL,
    last4 TEXT NOT NULL,
    model TEXT NOT NULL,
    budget_micros INTEGER CHECK (budget_micros IS NULL OR budget_micros >= 0),
    updated_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, provider)
);

-- Model use on a workspace key, per month (UTC, YYYY-MM), agent, person who asked and model. The proxy adds each
-- call's tokens and cost.
CREATE TABLE agent_model_usage (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    month TEXT NOT NULL,
    agent_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    model TEXT NOT NULL,
    requests INTEGER NOT NULL DEFAULT 0,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    cost_micros INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, month, agent_user_id, user_id, provider, model)
);

-- Budget notices sent to owners and admins: one per workspace, month and level (80 or 100 %).
CREATE TABLE agent_model_budget_notices (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    month TEXT NOT NULL,
    level INTEGER NOT NULL CHECK (level IN (80, 100)),
    sent_at INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, month, level)
);
