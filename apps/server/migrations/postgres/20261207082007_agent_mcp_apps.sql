-- Postgres: the same change as apps/server/migrations/20261207082007_agent_mcp_apps.sql
--
-- MCP Apps (`io.modelcontextprotocol/ui`, `apps/server/src/agent/mcp_apps.rs`): the HTML of a `ui://` resource that
-- an integration's tool links to, and one view per tool call of the team agent that showed it in chat.

-- The checked HTML of an app, once per workspace and content hash (many calls of one tool show the same HTML).
CREATE TABLE agent_mcp_app_resources (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    sha256 TEXT NOT NULL,
    html TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    PRIMARY KEY (workspace_id, sha256)
);

-- One app in one chat message: the tool call that made it (input and result are what the app gets) and the
-- resource's checked metadata (CSP domains, permissions). The message's readers may see and use it.
CREATE TABLE agent_mcp_app_views (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    integration_id TEXT NOT NULL REFERENCES agent_integrations(id) ON DELETE CASCADE,
    -- The custom agent of the run; NULL: the default agent.
    agent_user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    driver_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    conversation_id TEXT NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    root_message_id TEXT,
    -- Set once the message with the app is posted; NULL: not shown.
    message_id TEXT REFERENCES chat_messages(id) ON DELETE CASCADE,
    tool TEXT NOT NULL,
    resource_uri TEXT NOT NULL,
    resource_sha256 TEXT NOT NULL,
    meta TEXT NOT NULL,
    tool_definition TEXT NOT NULL,
    tool_input TEXT NOT NULL,
    tool_result TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    FOREIGN KEY (workspace_id, resource_sha256)
        REFERENCES agent_mcp_app_resources(workspace_id, sha256) ON DELETE CASCADE
);

CREATE INDEX agent_mcp_app_views_message ON agent_mcp_app_views (message_id);
CREATE INDEX agent_mcp_app_views_thread ON agent_mcp_app_views (conversation_id, root_message_id, created_at);
