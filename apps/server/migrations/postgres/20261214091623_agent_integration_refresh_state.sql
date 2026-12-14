-- Postgres: the same change as apps/server/migrations/20261214091623_agent_integration_refresh_state.sql
ALTER TABLE agent_integrations ADD COLUMN oauth_invalid_reason TEXT;
ALTER TABLE agent_integrations ADD COLUMN oauth_refresh_until BIGINT;
