-- Postgres: the same change as apps/server/migrations/20261231175108_code_workspaces.sql
-- Project VMs (.ai/project-vms.md): a GitHub-connected project's own exe.dev VM for code work, and its tasks.
-- Rollback (an older binary refuses this schema): scripts/rollback/20261231175108_code_workspaces.<backend>.sql.

-- Admin → Code workspaces (one row). The exe.dev key is sealed with the app key.
CREATE TABLE code_vm_settings (
    id BIGINT PRIMARY KEY CHECK (id = 1),
    enabled BIGINT NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    api_key_encrypted BYTEA,
    cpu BIGINT NOT NULL DEFAULT 2 CHECK (cpu BETWEEN 1 AND 8),
    memory_gb BIGINT NOT NULL DEFAULT 4 CHECK (memory_gb BETWEEN 2 AND 16),
    idle_minutes BIGINT NOT NULL DEFAULT 15 CHECK (idle_minutes BETWEEN 5 AND 240),
    monthly_cap_cents BIGINT NOT NULL DEFAULT 2000 CHECK (monthly_cap_cents BETWEEN 0 AND 1000000),
    task_minutes BIGINT NOT NULL DEFAULT 45 CHECK (task_minutes BETWEEN 5 AND 240),
    task_budget_cents BIGINT NOT NULL DEFAULT 500 CHECK (task_budget_cents BETWEEN 10 AND 10000),
    updated_at BIGINT NOT NULL
);

-- A project's code workspace and its VM. No row: off.
CREATE TABLE code_projects (
    project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    enabled BIGINT NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    -- optional shell script, run as root once after the first clone (and again when it changes)
    setup_script TEXT NOT NULL DEFAULT '' CHECK (length(setup_script) <= 8000),
    vm_name TEXT NOT NULL,
    vm_status TEXT NOT NULL DEFAULT 'none'
        CHECK (vm_status IN ('none', 'creating', 'running', 'paused', 'deleting', 'failed')),
    -- the runner version on the VM (0: not provisioned) and the hash of the setup script that ran
    runner_version BIGINT NOT NULL DEFAULT 0,
    setup_hash TEXT NOT NULL DEFAULT '',
    last_active_at BIGINT,
    -- when the VM started to run (metered until it pauses or goes)
    running_since BIGINT,
    -- the last time the loop metered this VM
    metered_at BIGINT,
    vm_error TEXT,
    updated_at BIGINT NOT NULL,
    updated_by TEXT REFERENCES users(id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX code_projects_vm_name ON code_projects (vm_name);
CREATE INDEX code_projects_workspace ON code_projects (workspace_id);

-- One coding task: a brief, run on the project's VM, published as a pull request on a new branch.
CREATE TABLE code_tasks (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    requested_by TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    conversation_id TEXT,
    root_message_id TEXT,
    -- the task card in the thread
    message_id TEXT,
    brief TEXT NOT NULL CHECK (length(brief) BETWEEN 1 AND 16000),
    status TEXT NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'starting', 'preparing', 'running', 'publishing', 'done', 'failed', 'cancelled')),
    cancel_requested BIGINT NOT NULL DEFAULT 0 CHECK (cancel_requested IN (0, 1)),
    repository TEXT NOT NULL,
    base_branch TEXT,
    base_sha TEXT,
    branch TEXT,
    pr_number BIGINT,
    pr_url TEXT,
    result_text TEXT,
    files_changed BIGINT NOT NULL DEFAULT 0,
    additions BIGINT NOT NULL DEFAULT 0,
    deletions BIGINT NOT NULL DEFAULT 0,
    error TEXT,
    model_token_hash TEXT,
    model_token_expires_at BIGINT,
    model_cost_micros BIGINT NOT NULL DEFAULT 0,
    next_step_at BIGINT NOT NULL,
    started_at BIGINT,
    finished_at BIGINT,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL
);
CREATE INDEX code_tasks_due ON code_tasks (next_step_at) WHERE status NOT IN ('done', 'failed', 'cancelled');
CREATE INDEX code_tasks_project ON code_tasks (project_id, created_at);
CREATE UNIQUE INDEX code_tasks_model_token ON code_tasks (model_token_hash);

-- VM compute cost per workspace and month (UTC, YYYY-MM), metered by Orbit.
CREATE TABLE code_vm_usage (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    month TEXT NOT NULL,
    seconds BIGINT NOT NULL DEFAULT 0,
    cost_micros BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, month)
);
