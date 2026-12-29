-- SQLite
-- "Let agents read this site's data responses" is on by default (David, 2026-12-29): every site row turns it on
-- (the old default was off, so a 0 means "never set"), and each person's global switch "Agents may read sites' data
-- responses" (a missing row: on). A site the person turns off asks with an approval card in the chat.
-- Rollback: scripts/rollback/20261229092903_agent_browser_read_data_default.sqlite.sql.
UPDATE agent_browser_sites SET read_data = 1;
CREATE TABLE agent_browser_prefs (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    read_data INTEGER NOT NULL DEFAULT 1,
    updated_at INTEGER NOT NULL
);
