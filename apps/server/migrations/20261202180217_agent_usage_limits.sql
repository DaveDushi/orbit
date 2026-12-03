-- SQLite
-- An agent whose last run failed because the model provider's usage limit (or quota) was reached: it shows as offline
-- (`agent::presence`) until a run succeeds or `resets_at` passes. No row: the agent has usage left.
CREATE TABLE agent_usage_limits (
    agent_user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    limited_at INTEGER NOT NULL,
    resets_at INTEGER
);
