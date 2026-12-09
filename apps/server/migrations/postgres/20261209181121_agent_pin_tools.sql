-- Postgres: the same change as ../20261209181121_agent_pin_tools.sql.

UPDATE agent_profiles SET tools = ((SELECT COALESCE(jsonb_agg(value), '[]'::jsonb) FROM jsonb_array_elements_text(tools::jsonb) AS value
    WHERE value NOT IN ('pin_message', 'unpin_message', 'list_pins')) || '["list_pins", "pin_message", "unpin_message"]'::jsonb)::text
WHERE tools::jsonb @> '["post_in_channel"]'::jsonb
    AND NOT (tools::jsonb @> '["pin_message", "unpin_message", "list_pins"]'::jsonb);
