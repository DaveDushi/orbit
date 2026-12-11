-- Postgres: the same change as ../20261211091804_agent_mail_send.sql.

UPDATE agent_profiles SET tools = (tools::jsonb || '["mail_send"]'::jsonb)::text
WHERE tools::jsonb @> '["mail_draft"]'::jsonb AND NOT (tools::jsonb @> '["mail_send"]'::jsonb);
