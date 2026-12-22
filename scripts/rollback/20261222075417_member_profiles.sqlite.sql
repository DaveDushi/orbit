.bail on
-- Rollback of migration 20261222075417_member_profiles on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: each member's separate workspace profiles (title, pronouns, bio, phone per workspace); account profiles stay.
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE member_profiles;
DELETE FROM schema_migrations WHERE version = 20261222075417;
COMMIT;
