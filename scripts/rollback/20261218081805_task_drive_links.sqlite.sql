.bail on
-- Rollback of migration 20261218081805_task_drive_links on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the links between tasks and Drive items (the tasks and the Drive items stay).
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE task_drive_links;
DELETE FROM schema_migrations WHERE version = 20261218081805;
COMMIT;
