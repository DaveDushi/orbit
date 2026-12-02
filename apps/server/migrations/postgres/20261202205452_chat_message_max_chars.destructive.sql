-- Postgres: the same change as ../20261202205452_chat_message_max_chars.destructive.sql.
-- The most characters a chat message can have (Admin → Limits). Messages that exist are not changed; the CHECKs move
-- to the highest limit an admin can set.
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_body_check;
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_body_check CHECK (length(body) <= 40000);
ALTER TABLE scheduled_messages DROP CONSTRAINT scheduled_messages_body_check;
ALTER TABLE scheduled_messages ADD CONSTRAINT scheduled_messages_body_check CHECK (length(body) BETWEEN 1 AND 40000);
ALTER TABLE instance_settings ADD COLUMN chat_message_max_chars BIGINT NOT NULL DEFAULT 20000;
