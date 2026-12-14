-- SQLite
-- "Let agents read this site's data responses" (desktop 0.1.20): per person and site, agents may list the site's
-- requests, read its JSON/text responses and run JavaScript there (each time with the person's yes). 0 or 1.
-- Rollback: scripts/rollback/20261214155442_agent_browser_read_data.sqlite.sql.
ALTER TABLE agent_browser_sites ADD COLUMN read_data INTEGER NOT NULL DEFAULT 0;
