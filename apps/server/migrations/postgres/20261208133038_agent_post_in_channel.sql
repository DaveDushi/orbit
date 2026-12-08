-- Postgres: the same change as ../20261208133038_agent_post_in_channel.sql.

UPDATE agent_profiles SET tools = (tools::jsonb || '["post_in_channel"]'::jsonb)::text
WHERE tools::jsonb @> '["send_direct_message"]'::jsonb AND NOT (tools::jsonb @> '["post_in_channel"]'::jsonb);
