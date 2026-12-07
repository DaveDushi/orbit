-- Rollback of migration 20261207122823_agent_ask_choice on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: each person's Ask bar agent choice.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_ask_choices;
DELETE FROM schema_migrations WHERE version = 20261207122823;
COMMIT;
