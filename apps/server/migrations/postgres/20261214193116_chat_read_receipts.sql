-- Postgres: the same change as apps/server/migrations/20261214193116_chat_read_receipts.sql
-- Rollback: scripts/rollback/20261214193116_chat_read_receipts.postgres.sql.
ALTER TABLE chat_members ADD COLUMN delivered_message_id TEXT;
ALTER TABLE chat_members ADD COLUMN delivered_at BIGINT;
ALTER TABLE chat_members ADD COLUMN seen_message_id TEXT;
ALTER TABLE chat_members ADD COLUMN seen_at BIGINT;
ALTER TABLE users ADD COLUMN chat_read_receipts BIGINT NOT NULL DEFAULT 1 CHECK (chat_read_receipts IN (0, 1));
