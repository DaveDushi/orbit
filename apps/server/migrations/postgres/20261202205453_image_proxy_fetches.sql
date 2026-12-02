-- Postgres: the same change as ../20261202205453_image_proxy_fetches.sql.
ALTER TABLE instance_settings ADD COLUMN image_proxy_fetches BIGINT NOT NULL DEFAULT 32;
