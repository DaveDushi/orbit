-- SQLite. Postgres: postgres/20261208073515_agent_default_sandbox.sql.
--
-- The default agent's "Code sandbox" switch in this workspace (`sandbox_shell` for a custom agent is a tool on its
-- card): 1 lets the default agent run code in its own sandbox here (`server/internal/agent/sandbox.go`).
ALTER TABLE agent_default_profiles ADD COLUMN sandbox_shell INTEGER NOT NULL DEFAULT 0 CHECK (sandbox_shell IN (0, 1));
