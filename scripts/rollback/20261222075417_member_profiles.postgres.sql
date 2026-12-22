-- Rollback of migration 20261222075417_member_profiles on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: each member's separate workspace profiles (title, pronouns, bio, phone per workspace); account profiles stay.
BEGIN;
DROP TABLE member_profiles;
DELETE FROM schema_migrations WHERE version = 20261222075417;
COMMIT;
