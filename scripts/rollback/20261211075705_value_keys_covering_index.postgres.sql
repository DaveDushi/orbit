\set ON_ERROR_STOP on
-- Rollback of migration 20261211075705_value_keys_covering_index on postgres, for an older binary. Lost: nothing.
BEGIN;
DROP INDEX page_property_values_keys;
DELETE FROM schema_migrations WHERE version = 20261211075705;
COMMIT;
