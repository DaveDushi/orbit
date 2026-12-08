-- Postgres: the same change as ../20261208073515_agent_default_sandbox.sql.
ALTER TABLE agent_default_profiles ADD COLUMN sandbox_shell BIGINT NOT NULL DEFAULT 0 CHECK (sandbox_shell IN (0, 1));
