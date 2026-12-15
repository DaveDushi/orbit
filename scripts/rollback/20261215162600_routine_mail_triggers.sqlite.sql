.bail on
-- Rollback of migration 20261215162600_routine_mail_triggers on SQLite, for an older binary (it refuses a newer
-- schema). Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file. Run it before the
-- rollback of 20261215134611_agent_thread_follows (the newest migration before it).
-- Lost: mail triggers (orbit-mail) and their events, and which routine set a follow-up.
PRAGMA foreign_keys = ON;
BEGIN;
CREATE TABLE routine_triggers_copy AS SELECT * FROM agent_routine_triggers WHERE verify <> 'orbit-mail';
CREATE TABLE routine_trigger_events_copy AS SELECT * FROM agent_routine_trigger_events
    WHERE trigger_id IN (SELECT id FROM routine_triggers_copy);
DROP TABLE agent_routine_trigger_events;
DROP TABLE agent_routine_triggers;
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
ALTER TABLE agent_followups DROP COLUMN routine_id;
DELETE FROM schema_migrations WHERE version = 20261215162600;
COMMIT;
