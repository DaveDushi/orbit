\set ON_ERROR_STOP on
-- Rollback of migration 20261211075706_computed_restore_marks_row on postgres, for an older binary. Lost: nothing.
BEGIN;
CREATE OR REPLACE FUNCTION pages_computed_trash_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM page_computed_mark(NEW.id, NEW.parent_id, FALSE);
    IF NEW.deleted_at IS NULL THEN
        UPDATE page_computed_properties SET ready = 0
            WHERE database_id = NEW.parent_id AND ready = 1;
    END IF;
    RETURN NULL;
END;
$$;
DELETE FROM schema_migrations WHERE version = 20261211075706;
COMMIT;
