-- SQLite
-- The sign-in of an MCP server (OAuth): why its last refresh was refused (the server's OAuth error code and
-- description, never a token), shown in Settings and the sign-in card; and a short lease that lets one server at a
-- time refresh a connection whose refresh token rotates.
ALTER TABLE agent_integrations ADD COLUMN oauth_invalid_reason TEXT;
ALTER TABLE agent_integrations ADD COLUMN oauth_refresh_until INTEGER;
