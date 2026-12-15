-- SQLite. Postgres: postgres/20261215162600_routine_mail_triggers.sql.
-- Mail triggers of routines (scheduled/mail_triggers.go): verify 'orbit-mail' starts a run on each new mail in one
-- Orbit Mail mailbox (mailbox_id). Such a trigger has no URL, so token_hash may be NULL. SQLite cannot change a CHECK
-- in place: both trigger tables are rebuilt with their rows (the events table is the only one that refers to them).
-- Follow-ups set in a routine's run keep the routine (agent_followups.routine_id): their runs use its browser access.
-- Rollback: scripts/rollback/20261215162600_routine_mail_triggers.sqlite.sql.
CREATE TABLE routine_triggers_copy AS SELECT * FROM agent_routine_triggers;
CREATE TABLE routine_trigger_events_copy AS SELECT * FROM agent_routine_trigger_events;
DROP TABLE agent_routine_trigger_events;
DROP TABLE agent_routine_triggers;

CREATE TABLE agent_routine_triggers (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    routine_id TEXT NOT NULL REFERENCES agent_routines(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    -- NULL for an orbit-mail trigger (no URL).
    token_hash TEXT UNIQUE,
    verify TEXT NOT NULL CHECK (verify IN ('shopify', 'hmac-sha256', 'token-only', 'orbit-mail')),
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
    last_event_at INTEGER,
    -- orbit-mail: the mailbox whose new mail starts a run.
    mailbox_id TEXT REFERENCES mailboxes(id) ON DELETE CASCADE,
    CHECK ((verify = 'orbit-mail') = (mailbox_id IS NOT NULL)),
    CHECK (verify = 'orbit-mail' OR token_hash IS NOT NULL)
);
CREATE INDEX agent_routine_triggers_routine ON agent_routine_triggers (routine_id, created_at);
CREATE INDEX agent_routine_triggers_mailbox ON agent_routine_triggers (mailbox_id) WHERE mailbox_id IS NOT NULL;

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

INSERT INTO agent_routine_triggers (id, workspace_id, routine_id, name, token_hash, verify, signature_header,
    sealed_secret, integration_id, topics, enabled, created_by, created_at, updated_at, last_event_at)
SELECT id, workspace_id, routine_id, name, token_hash, verify, signature_header, sealed_secret, integration_id, topics,
    enabled, created_by, created_at, updated_at, last_event_at FROM routine_triggers_copy;
INSERT INTO agent_routine_trigger_events (id, trigger_id, workspace_id, routine_id, delivery_id, topic, status, detail,
    payload, payload_bytes, run_id, received_at, claimed_at)
SELECT id, trigger_id, workspace_id, routine_id, delivery_id, topic, status, detail, payload, payload_bytes, run_id,
    received_at, claimed_at FROM routine_trigger_events_copy;
DROP TABLE routine_trigger_events_copy;
DROP TABLE routine_triggers_copy;

-- No foreign key (SQLite cannot drop such a column in a rollback): a deleted routine matches no row.
ALTER TABLE agent_followups ADD COLUMN routine_id TEXT;
