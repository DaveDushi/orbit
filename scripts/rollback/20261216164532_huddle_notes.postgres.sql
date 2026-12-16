-- Rollback of migration 20261216164532_huddle_notes on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: every huddle transcript, the agents' huddle notes (the "Huddle notes" chat messages stay) and the settings.
BEGIN;
DROP TABLE huddle_note_drafts;
DROP TABLE huddle_note_people;
DROP TABLE huddle_note_segments;
DROP TABLE huddle_notes;
DROP TABLE huddle_notes_settings;
DELETE FROM schema_migrations WHERE version = 20261216164532;
COMMIT;
