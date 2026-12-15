-- Postgres: the same change as ../20261215123748_mail_ask_before_images.sql.
ALTER TABLE mail_member_settings ADD COLUMN ask_before_images BIGINT NOT NULL DEFAULT 0
    CHECK (ask_before_images IN (0, 1));
