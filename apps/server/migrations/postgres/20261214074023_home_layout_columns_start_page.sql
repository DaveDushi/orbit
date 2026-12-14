-- Postgres: the same change as apps/server/migrations/20261214074023_home_layout_columns_start_page.sql
ALTER TABLE home_layouts ADD COLUMN column_count BIGINT NOT NULL DEFAULT 2 CHECK (column_count IN (1, 2));
ALTER TABLE home_layouts ADD COLUMN start_page TEXT NOT NULL DEFAULT 'home';
