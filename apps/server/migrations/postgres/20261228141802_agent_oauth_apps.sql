-- Postgres: the same change as ../20261228141802_agent_oauth_apps.sql.
--
-- OAuth apps a workspace registered by hand (server/internal/agent/oauth_apps.go): an authorization server that has
-- neither dynamic client registration nor client ID metadata documents (Google) needs a client made in its own
-- console. An owner or admin pastes its client ID and secret once; every connector whose sign-in goes to that
-- authorization server (by its issuer) uses it. The secret is sealed with the app key and never shown again.
CREATE TABLE agent_oauth_apps (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    app TEXT NOT NULL CHECK (length(app) BETWEEN 1 AND 64),
    client_id TEXT NOT NULL CHECK (length(client_id) BETWEEN 1 AND 1024),
    sealed_client_secret BYTEA NOT NULL,
    updated_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (workspace_id, app)
);
