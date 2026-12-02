-- SQLite. Postgres: postgres/20261122200300_project_created_by.sql.
--
-- Who created a project (issue #73). Projects that exist already have no recorded creator, and a
-- project that a service account makes has none.
ALTER TABLE projects ADD COLUMN created_by TEXT REFERENCES users(id) ON DELETE SET NULL;
