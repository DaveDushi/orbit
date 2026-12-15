-- SQLite. Postgres: postgres/20261215123748_mail_ask_before_images.sql.
-- Remote images in mail load at once through Orbit's image proxy; a member who wants the old "Remote images are
-- hidden" bar for every mail turns on Settings → Mail → "Ask before showing images".
ALTER TABLE mail_member_settings ADD COLUMN ask_before_images INTEGER NOT NULL DEFAULT 0
    CHECK (ask_before_images IN (0, 1));
