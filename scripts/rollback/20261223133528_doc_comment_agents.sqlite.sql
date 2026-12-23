.bail on
-- Rollback of migration 20261223133528_doc_comment_agents on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: agent runs and suggested edits of doc comments, the agent of each thread and the Markdown of agent replies
-- (their plain text stays in the comments).
PRAGMA foreign_keys = ON;
BEGIN;
DROP TABLE page_thread_suggestions;
DROP TABLE agent_page_runs;
ALTER TABLE page_comments DROP COLUMN markdown;
ALTER TABLE page_threads DROP COLUMN agent_user_id;
DELETE FROM schema_migrations WHERE version = 20261223133528;
COMMIT;
