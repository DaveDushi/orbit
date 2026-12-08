-- SQLite. Postgres: postgres/20261208081835_agent_summary.sql.
--
-- A short "what this agent does" line (at most 140 characters) that owners and admins write on an agent's card, for
-- the members' view of Settings → Agentic → Agents. NULL: none yet.
ALTER TABLE agent_profiles ADD COLUMN summary TEXT;
ALTER TABLE agent_default_profiles ADD COLUMN summary TEXT;
