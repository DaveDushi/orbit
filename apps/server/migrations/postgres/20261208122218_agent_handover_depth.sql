-- Postgres: the same change as ../20261208122218_agent_handover_depth.sql.

ALTER TABLE agent_followups ADD COLUMN handover_depth BIGINT NOT NULL DEFAULT 0;
