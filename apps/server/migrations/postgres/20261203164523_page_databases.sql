-- Docs databases, ported from upstream coollabsio/orbit 0086, 0088, 0090, 0091 and 0092 in one migration.
-- Upstream 0087 (board views check) and 0089 (filter groups) change existing rows only; 0088 sets the final
-- view type check, and a new install has no rows to convert.

-- upstream 0086_page_databases
-- Docs databases (P1), as in migrations/0086_page_databases.sql.
ALTER TABLE pages ADD COLUMN kind TEXT NOT NULL DEFAULT 'page' CHECK (kind IN ('page', 'database'));

CREATE FUNCTION pages_kind_immutable_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'page kind is immutable';
END;
$$;
CREATE TRIGGER pages_kind_immutable
    BEFORE UPDATE OF kind ON pages
    FOR EACH ROW
    WHEN (NEW.kind <> OLD.kind)
    EXECUTE FUNCTION pages_kind_immutable_fn();

CREATE TABLE database_properties (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    database_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    type TEXT NOT NULL,
    config_json TEXT NOT NULL DEFAULT '{}',
    position BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL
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
    position BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL
);
CREATE INDEX database_views_database ON database_views (database_id, position, id);
CREATE INDEX database_views_workspace ON database_views (workspace_id);

CREATE TABLE page_property_values (
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    property_id TEXT NOT NULL REFERENCES database_properties(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    value_json TEXT NOT NULL,
    updated_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (page_id, property_id)
);
CREATE INDEX page_property_values_property ON page_property_values (property_id);
CREATE INDEX page_property_values_workspace ON page_property_values (workspace_id);
CREATE INDEX page_property_values_updated_by ON page_property_values (updated_by);

CREATE FUNCTION database_properties_scope_insert_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pages
        WHERE pages.id = NEW.database_id AND pages.workspace_id = NEW.workspace_id AND pages.kind = 'database'
    )
    THEN
        RAISE EXCEPTION 'database property scope mismatch';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER database_properties_scope_insert
    BEFORE INSERT ON database_properties
    FOR EACH ROW
    EXECUTE FUNCTION database_properties_scope_insert_fn();
CREATE FUNCTION database_properties_scope_immutable_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'database property scope is immutable';
END;
$$;
CREATE TRIGGER database_properties_scope_immutable
    BEFORE UPDATE OF workspace_id, database_id ON database_properties
    FOR EACH ROW
    WHEN (NEW.workspace_id <> OLD.workspace_id OR NEW.database_id <> OLD.database_id)
    EXECUTE FUNCTION database_properties_scope_immutable_fn();

CREATE FUNCTION database_views_scope_insert_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pages
        WHERE pages.id = NEW.database_id AND pages.workspace_id = NEW.workspace_id AND pages.kind = 'database'
    )
    THEN
        RAISE EXCEPTION 'database view scope mismatch';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER database_views_scope_insert
    BEFORE INSERT ON database_views
    FOR EACH ROW
    EXECUTE FUNCTION database_views_scope_insert_fn();
CREATE FUNCTION database_views_scope_immutable_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'database view scope is immutable';
END;
$$;
CREATE TRIGGER database_views_scope_immutable
    BEFORE UPDATE OF workspace_id, database_id ON database_views
    FOR EACH ROW
    WHEN (NEW.workspace_id <> OLD.workspace_id OR NEW.database_id <> OLD.database_id)
    EXECUTE FUNCTION database_views_scope_immutable_fn();

CREATE FUNCTION page_property_values_scope_insert_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pages
        JOIN database_properties ON database_properties.database_id = pages.parent_id
        WHERE pages.id = NEW.page_id AND pages.workspace_id = NEW.workspace_id
        AND database_properties.id = NEW.property_id AND database_properties.workspace_id = NEW.workspace_id
    )
    THEN
        RAISE EXCEPTION 'page property value scope mismatch';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER page_property_values_scope_insert
    BEFORE INSERT ON page_property_values
    FOR EACH ROW
    EXECUTE FUNCTION page_property_values_scope_insert_fn();
CREATE FUNCTION page_property_values_scope_immutable_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'page property value scope is immutable';
END;
$$;
CREATE TRIGGER page_property_values_scope_immutable
    BEFORE UPDATE OF page_id, property_id, workspace_id ON page_property_values
    FOR EACH ROW
    WHEN (NEW.page_id <> OLD.page_id OR NEW.property_id <> OLD.property_id
        OR NEW.workspace_id <> OLD.workspace_id)
    EXECUTE FUNCTION page_property_values_scope_immutable_fn();

-- upstream 0088_database_links
-- Docs databases: inline database blocks and linked views, as in migrations/0088_database_links.sql.
CREATE TABLE database_links (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    database_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    host_page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at BIGINT NOT NULL
);
CREATE INDEX database_links_database ON database_links (database_id);
CREATE INDEX database_links_host ON database_links (host_page_id);
CREATE INDEX database_links_workspace ON database_links (workspace_id);
CREATE INDEX database_links_created_by ON database_links (created_by);

CREATE FUNCTION database_links_scope_insert_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pages
        WHERE pages.id = NEW.database_id AND pages.workspace_id = NEW.workspace_id AND pages.kind = 'database'
    ) OR NOT EXISTS (
        SELECT 1 FROM pages WHERE pages.id = NEW.host_page_id AND pages.workspace_id = NEW.workspace_id
    )
    THEN
        RAISE EXCEPTION 'database link scope mismatch';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER database_links_scope_insert
    BEFORE INSERT ON database_links
    FOR EACH ROW
    EXECUTE FUNCTION database_links_scope_insert_fn();
