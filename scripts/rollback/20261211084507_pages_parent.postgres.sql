\set ON_ERROR_STOP on
-- Rollback of migration 20261211084507_pages_parent on postgres, for an older binary. Lost: nothing.
BEGIN;
DROP INDEX pages_parent;
DELETE FROM schema_migrations WHERE version = 20261211084507;
COMMIT;
