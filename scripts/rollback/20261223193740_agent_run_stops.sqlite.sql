.bail on
-- Rollback of migration 20261223193740_agent_run_stops on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the stop requests of agent runs (all are done or moot once the server stops).
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE agent_run_stops;
DELETE FROM schema_migrations WHERE version = 20261223193740;
COMMIT;
