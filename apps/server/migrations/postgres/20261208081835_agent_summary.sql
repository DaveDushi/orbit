-- Postgres: the same change as ../20261208081835_agent_summary.sql.
ALTER TABLE agent_profiles ADD COLUMN summary TEXT;
ALTER TABLE agent_default_profiles ADD COLUMN summary TEXT;
