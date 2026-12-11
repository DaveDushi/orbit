.bail on
-- Rollback of migration 20261211084507_pages_parent on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: nothing (an index).
BEGIN;
DROP INDEX pages_parent;
DELETE FROM schema_migrations WHERE version = 20261211084507;
COMMIT;
