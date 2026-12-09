-- Rollback of migration 20261209181121_agent_pin_tools on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the pin_message, unpin_message and list_pins ticks on agents' cards. Pins that agents made stay.
BEGIN;
UPDATE agent_profiles SET tools = (SELECT COALESCE(jsonb_agg(value), '[]'::jsonb) FROM jsonb_array_elements_text(tools::jsonb) AS value
    WHERE value NOT IN ('pin_message', 'unpin_message', 'list_pins'))::text
WHERE tools::jsonb ?| ARRAY['pin_message', 'unpin_message', 'list_pins'];
DELETE FROM schema_migrations WHERE version = 20261209181121;
COMMIT;
