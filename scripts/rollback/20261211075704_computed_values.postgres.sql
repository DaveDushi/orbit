\set ON_ERROR_STOP on
-- Rollback of migration 20261211075704_computed_values on postgres, for an older binary. Lost: the stored formula
-- and rollup values (the older binary computes them on read).
BEGIN;
DROP TRIGGER page_relations_computed_update ON page_relations;
DROP TRIGGER page_relations_computed_write ON page_relations;
DROP TRIGGER database_templates_computed ON database_templates;
DROP TRIGGER pages_computed_trash ON pages;
DROP TRIGGER pages_computed_update ON pages;
DROP TRIGGER pages_computed_insert ON pages;
DROP TRIGGER page_property_values_computed_update ON page_property_values;
DROP TRIGGER page_property_values_computed_write ON page_property_values;
DROP FUNCTION page_relations_computed_fn();
DROP FUNCTION database_templates_computed_fn();
DROP FUNCTION pages_computed_trash_fn();
DROP FUNCTION pages_computed_fn();
DROP FUNCTION page_property_values_computed_fn();
DROP FUNCTION page_computed_mark(TEXT, TEXT, BOOLEAN);
DROP TABLE page_computed_dirty;
DROP TABLE page_computed_items;
DROP TABLE page_computed_values;
DROP TABLE page_computed_sources;
DROP TABLE page_computed_properties;
DELETE FROM schema_migrations WHERE version = 20261211075704;
COMMIT;
