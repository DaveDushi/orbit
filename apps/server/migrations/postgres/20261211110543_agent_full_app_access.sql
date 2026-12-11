-- Postgres: the same change as ../20261211110543_agent_full_app_access.sql.

UPDATE agent_profiles SET tools = ((SELECT COALESCE(jsonb_agg(value), '[]'::jsonb) FROM jsonb_array_elements_text(tools::jsonb) AS value
    WHERE value NOT IN ('orbit_api', 'orbit_api_search')) || '["orbit_api_search", "orbit_api"]'::jsonb)::text
WHERE kind = 'internal' AND deleted_at IS NULL AND tools IS NOT NULL AND jsonb_array_length(tools::jsonb) >= 42
    AND NOT (tools::jsonb @> '["orbit_api"]'::jsonb);
