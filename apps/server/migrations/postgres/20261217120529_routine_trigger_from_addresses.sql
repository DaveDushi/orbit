-- Postgres: the same change as ../20261217120529_routine_trigger_from_addresses.sql.
ALTER TABLE agent_routine_triggers ADD COLUMN from_addresses TEXT NOT NULL DEFAULT '[]';
