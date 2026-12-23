-- Postgres: the same change as ../20261223193528_connectors.sql.
--
-- Connectors (.ai/connectors-ux.md, server/internal/agent/connectors.go): who signs in to an agent integration, and
-- a sign-in per person besides the shared one of the team.
--
-- connect_mode: 'team' (one shared sign-in by an owner or admin, as before), 'personal' (each person signs in with
-- their own account; Orbit uses it only in that person's runs) or 'either' (a person's own first, else the team's).
-- catalog_id: the Connectors catalog entry it was added from (NULL: added by hand).
ALTER TABLE agent_integrations ADD COLUMN connect_mode TEXT NOT NULL DEFAULT 'team'
    CHECK (connect_mode IN ('team', 'personal', 'either'));
ALTER TABLE agent_integrations ADD COLUMN catalog_id TEXT CHECK (catalog_id IS NULL OR length(catalog_id) BETWEEN 1 AND 64);

-- A person's own sign-in to an MCP server (OAuth). The same columns as the team's on agent_integrations: the tokens
-- and the registered client sealed with the app key, what the person sees, the refresh lease and the expiry notice.
CREATE TABLE agent_integration_user_connections (
    integration_id TEXT NOT NULL REFERENCES agent_integrations(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    oauth_sealed_connection BYTEA NOT NULL,
    oauth_account TEXT,
    oauth_connected_at BIGINT NOT NULL,
    oauth_grant_expires_at BIGINT,
    oauth_invalid_at BIGINT,
    oauth_invalid_reason TEXT,
    oauth_refresh_until BIGINT,
    oauth_expiry_notice_at BIGINT,
    PRIMARY KEY (integration_id, user_id)
);

CREATE INDEX agent_integration_user_connections_user ON agent_integration_user_connections (user_id);

-- A started Connect for the person's own sign-in (1) or the team's (0).
ALTER TABLE agent_integration_oauth_states ADD COLUMN personal BIGINT NOT NULL DEFAULT 0;
