-- Agents pin and unpin chat messages as themselves, and read a conversation's pins (pin_message, unpin_message,
-- list_pins; agent/pins.go). Custom agents that may post in channels for their driver may also pin there for them.
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM (SELECT value FROM json_each(agent_profiles.tools)
    WHERE value NOT IN ('pin_message', 'unpin_message', 'list_pins')
    UNION ALL SELECT 'list_pins' UNION ALL SELECT 'pin_message' UNION ALL SELECT 'unpin_message'))
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'post_in_channel')
    AND NOT (EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'pin_message')
        AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'unpin_message')
        AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'list_pins'));
