.bail on
-- Rollback of migration 20261217145739_push_voip_devices on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the iPhones' PushKit tokens (the app registers its token again at its next start; until then a ring comes as
-- a normal push).
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE push_voip_devices;
DELETE FROM schema_migrations WHERE version = 20261217145739;
COMMIT;
