.bail on
-- Rollback of migration 20261214074023_home_layout_columns_start_page on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: each person's Home columns and start page (the Home cards stay).
BEGIN;
ALTER TABLE home_layouts DROP COLUMN start_page;
ALTER TABLE home_layouts DROP COLUMN column_count;
DELETE FROM schema_migrations WHERE version = 20261214074023;
COMMIT;
