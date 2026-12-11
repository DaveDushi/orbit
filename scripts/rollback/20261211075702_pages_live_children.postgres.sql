\set ON_ERROR_STOP on
-- Rollback of migration 20261211075702_pages_live_children on postgres, for an older binary. Lost: nothing.
BEGIN;
DROP INDEX pages_workspace_parent_deleted;
DELETE FROM schema_migrations WHERE version = 20261211075702;
COMMIT;
