.bail on
-- Rollback of migration 20261211075705_value_keys_covering_index on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: nothing (an index).
BEGIN;
DROP INDEX page_property_values_keys;
DELETE FROM schema_migrations WHERE version = 20261211075705;
COMMIT;
