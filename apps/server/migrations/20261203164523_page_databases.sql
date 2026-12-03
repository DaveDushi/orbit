-- Docs databases, ported from upstream coollabsio/orbit 0086, 0088, 0090, 0091 and 0092 in one migration.
-- Upstream 0087 (board views check) and 0089 (filter groups) change existing rows only; 0088 sets the final
-- view type check, and a new install has no rows to convert.

-- upstream 0086_page_databases
-- Docs databases (P1): a page of kind 'database' holds typed properties, saved views and rows. A row
-- is a page whose parent is a database page; its property values live in page_property_values. The
-- title and the created/last edited properties store no value: they read the row's page columns.
ALTER TABLE pages ADD COLUMN kind TEXT NOT NULL DEFAULT 'page' CHECK (kind IN ('page', 'database'));

CREATE TRIGGER pages_kind_immutable
BEFORE UPDATE OF kind ON pages
WHEN NEW.kind <> OLD.kind
BEGIN
    SELECT RAISE(ABORT, 'page kind is immutable');
END;

CREATE TABLE database_properties (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    database_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    -- One of the P1 property types; checked in Rust.
    type TEXT NOT NULL,
    config_json TEXT NOT NULL DEFAULT '{}',
    position INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX database_properties_database ON database_properties (database_id, position, id);
CREATE INDEX database_properties_workspace ON database_properties (workspace_id);

CREATE TABLE database_views (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    database_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    type TEXT NOT NULL CHECK (type IN ('table')),
    config_json TEXT NOT NULL DEFAULT '{}',
    position INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX database_views_database ON database_views (database_id, position, id);
CREATE INDEX database_views_workspace ON database_views (workspace_id);

-- A missing row means "empty"; values are never stored as null.
CREATE TABLE page_property_values (
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    property_id TEXT NOT NULL REFERENCES database_properties(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    value_json TEXT NOT NULL,
    updated_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (page_id, property_id)
);
CREATE INDEX page_property_values_property ON page_property_values (property_id);
CREATE INDEX page_property_values_workspace ON page_property_values (workspace_id);
CREATE INDEX page_property_values_updated_by ON page_property_values (updated_by);

CREATE TRIGGER database_properties_scope_insert
BEFORE INSERT ON database_properties
WHEN NOT EXISTS (
    SELECT 1 FROM pages
    WHERE pages.id = NEW.database_id AND pages.workspace_id = NEW.workspace_id AND pages.kind = 'database'
)
BEGIN
    SELECT RAISE(ABORT, 'database property scope mismatch');
END;

CREATE TRIGGER database_properties_scope_immutable
BEFORE UPDATE OF workspace_id, database_id ON database_properties
WHEN NEW.workspace_id <> OLD.workspace_id OR NEW.database_id <> OLD.database_id
BEGIN
    SELECT RAISE(ABORT, 'database property scope is immutable');
END;

CREATE TRIGGER database_views_scope_insert
BEFORE INSERT ON database_views
WHEN NOT EXISTS (
    SELECT 1 FROM pages
    WHERE pages.id = NEW.database_id AND pages.workspace_id = NEW.workspace_id AND pages.kind = 'database'
)
BEGIN
    SELECT RAISE(ABORT, 'database view scope mismatch');
END;

CREATE TRIGGER database_views_scope_immutable
BEFORE UPDATE OF workspace_id, database_id ON database_views
WHEN NEW.workspace_id <> OLD.workspace_id OR NEW.database_id <> OLD.database_id
BEGIN
    SELECT RAISE(ABORT, 'database view scope is immutable');
END;

-- The value's page must be a row of the property's database, all in one workspace.
CREATE TRIGGER page_property_values_scope_insert
BEFORE INSERT ON page_property_values
WHEN NOT EXISTS (
    SELECT 1 FROM pages
    JOIN database_properties ON database_properties.database_id = pages.parent_id
    WHERE pages.id = NEW.page_id AND pages.workspace_id = NEW.workspace_id
    AND database_properties.id = NEW.property_id AND database_properties.workspace_id = NEW.workspace_id
)
BEGIN
    SELECT RAISE(ABORT, 'page property value scope mismatch');
END;

CREATE TRIGGER page_property_values_scope_immutable
BEFORE UPDATE OF page_id, property_id, workspace_id ON page_property_values
WHEN NEW.page_id <> OLD.page_id OR NEW.property_id <> OLD.property_id
    OR NEW.workspace_id <> OLD.workspace_id
BEGIN
    SELECT RAISE(ABORT, 'page property value scope is immutable');
END;

-- upstream 0088_database_links
-- Docs databases: inline database blocks and linked views. A linked view block shows an existing
-- database with views of its own: a `database_links` row per block, and `database_views.link_id`
-- names the link a view belongs to (NULL: one of the database's own views). The host page's
-- permanent delete removes its links and their views (cascade); a trashed host keeps them.
--
-- The view type check also takes every planned layout, so new layouts need no table rebuild;
-- the server still accepts only the built ones.
CREATE TABLE database_links (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    database_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    host_page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX database_links_database ON database_links (database_id);
CREATE INDEX database_links_host ON database_links (host_page_id);
CREATE INDEX database_links_workspace ON database_links (workspace_id);
CREATE INDEX database_links_created_by ON database_links (created_by);

-- A link shows a database of its workspace, in a page of the same workspace.
CREATE TRIGGER database_links_scope_insert
BEFORE INSERT ON database_links
WHEN NOT EXISTS (
    SELECT 1 FROM pages
    WHERE pages.id = NEW.database_id AND pages.workspace_id = NEW.workspace_id AND pages.kind = 'database'
) OR NOT EXISTS (
    SELECT 1 FROM pages WHERE pages.id = NEW.host_page_id AND pages.workspace_id = NEW.workspace_id
)
BEGIN
    SELECT RAISE(ABORT, 'database link scope mismatch');
END;

CREATE TRIGGER database_links_scope_immutable
BEFORE UPDATE OF workspace_id, database_id, host_page_id ON database_links
WHEN NEW.workspace_id <> OLD.workspace_id OR NEW.database_id <> OLD.database_id
    OR NEW.host_page_id <> OLD.host_page_id
BEGIN
    SELECT RAISE(ABORT, 'database link scope is immutable');
END;

-- SQLite cannot alter a CHECK constraint, so database_views is rebuilt as in 0080 (see
-- .ai/lessons.md): rows are copied aside, the table is dropped and recreated under the same
-- name, and the rows come back under defer_foreign_keys. No table references database_views.
PRAGMA defer_foreign_keys = ON;

CREATE TABLE database_views_backup AS SELECT * FROM database_views;
DROP TABLE database_views;

CREATE TABLE database_views (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    database_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    type TEXT NOT NULL CHECK (type IN ('table', 'board', 'list', 'calendar', 'gallery', 'timeline', 'form')),
    config_json TEXT NOT NULL DEFAULT '{}',
    position INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    link_id TEXT REFERENCES database_links(id) ON DELETE CASCADE
);

INSERT INTO database_views (id, workspace_id, database_id, name, type, config_json, position,
                            created_at, updated_at, link_id)
SELECT id, workspace_id, database_id, name, type, config_json, position, created_at, updated_at, NULL
FROM database_views_backup;

DROP TABLE database_views_backup;

CREATE INDEX database_views_database ON database_views (database_id, position, id);
CREATE INDEX database_views_workspace ON database_views (workspace_id);
CREATE INDEX database_views_link ON database_views (link_id, position, id);

-- A view of a link belongs to the link's database.
CREATE TRIGGER database_views_scope_insert
BEFORE INSERT ON database_views
WHEN NOT EXISTS (
    SELECT 1 FROM pages
    WHERE pages.id = NEW.database_id AND pages.workspace_id = NEW.workspace_id AND pages.kind = 'database'
) OR (NEW.link_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM database_links
    WHERE database_links.id = NEW.link_id AND database_links.database_id = NEW.database_id
))
BEGIN
    SELECT RAISE(ABORT, 'database view scope mismatch');
END;

CREATE TRIGGER database_views_scope_immutable
BEFORE UPDATE OF workspace_id, database_id, link_id ON database_views
WHEN NEW.workspace_id <> OLD.workspace_id OR NEW.database_id <> OLD.database_id
    OR NEW.link_id IS NOT OLD.link_id
BEGIN
    SELECT RAISE(ABORT, 'database view scope is immutable');
END;

-- upstream 0090_page_property_search
-- Docs search covers the property values of database rows. `pages.property_text` holds a row's
-- searchable values, one per line; the server computes it on every write that changes them.
-- NULL means not computed yet (a background job fills such rows) or not a row.
--
-- page_search gets a third column, `props`. FTS5 cannot add a column, so the index is dropped,
-- recreated and refilled under the same rowids (`page_search_rows` stays), and its triggers are
-- recreated to copy `property_text` (see 0027 for the rest).
ALTER TABLE pages ADD COLUMN property_text TEXT;

DROP TRIGGER page_search_insert;
DROP TRIGGER page_search_update;
DROP TRIGGER page_search_delete;
DROP TABLE page_search;

CREATE VIRTUAL TABLE page_search USING fts5(
    title,
    body,
    props,
    tokenize = 'unicode61 remove_diacritics 2'
);

INSERT INTO page_search (rowid, title, body, props)
SELECT
    page_search_rows.id,
    replace(replace(pages.title, char(2), ''), char(3), ''),
    replace(replace(pages.content_text, char(2), ''), char(3), ''),
    replace(replace(coalesce(pages.property_text, ''), char(2), ''), char(3), '')
FROM page_search_rows JOIN pages ON pages.id = page_search_rows.page_id;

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

-- upstream 0091_database_templates
-- Docs databases (P2 item 5): row templates. A template is a hidden child page of its database:
-- its body is a normal page, its values normal page_property_values. Every query that reads the
-- rows of a database leaves template pages out. `placeholders_json` maps a property id to "me"
-- (a person value adds the person who makes the row) or "today" (a date value is the day the row
-- is made); the stored values never hold these literals.
CREATE TABLE database_templates (
    page_id TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    database_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    placeholders_json TEXT NOT NULL DEFAULT '{}',
    position INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX database_templates_database ON database_templates (database_id, position);
CREATE INDEX database_templates_workspace ON database_templates (workspace_id);

-- The template page is a child of the database page, all in one workspace.
CREATE TRIGGER database_templates_scope_insert
BEFORE INSERT ON database_templates
WHEN NOT EXISTS (
    SELECT 1 FROM pages
    JOIN pages AS db ON db.id = pages.parent_id
    WHERE pages.id = NEW.page_id AND pages.workspace_id = NEW.workspace_id
    AND db.id = NEW.database_id AND db.workspace_id = NEW.workspace_id AND db.kind = 'database'
)
BEGIN
    SELECT RAISE(ABORT, 'database template scope mismatch');
END;

CREATE TRIGGER database_templates_scope_immutable
BEFORE UPDATE OF page_id, workspace_id, database_id ON database_templates
WHEN NEW.page_id <> OLD.page_id OR NEW.workspace_id <> OLD.workspace_id
    OR NEW.database_id <> OLD.database_id
BEGIN
    SELECT RAISE(ABORT, 'database template scope is immutable');
END;


-- upstream 0092_page_relations
-- Docs database relations (P3 item 9): each link of a relation property is one row here, stored
-- under the pair's primary property only; the synced property of a two-way pair reads the same rows
-- from the other side (related_page_id). Permanently deleting either page removes its links.
CREATE TABLE page_relations (
    property_id TEXT NOT NULL REFERENCES database_properties(id) ON DELETE CASCADE,
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    related_page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (property_id, page_id, related_page_id)
);
CREATE INDEX page_relations_related ON page_relations (related_page_id, property_id);
CREATE INDEX page_relations_workspace ON page_relations (workspace_id);
