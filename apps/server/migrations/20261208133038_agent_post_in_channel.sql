-- Agents post in channels as themselves (post_in_channel, agent/channel_posts.go). Custom agents that may message
-- people for their driver may also post in their channels for them.
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM (SELECT value FROM json_each(agent_profiles.tools)
    UNION ALL SELECT 'post_in_channel'))
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'send_direct_message')
    AND NOT EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'post_in_channel');
