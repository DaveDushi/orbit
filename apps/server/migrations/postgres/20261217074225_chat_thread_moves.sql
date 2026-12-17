-- Postgres: the same change as apps/server/migrations/20261217074225_chat_thread_moves.sql
ALTER TABLE chat_messages ADD COLUMN moved_by TEXT;
ALTER TABLE chat_messages ADD COLUMN moved_at BIGINT;
