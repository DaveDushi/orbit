-- SQLite
-- A member closed this DM in their own list (Slack's "close conversation"). The next message in it opens it again.
ALTER TABLE chat_members ADD COLUMN hidden BIGINT NOT NULL DEFAULT 0 CHECK (hidden IN (0, 1));
-- Each new message clears the flag: this keeps that from reading every member row of a large channel.
CREATE INDEX chat_members_hidden ON chat_members (conversation_id) WHERE hidden = 1;
