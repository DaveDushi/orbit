-- SQLite. Postgres: postgres/20261211091804_agent_mail_send.sql.
-- Agents send email for their driver (mail_send, agent/mail_send.go). Custom agents that may save mail drafts may
-- also send mail; each email still asks the driver.
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM (SELECT value FROM json_each(agent_profiles.tools)
    UNION ALL SELECT 'mail_send'))
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'mail_draft')
    AND NOT EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'mail_send');
