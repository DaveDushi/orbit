-- Rollback of migration 20261214113531_app_bookmarks on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: everyone's own bookmarks and the remembered framing checks of the apps.
BEGIN;
DROP TABLE personal_bookmarks;
ALTER TABLE workspace_apps DROP COLUMN frame_checked_at;
ALTER TABLE workspace_apps DROP COLUMN frame_allowed;
DELETE FROM schema_migrations WHERE version = 20261214113531;
COMMIT;
