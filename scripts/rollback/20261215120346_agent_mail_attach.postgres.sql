-- Rollback of migration 20261215120346_agent_mail_attach on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the mail_attach tick on agents' cards (the older binary does not know it).
BEGIN;
UPDATE agent_profiles SET tools = (SELECT COALESCE(jsonb_agg(value), '[]'::jsonb) FROM jsonb_array_elements(tools::jsonb) AS value
    WHERE value <> '"mail_attach"'::jsonb)::text
WHERE tools::jsonb @> '["mail_attach"]'::jsonb;
DELETE FROM schema_migrations WHERE version = 20261215120346;
COMMIT;
