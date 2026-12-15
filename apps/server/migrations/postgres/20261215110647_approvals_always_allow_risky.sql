-- Postgres: the same change as apps/server/migrations/20261215110647_approvals_always_allow_risky.sql
-- Always allow for every approval, also a risky one (agent::approval_policy). agent_approval_rules.risky: why the
-- rule's action is risky (Settings marks it), NULL when it is not. The questions keep it with the rule they offer
-- (rule_risky). agent_approval_never_ask: a person's "Never ask" for one agent in a workspace (agent: 'default' or
-- the custom agent's bot user id; no foreign key, so the rollback can drop it): every approval of that agent for
-- that person runs without a question, and is audited.
-- Rollback: scripts/rollback/20261215110647_approvals_always_allow_risky.postgres.sql.
ALTER TABLE agent_approval_rules ADD COLUMN risky TEXT;
ALTER TABLE agent_integration_approvals ADD COLUMN rule_risky TEXT;
ALTER TABLE agent_drive_approvals ADD COLUMN rule_risky TEXT;
CREATE TABLE agent_approval_never_ask (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    PRIMARY KEY (workspace_id, user_id, agent)
);
