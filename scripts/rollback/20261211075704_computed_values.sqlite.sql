.bail on
-- Rollback of migration 20261211075704_computed_values on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the stored formula and rollup values (the older binary computes them on read).
BEGIN;
DROP TRIGGER page_relations_computed_delete;
DROP TRIGGER page_relations_computed_update;
DROP TRIGGER page_relations_computed_insert;
DROP TRIGGER database_templates_computed_delete;
DROP TRIGGER database_templates_computed_insert;
DROP TRIGGER pages_computed_trash;
DROP TRIGGER pages_computed_update;
DROP TRIGGER pages_computed_insert;
DROP TRIGGER page_property_values_computed_delete;
DROP TRIGGER page_property_values_computed_update;
DROP TRIGGER page_property_values_computed_insert;
DROP TRIGGER page_computed_mark;
DROP VIEW page_computed_marks;
DROP TABLE page_computed_dirty;
DROP TABLE page_computed_items;
DROP TABLE page_computed_values;
DROP TABLE page_computed_sources;
DROP TABLE page_computed_properties;
DELETE FROM schema_migrations WHERE version = 20261211075704;
COMMIT;
