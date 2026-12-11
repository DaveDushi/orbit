-- Rollback of migration 20261211110543_agent_full_app_access on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the "Full app access" switch on agents' cards and the drivers' "Always allow" rules of Orbit operations. What
-- agents changed stays.
BEGIN;
UPDATE agent_profiles SET tools = (SELECT COALESCE(jsonb_agg(value), '[]'::jsonb) FROM jsonb_array_elements_text(tools::jsonb) AS value
    WHERE value NOT IN ('orbit_api', 'orbit_api_search'))::text
WHERE tools::jsonb ?| ARRAY['orbit_api', 'orbit_api_search'];
DELETE FROM agent_approval_rules WHERE substr(rule_key, 1, 10) = 'orbit:api:';
DELETE FROM schema_migrations WHERE version = 20261211110543;
COMMIT;
