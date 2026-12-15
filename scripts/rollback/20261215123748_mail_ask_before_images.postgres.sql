-- Rollback of migration 20261215123748_mail_ask_before_images on Postgres, for an older binary. Lost: each member's "Ask before showing images".
BEGIN;
ALTER TABLE mail_member_settings DROP COLUMN ask_before_images;
DELETE FROM schema_migrations WHERE version = 20261215123748;
COMMIT;
