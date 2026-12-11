-- Rollback of migration 20261211091804_agent_mail_send on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the mail_send tick on agents' cards (the older binary does not know it).
BEGIN;
UPDATE agent_profiles SET tools = (SELECT COALESCE(jsonb_agg(value), '[]'::jsonb) FROM jsonb_array_elements(tools::jsonb) AS value
    WHERE value <> '"mail_send"'::jsonb)::text
WHERE tools::jsonb @> '["mail_send"]'::jsonb;
DELETE FROM schema_migrations WHERE version = 20261211091804;
COMMIT;
