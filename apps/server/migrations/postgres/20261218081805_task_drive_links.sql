-- Postgres: the same change as ../20261218081805_task_drive_links.sql.

CREATE TABLE task_drive_links (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES drive_nodes(id) ON DELETE CASCADE,
    created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at BIGINT NOT NULL,
    UNIQUE (task_id, node_id)
);

CREATE INDEX task_drive_links_node ON task_drive_links (node_id);
