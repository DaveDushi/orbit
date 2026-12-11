.bail on
-- Rollback of migration 20261211110543_agent_full_app_access on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261211095538_agent_mail_recipient_rules. Lost: the "Full app access" switch on agents' cards and the drivers'
-- "Always allow" rules of Orbit operations (the older binary does not know them). What agents changed stays.
PRAGMA foreign_keys = ON;
BEGIN;
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM json_each(agent_profiles.tools)
    WHERE value NOT IN ('orbit_api', 'orbit_api_search'))
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools)
    WHERE value IN ('orbit_api', 'orbit_api_search'));
DELETE FROM agent_approval_rules WHERE substr(rule_key, 1, 10) = 'orbit:api:';
DELETE FROM schema_migrations WHERE version = 20261211110543;
COMMIT;
