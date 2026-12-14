-- Rollback of migration 20261214074332_search_indexes (upstream 20261202205014) on Postgres, for an older binary (it
-- refuses a newer schema). Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the unified search indexes (rebuilt by the fill job if the migration runs again) and ⌘K's recent items
-- (search_visits). page_search keeps its rows; its trigger functions go back to 20261203164523_page_databases.
-- The btree_gin extension stays (harmless, and other databases of the server may use it).
BEGIN;
DROP TRIGGER search_tasks_insert ON tasks;
DROP TRIGGER search_tasks_update ON tasks;
DROP TRIGGER search_tasks_delete ON tasks;
DROP TRIGGER search_task_comments_insert ON task_comments;
DROP TRIGGER search_task_comments_update ON task_comments;
DROP TRIGGER search_task_comments_delete ON task_comments;
DROP TRIGGER search_page_comments_insert ON page_comments;
DROP TRIGGER search_page_comments_update ON page_comments;
DROP TRIGGER search_page_comments_delete ON page_comments;
DROP TRIGGER search_chat_insert ON chat_messages;
DROP TRIGGER search_chat_update ON chat_messages;
DROP TRIGGER search_chat_delete ON chat_messages;
DROP TRIGGER search_mail_delete ON mail_threads;
DROP FUNCTION search_tasks_write_fn();
DROP FUNCTION search_tasks_delete_fn();
DROP FUNCTION search_task_comments_write_fn();
DROP FUNCTION search_task_comments_delete_fn();
DROP FUNCTION search_page_comments_write_fn();
DROP FUNCTION search_page_comments_delete_fn();
DROP FUNCTION search_chat_write_fn();
DROP FUNCTION search_chat_delete_fn();
DROP FUNCTION search_mail_delete_fn();

CREATE OR REPLACE FUNCTION page_search_insert_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO page_search_rows (page_id) VALUES (NEW.id);
    INSERT INTO page_search (rowid, title, body, props)
    VALUES (
        (SELECT id FROM page_search_rows WHERE page_id = NEW.id),
        replace(replace(NEW.title, chr(2), ''), chr(3), ''),
        replace(replace(NEW.content_text, chr(2), ''), chr(3), ''),
        replace(replace(coalesce(NEW.property_text, ''), chr(2), ''), chr(3), '')
    );
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION page_search_update_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE page_search
    SET title = replace(replace(NEW.title, chr(2), ''), chr(3), ''),
        body = replace(replace(NEW.content_text, chr(2), ''), chr(3), ''),
        props = replace(replace(coalesce(NEW.property_text, ''), chr(2), ''), chr(3), '')
    WHERE rowid = (SELECT id FROM page_search_rows WHERE page_id = NEW.id);
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION page_search_delete_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM page_search
    WHERE rowid = (SELECT id FROM page_search_rows WHERE page_id = OLD.id);
    DELETE FROM page_search_rows WHERE page_id = OLD.id;
    RETURN NULL;
END;
$$;

DROP TABLE search_tasks;
DROP TABLE search_task_comments;
DROP TABLE search_pages;
DROP TABLE search_page_comments;
DROP TABLE search_chat;
DROP TABLE search_mail;
DROP TABLE search_visits;
DROP TABLE search_fill;
DROP TABLE search_rows;
DELETE FROM schema_migrations WHERE version = 20261214074332;
COMMIT;
