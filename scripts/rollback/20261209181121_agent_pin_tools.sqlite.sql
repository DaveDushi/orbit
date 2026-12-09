.bail on
-- Rollback of migration 20261209181121_agent_pin_tools on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the rollback of
-- 20261208133253_chat_inbox_messages. Lost: the pin_message, unpin_message and list_pins ticks on agents' cards (the
-- older binary does not know them). Pins that agents made stay.
PRAGMA foreign_keys = ON;
BEGIN;
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM json_each(agent_profiles.tools)
    WHERE value NOT IN ('pin_message', 'unpin_message', 'list_pins'))
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools)
    WHERE value IN ('pin_message', 'unpin_message', 'list_pins'));
DELETE FROM schema_migrations WHERE version = 20261209181121;
COMMIT;
