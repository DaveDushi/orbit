-- Rollback of migration 20261218081805_task_drive_links on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the links between tasks and Drive items (the tasks and the Drive items stay).
BEGIN;
DROP TABLE task_drive_links;
DELETE FROM schema_migrations WHERE version = 20261218081805;
COMMIT;
