-- SQLite. Postgres: postgres/20261202205453_image_proxy_fetches.sql.
-- Outside images that one server loads at once for the image proxy (Admin → Limits, 1–256).
ALTER TABLE instance_settings ADD COLUMN image_proxy_fetches INTEGER NOT NULL DEFAULT 32;
