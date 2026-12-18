-- SQLite. Postgres: postgres/20261218081805_task_drive_links.sql.
--
-- Drive files and folders linked to tasks ("Link from Drive" in the task detail, "Link to task…" in Drive). One row
-- per task and node: a link, never a copy, so a rename or move in Drive keeps it. A hard delete of either side
-- (task purge, Drive item deleted forever, workspace deleted) removes the link; an item in the Drive trash is only
-- hidden until a restore.

CREATE TABLE task_drive_links (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES drive_nodes(id) ON DELETE CASCADE,
    created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (task_id, node_id)
);

-- "Linked tasks" of a Drive item, and the ON DELETE CASCADE lookup when a node is deleted.
CREATE INDEX task_drive_links_node ON task_drive_links (node_id);
