.bail on
-- Rollback of migration 20261214074332_search_indexes (upstream 20261202205014) on SQLite, for an older binary (it
-- refuses a newer schema). Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the unified search indexes (rebuilt from the items by the fill job if the migration runs again) and the
-- recent items of ⌘K (search_visits). The older indexes page_search, chat_search and mail_search stay complete: the
-- migration kept writing them. The page_search triggers go back to their form of 20261203164523_page_databases.
BEGIN;
DROP TRIGGER search_tasks_insert;
DROP TRIGGER search_tasks_update;
DROP TRIGGER search_tasks_delete;
DROP TRIGGER search_task_comments_insert;
DROP TRIGGER search_task_comments_update;
DROP TRIGGER search_task_comments_delete;
DROP TRIGGER search_page_comments_insert;
DROP TRIGGER search_page_comments_update;
DROP TRIGGER search_page_comments_delete;
DROP TRIGGER search_chat_insert;
DROP TRIGGER search_chat_update;
DROP TRIGGER search_chat_delete;
DROP TRIGGER search_mail_delete;
DROP TRIGGER page_search_insert;
DROP TRIGGER page_search_update;
DROP TRIGGER page_search_delete;

CREATE TRIGGER page_search_insert
AFTER INSERT ON pages
BEGIN
    INSERT INTO page_search_rows (page_id) VALUES (NEW.id);
    INSERT INTO page_search (rowid, title, body, props)
    VALUES (
        (SELECT id FROM page_search_rows WHERE page_id = NEW.id),
        replace(replace(NEW.title, char(2), ''), char(3), ''),
        replace(replace(NEW.content_text, char(2), ''), char(3), ''),
        replace(replace(coalesce(NEW.property_text, ''), char(2), ''), char(3), '')
    );
END;

CREATE TRIGGER page_search_update
AFTER UPDATE OF title, content_text, property_text ON pages
WHEN NEW.title IS NOT OLD.title OR NEW.content_text IS NOT OLD.content_text
    OR NEW.property_text IS NOT OLD.property_text
BEGIN
    UPDATE page_search
    SET title = replace(replace(NEW.title, char(2), ''), char(3), ''),
        body = replace(replace(NEW.content_text, char(2), ''), char(3), ''),
        props = replace(replace(coalesce(NEW.property_text, ''), char(2), ''), char(3), '')
    WHERE rowid = (SELECT id FROM page_search_rows WHERE page_id = NEW.id);
END;

CREATE TRIGGER page_search_delete
AFTER DELETE ON pages
BEGIN
    DELETE FROM page_search
    WHERE rowid = (SELECT id FROM page_search_rows WHERE page_id = OLD.id);
    DELETE FROM page_search_rows WHERE page_id = OLD.id;
END;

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
