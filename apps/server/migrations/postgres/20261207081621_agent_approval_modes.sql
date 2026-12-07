-- Postgres: the same change as apps/server/migrations/20261207081621_agent_approval_modes.sql
-- How often the team agent asks its driver for a "yes" (`agent::approval_policy`). Per driver and workspace:
-- `ask_all` (the default, as before: every write asks) or `risky_only` (only risky actions ask). Risky actions
-- always ask, in both modes, and no rule can allow them.
CREATE TABLE agent_approval_modes (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    mode TEXT NOT NULL CHECK (mode IN ('ask_all', 'risky_only')),
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (workspace_id, user_id)
);

-- A driver's "Always allow": later actions with the same `rule_key` (an integration and its operation, or an
-- Orbit tool) run for this driver in this workspace without a question.
CREATE TABLE agent_approval_rules (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    integration_id TEXT REFERENCES agent_integrations(id) ON DELETE CASCADE,
    rule_key TEXT NOT NULL,
    label TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    UNIQUE (workspace_id, user_id, rule_key)
);

-- The rule a question offers ("Always allow"); NULL for a risky action, which no rule can allow.
ALTER TABLE agent_integration_approvals ADD COLUMN rule_key TEXT;
ALTER TABLE agent_integration_approvals ADD COLUMN rule_label TEXT;
ALTER TABLE agent_drive_approvals ADD COLUMN rule_key TEXT;
ALTER TABLE agent_drive_approvals ADD COLUMN rule_label TEXT;
