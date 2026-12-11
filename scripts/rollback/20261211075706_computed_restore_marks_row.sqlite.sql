.bail on
-- Rollback of migration 20261211075706_computed_restore_marks_row on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: nothing. The trash trigger goes back to its text in 20261211075704_computed_values.
BEGIN;
DROP TRIGGER pages_computed_trash;
CREATE TRIGGER pages_computed_trash AFTER UPDATE OF deleted_at ON pages
    WHEN OLD.deleted_at IS NOT NEW.deleted_at
BEGIN
    INSERT INTO page_computed_marks (page_id, database_id, own) VALUES (NEW.id, NEW.parent_id, 0);
    UPDATE page_computed_properties SET ready = 0
        WHERE NEW.deleted_at IS NULL AND database_id = NEW.parent_id AND ready = 1;
END;
DELETE FROM schema_migrations WHERE version = 20261211075706;
COMMIT;
