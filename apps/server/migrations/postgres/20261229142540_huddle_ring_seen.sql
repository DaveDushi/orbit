-- Postgres: the same change as apps/server/migrations/20261229142540_huddle_ring_seen.sql
ALTER TABLE huddle_invites ADD COLUMN rung_at BIGINT;
