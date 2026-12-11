-- Full app access (orbit_api, orbit_api_search; agent/api_call.go): the agent calls any documented Orbit operation as
-- its driver, with the driver's yes for writes. Custom agents that already have at least half of the tools (42 of 84)
-- get it; owners and admins turn it off with the card's "Full app access" switch.
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM (SELECT value FROM json_each(agent_profiles.tools)
    WHERE value NOT IN ('orbit_api', 'orbit_api_search')
    UNION ALL SELECT 'orbit_api_search' UNION ALL SELECT 'orbit_api'))
WHERE kind = 'internal' AND deleted_at IS NULL AND json_valid(tools) AND json_array_length(tools) >= 42
    AND NOT EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'orbit_api');
