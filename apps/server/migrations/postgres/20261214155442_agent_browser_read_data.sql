-- Postgres: the same change as apps/server/migrations/20261214155442_agent_browser_read_data.sql
-- Rollback: scripts/rollback/20261214155442_agent_browser_read_data.postgres.sql.
ALTER TABLE agent_browser_sites ADD COLUMN read_data BIGINT NOT NULL DEFAULT 0;
