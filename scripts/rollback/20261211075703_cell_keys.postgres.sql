\set ON_ERROR_STOP on
-- Rollback of migration 20261211075703_cell_keys on postgres, for an older binary. Lost: the sort and filter keys of
-- stored values and titles, and the items of multi-value cells (job docs.cell_keys fills them again).
BEGIN;
DROP INDEX pages_title_key_missing;
ALTER TABLE pages DROP COLUMN title_key;
DROP TABLE page_property_items;
DROP INDEX page_property_values_keys_missing;
DROP INDEX page_property_values_date_key;
DROP INDEX page_property_values_text_key;
DROP INDEX page_property_values_num_key;
ALTER TABLE page_property_values DROP COLUMN keys_version, DROP COLUMN date_day, DROP COLUMN date_end_key,
    DROP COLUMN date_key, DROP COLUMN text_key, DROP COLUMN num_key;
DELETE FROM schema_migrations WHERE version = 20261211075703;
COMMIT;
