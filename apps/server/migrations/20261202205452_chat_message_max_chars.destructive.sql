-- SQLite. Postgres: postgres/20261202205452_chat_message_max_chars.destructive.sql.
--
-- The most characters a chat message can have is an instance limit (Admin → Limits, 100–40,000, default 20,000).
-- Messages that exist are not changed. The CHECKs on chat_messages.body and scheduled_messages.body (4,000) move to
-- the highest limit an admin can set (40,000); the server checks the instance limit itself.
--
-- SQLite cannot alter a CHECK, and a rebuild of chat_messages is not possible here: the runner holds a transaction
-- with foreign_keys=ON, so the DROP TABLE of a rebuild would cascade to every reaction, file, mention, thread member,
-- report and notification of the messages. A looser CHECK does not change the stored format, so the table's SQL in
-- the schema is edited in place, as https://www.sqlite.org/lang_altertable.html (section 7) allows for CHECK changes:
-- no row is copied, row_id (the search index's rowid) and every index and trigger stay. `writable_schema = RESET`
-- reloads this connection's schema; the ALTER TABLE below changes the schema cookie, so every other connection
-- reloads it too. The guard fails the migration (and rolls it back) unless both edits took place.
PRAGMA writable_schema = ON;
UPDATE sqlite_schema
SET sql = replace(sql, 'body TEXT NOT NULL CHECK (length(body) <= 4000)', 'body TEXT NOT NULL CHECK (length(body) <= 40000)')
WHERE type = 'table' AND name = 'chat_messages';
UPDATE sqlite_schema
SET sql = replace(sql, 'body TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 4000)',
                  'body TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 40000)')
WHERE type = 'table' AND name = 'scheduled_messages';
PRAGMA writable_schema = RESET;

CREATE TEMP TABLE chat_message_max_chars_guard (edited INTEGER NOT NULL CHECK (edited = 2));
INSERT INTO chat_message_max_chars_guard
SELECT count(*) FROM sqlite_schema
WHERE type = 'table'
  AND ((name = 'chat_messages' AND instr(sql, 'CHECK (length(body) <= 40000)') > 0)
    OR (name = 'scheduled_messages' AND instr(sql, 'CHECK (length(body) BETWEEN 1 AND 40000)') > 0));
DROP TABLE chat_message_max_chars_guard;

ALTER TABLE instance_settings ADD COLUMN chat_message_max_chars INTEGER NOT NULL DEFAULT 20000;
