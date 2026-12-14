-- SQLite
-- Read receipts in DMs and group DMs (Teams-like "Delivered" and "Seen"). Two positions per member, not rows per
-- message: the newest message a client of the member received (delivered_*), and the newest one the member read
-- (seen_*). Both only move forward; a read cursor that moves back (mark unread) leaves them.
-- users.chat_read_receipts: the person sends read receipts (and sees those of others). 0 or 1, on by default.
-- Rollback: scripts/rollback/20261214193116_chat_read_receipts.sqlite.sql.
ALTER TABLE chat_members ADD COLUMN delivered_message_id TEXT;
ALTER TABLE chat_members ADD COLUMN delivered_at BIGINT;
ALTER TABLE chat_members ADD COLUMN seen_message_id TEXT;
ALTER TABLE chat_members ADD COLUMN seen_at BIGINT;
ALTER TABLE users ADD COLUMN chat_read_receipts BIGINT NOT NULL DEFAULT 1 CHECK (chat_read_receipts IN (0, 1));
