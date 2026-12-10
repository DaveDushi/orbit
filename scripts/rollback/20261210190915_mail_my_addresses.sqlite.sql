.bail on
-- Rollback of migration 20261210190915_mail_my_addresses on sqlite, for an older binary. Lost: members' other mail addresses and
-- their hidden lookalike senders (the banners come back).
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE mail_trusted_senders;
DROP TABLE user_mail_aliases;
DELETE FROM schema_migrations WHERE version = 20261210190915;
COMMIT;
