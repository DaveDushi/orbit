.bail on
-- Rollback of migration 20261216131110_huddles on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the Cloudflare Realtime app of Admin → Huddles (app id, sealed secret, TURN key, cap), the month's egress
-- estimate, and the rows of huddles that were live (a huddle cannot go on without the new binary).
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE huddle_usage;
DROP TABLE huddle_settings;
DROP TABLE huddle_tracks;
DROP TABLE huddle_participants;
DROP TABLE huddles;
DELETE FROM schema_migrations WHERE version = 20261216131110;
COMMIT;