CREATE FUNCTION database_links_scope_immutable_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'database link scope is immutable';
END;
$$;
CREATE TRIGGER database_links_scope_immutable
    BEFORE UPDATE OF workspace_id, database_id, host_page_id ON database_links
    FOR EACH ROW
    WHEN (NEW.workspace_id <> OLD.workspace_id OR NEW.database_id <> OLD.database_id
        OR NEW.host_page_id <> OLD.host_page_id)
    EXECUTE FUNCTION database_links_scope_immutable_fn();

ALTER TABLE database_views ADD COLUMN link_id TEXT REFERENCES database_links(id) ON DELETE CASCADE;
ALTER TABLE database_views DROP CONSTRAINT database_views_type_check;
ALTER TABLE database_views ADD CONSTRAINT database_views_type_check
    CHECK (type IN ('table', 'board', 'list', 'calendar', 'gallery', 'timeline', 'form'));
CREATE INDEX database_views_link ON database_views (link_id, position, id);

CREATE OR REPLACE FUNCTION database_views_scope_insert_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pages
        WHERE pages.id = NEW.database_id AND pages.workspace_id = NEW.workspace_id AND pages.kind = 'database'
    ) OR (NEW.link_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM database_links
        WHERE database_links.id = NEW.link_id AND database_links.database_id = NEW.database_id
    ))
    THEN
        RAISE EXCEPTION 'database view scope mismatch';
    END IF;
    RETURN NEW;
END;
$$;
DROP TRIGGER database_views_scope_immutable ON database_views;
CREATE TRIGGER database_views_scope_immutable
    BEFORE UPDATE OF workspace_id, database_id, link_id ON database_views
    FOR EACH ROW
    WHEN (NEW.workspace_id <> OLD.workspace_id OR NEW.database_id <> OLD.database_id
        OR NEW.link_id IS DISTINCT FROM OLD.link_id)
    EXECUTE FUNCTION database_views_scope_immutable_fn();

-- upstream 0090_page_property_search
-- Docs search covers the property values of database rows. `pages.property_text` holds a row's
-- searchable values, one per line; the server computes it on every write that changes them.
-- NULL means not computed yet (a background job fills such rows) or not a row.
--
-- page_search gets `props`, indexed at weight C (title A, body B); the generated search vector
-- is dropped and added again with it, and the triggers copy `property_text`.
ALTER TABLE pages ADD COLUMN property_text TEXT;

ALTER TABLE page_search ADD COLUMN props TEXT;
DROP INDEX page_search_search_vector;
ALTER TABLE page_search DROP COLUMN search_vector;
ALTER TABLE page_search ADD COLUMN search_vector tsvector GENERATED ALWAYS AS (
    setweight(to_tsvector('orbit_search', regexp_replace(coalesce(title, ''), '[^[:alnum:]]+', ' ', 'g')), 'A')
    || setweight(to_tsvector('orbit_search', regexp_replace(coalesce(body, ''), '[^[:alnum:]]+', ' ', 'g')), 'B')
    || setweight(to_tsvector('orbit_search', regexp_replace(coalesce(props, ''), '[^[:alnum:]]+', ' ', 'g')), 'C')
) STORED;
CREATE INDEX page_search_search_vector ON page_search USING GIN (search_vector);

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

DROP TRIGGER page_search_update ON pages;
CREATE TRIGGER page_search_update
    AFTER UPDATE OF title, content_text, property_text ON pages
    FOR EACH ROW
    WHEN (NEW.title IS DISTINCT FROM OLD.title OR NEW.content_text IS DISTINCT FROM OLD.content_text
        OR NEW.property_text IS DISTINCT FROM OLD.property_text)
    EXECUTE FUNCTION page_search_update_fn();

-- upstream 0091_database_templates
-- Docs databases: row templates, as in migrations/0091_database_templates.sql.
CREATE TABLE database_templates (
    page_id TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    database_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    placeholders_json TEXT NOT NULL DEFAULT '{}',
    position BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL
);
CREATE INDEX database_templates_database ON database_templates (database_id, position);
CREATE INDEX database_templates_workspace ON database_templates (workspace_id);

CREATE FUNCTION database_templates_scope_insert_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pages
        JOIN pages AS db ON db.id = pages.parent_id
        WHERE pages.id = NEW.page_id AND pages.workspace_id = NEW.workspace_id
        AND db.id = NEW.database_id AND db.workspace_id = NEW.workspace_id AND db.kind = 'database'
    )
    THEN
        RAISE EXCEPTION 'database template scope mismatch';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER database_templates_scope_insert
    BEFORE INSERT ON database_templates
    FOR EACH ROW
    EXECUTE FUNCTION database_templates_scope_insert_fn();
CREATE FUNCTION database_templates_scope_immutable_fn() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'database template scope is immutable';
END;
$$;
CREATE TRIGGER database_templates_scope_immutable
    BEFORE UPDATE OF page_id, workspace_id, database_id ON database_templates
    FOR EACH ROW
    WHEN (NEW.page_id <> OLD.page_id OR NEW.workspace_id <> OLD.workspace_id
        OR NEW.database_id <> OLD.database_id)
    EXECUTE FUNCTION database_templates_scope_immutable_fn();


-- upstream 0092_page_relations
-- Docs database relations, as in migrations/0092_page_relations.sql.
CREATE TABLE page_relations (
    property_id TEXT NOT NULL REFERENCES database_properties(id) ON DELETE CASCADE,
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    related_page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    position BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    PRIMARY KEY (property_id, page_id, related_page_id)
);
CREATE INDEX page_relations_related ON page_relations (related_page_id, property_id);
CREATE INDEX page_relations_workspace ON page_relations (workspace_id);
