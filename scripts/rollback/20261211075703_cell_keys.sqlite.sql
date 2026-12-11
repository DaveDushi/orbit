.bail on
-- Rollback of migration 20261211075703_cell_keys on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the sort and filter keys of stored values and titles, and the items of multi-value cells (the older binary
-- reads value_json). A later deploy of this migration fills them again (job docs.cell_keys).
BEGIN;
DROP INDEX pages_title_key_missing;
ALTER TABLE pages DROP COLUMN title_key;
DROP TABLE page_property_items;
DROP INDEX page_property_values_keys_missing;
DROP INDEX page_property_values_date_key;
DROP INDEX page_property_values_text_key;
DROP INDEX page_property_values_num_key;
ALTER TABLE page_property_values DROP COLUMN keys_version;
ALTER TABLE page_property_values DROP COLUMN date_day;
ALTER TABLE page_property_values DROP COLUMN date_end_key;
ALTER TABLE page_property_values DROP COLUMN date_key;
ALTER TABLE page_property_values DROP COLUMN text_key;
ALTER TABLE page_property_values DROP COLUMN num_key;
DELETE FROM schema_migrations WHERE version = 20261211075703;
COMMIT;
