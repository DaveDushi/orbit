-- Postgres: the same change as ../20261215120346_agent_mail_attach.sql.

UPDATE agent_profiles SET tools = (tools::jsonb || '["mail_attach"]'::jsonb)::text
WHERE tools::jsonb @> '["mail_draft"]'::jsonb AND NOT (tools::jsonb @> '["mail_attach"]'::jsonb);
