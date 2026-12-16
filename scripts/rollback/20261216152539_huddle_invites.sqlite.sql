.bail on
-- Rollback of migration 20261216152539_huddle_invites on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the invitations and rings of huddles that were live.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE huddle_invites;
DELETE FROM schema_migrations WHERE version = 20261216152539;
COMMIT;
