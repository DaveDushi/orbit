-- Rollback of migration 20261220151520_cloud_browser on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: Admin → Cloud browser settings and each person's browser choice for agents. The sealed profiles on the
-- browser host stay (deploy/cloud-browser/README.md removes them).
BEGIN;
DROP TABLE cloud_browser_users;
DROP TABLE cloud_browser_settings;
DELETE FROM schema_migrations WHERE version = 20261220151520;
COMMIT;
