-- SQLite. Postgres: postgres/20261215120346_agent_mail_attach.sql.
-- Agents attach files to mail drafts (mail_attach, agent/mail_files.go). Custom agents that may save mail drafts may
-- also change a draft's files; each change still asks the driver (or their drafts rule).
UPDATE agent_profiles SET tools = (SELECT json_group_array(value) FROM (SELECT value FROM json_each(agent_profiles.tools)
    UNION ALL SELECT 'mail_attach'))
WHERE json_valid(tools) AND EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'mail_draft')
    AND NOT EXISTS (SELECT 1 FROM json_each(agent_profiles.tools) WHERE value = 'mail_attach');
