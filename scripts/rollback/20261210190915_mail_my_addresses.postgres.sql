\set ON_ERROR_STOP on
-- Rollback of migration 20261210190915_mail_my_addresses on postgres, for an older binary. Lost: members' other mail addresses and
-- their hidden lookalike senders (the banners come back).
BEGIN;
DROP TABLE mail_trusted_senders;
DROP TABLE user_mail_aliases;
DELETE FROM schema_migrations WHERE version = 20261210190915;
COMMIT;
