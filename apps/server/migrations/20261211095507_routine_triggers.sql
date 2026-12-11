-- SQLite. Postgres: postgres/20261211095507_routine_triggers.sql.
-- Event triggers of routines (scheduled/triggers.go): a public webhook URL that starts a run of the routine, as its
-- creator, with the event as data. The URL's token is kept as its SHA-256 only; a signing secret is sealed with the
-- app key, or comes from an HTTP integration's OAuth client (Shopify signs webhooks with the app's client secret).
CREATE TABLE agent_routine_triggers (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    routine_id TEXT NOT NULL REFERENCES agent_routines(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    token_hash TEXT NOT NULL UNIQUE,
    verify TEXT NOT NULL CHECK (verify IN ('shopify', 'hmac-sha256', 'token-only')),
    -- hmac-sha256: the header that carries the signature.
    signature_header TEXT,
    sealed_secret BLOB,
    integration_id TEXT REFERENCES agent_integrations(id) ON DELETE SET NULL,
    -- JSON array of the topics that start a run; empty: every topic.
    topics TEXT NOT NULL DEFAULT '[]',
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    last_event_at INTEGER
);
CREATE INDEX agent_routine_triggers_routine ON agent_routine_triggers (routine_id, created_at);

-- Each delivery that passed the token and signature check. payload only while it waits for or feeds a run.
CREATE TABLE agent_routine_trigger_events (
    id TEXT PRIMARY KEY,
    trigger_id TEXT NOT NULL REFERENCES agent_routine_triggers(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    routine_id TEXT NOT NULL REFERENCES agent_routines(id) ON DELETE CASCADE,
    delivery_id TEXT,
    topic TEXT,
    status TEXT NOT NULL CHECK (status IN ('queued', 'claimed', 'started', 'filtered', 'ignored', 'skipped', 'failed')),
    detail TEXT,
    payload TEXT,
    payload_bytes INTEGER NOT NULL DEFAULT 0,
    run_id TEXT,
    received_at INTEGER NOT NULL,
    claimed_at INTEGER,
    UNIQUE (trigger_id, delivery_id)
);
CREATE INDEX agent_routine_trigger_events_trigger ON agent_routine_trigger_events (trigger_id, received_at);
CREATE INDEX agent_routine_trigger_events_status ON agent_routine_trigger_events (status, received_at);

ALTER TABLE agent_routine_runs ADD COLUMN event_id TEXT;
