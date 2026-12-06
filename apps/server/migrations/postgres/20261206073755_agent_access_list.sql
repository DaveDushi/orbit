-- Postgres: the same change as apps/server/migrations/20261206073755_agent_access_list.sql
-- Who can use an agent (internal or external): `selected_users_only` 0 = everyone in the workspace (as before),
-- 1 = only the people in `agent_profile_users`. Others cannot DM it, mention it, assign it tasks or start it.
ALTER TABLE agent_profiles ADD COLUMN selected_users_only BIGINT NOT NULL DEFAULT 0 CHECK (selected_users_only IN (0, 1));

CREATE TABLE agent_profile_users (
    agent_id TEXT NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (agent_id, user_id)
);
