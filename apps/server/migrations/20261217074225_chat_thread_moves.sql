-- SQLite
-- Move into thread: a message that a member moved from the main list into a thread keeps its id, author, time,
-- reactions, files and edits; it remembers who moved it and when ("moved by X", and Undo moves only such messages).
ALTER TABLE chat_messages ADD COLUMN moved_by TEXT;
ALTER TABLE chat_messages ADD COLUMN moved_at INTEGER;
