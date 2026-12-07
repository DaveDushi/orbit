-- Rollback of migration 20261207132343_agent_relays on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: open relays of Donna's direct messages (replies no longer come back into the thread).
PRAGMA foreign_keys = ON;
BEGIN;
DROP INDEX agent_relays_open;
DROP TABLE agent_relays;
DELETE FROM schema_migrations WHERE version = 20261207132343;
COMMIT;
