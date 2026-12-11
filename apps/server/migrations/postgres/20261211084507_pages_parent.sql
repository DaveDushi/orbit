-- Postgres: the same change as apps/server/migrations/20261211084507_pages_parent.sql
-- Fork: the sub-pages of a page by its id alone. The recursive walks of a page tree (trash, restore, purge, copy,
-- export, the tree) search it in each step, with `subtree CROSS JOIN pages`: a database of 20,000 rows took 53 s to
-- trash and its restore timed out, as SQLite scanned the rows once per row.
CREATE INDEX pages_parent ON pages (parent_id);
