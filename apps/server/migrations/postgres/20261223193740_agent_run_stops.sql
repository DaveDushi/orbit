-- Postgres: the same change as ../20261223193740_agent_run_stops.sql.
--
-- Stop of an agent run (agent/run_stops.go): the driver or an owner or admin pressed Stop, pressed Esc, typed "stop",
-- or an admin stopped all runs of an agent. Orbit sets the thread idle at once; the sidecar reads the rows without
-- `done_at` in each poll, aborts the run of `thread_key` (only the run of `input_id` when it is set), writes
-- "Stopped by" into its message and marks the row done.
CREATE TABLE agent_run_stops (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    thread_key TEXT NOT NULL,
    input_id TEXT,
    requested_by TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at BIGINT NOT NULL,
    done_at BIGINT
);

CREATE INDEX agent_run_stops_pending ON agent_run_stops (created_at) WHERE done_at IS NULL;
