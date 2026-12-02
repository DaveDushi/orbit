-- Postgres: the same change as apps/server/migrations/20261202143046_external_agent_push_format.sql
-- How an external agent's pushes are signed: `orbit` (Slack's `v0` signature with the secret Orbit made) or
-- `logicpair` (LogicPair's automation trigger, with the secret LogicPair made: `x-lp-signature`). A LogicPair push only
-- starts the routine, so a 2xx does not acknowledge the input: the routine reads it with `wait_for_messages`.
ALTER TABLE agent_profiles ADD COLUMN push_format TEXT NOT NULL DEFAULT 'orbit'
    CHECK (push_format IN ('orbit', 'logicpair'));
