-- Rollback of migration 20261214074023_home_layout_columns_start_page on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: each person's Home columns and start page (the Home cards stay).
BEGIN;
ALTER TABLE home_layouts DROP COLUMN start_page;
ALTER TABLE home_layouts DROP COLUMN column_count;
DELETE FROM schema_migrations WHERE version = 20261214074023;
COMMIT;
