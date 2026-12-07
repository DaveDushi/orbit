-- Postgres: the same change as apps/server/migrations/20261207132343_agent_relays.sql
-- A direct message that an agent sent for its driver (`send_direct_message`, agent/direct_messages.go): the DM with
-- the target, and the thread where the driver asked. A reply of the target in that DM goes back into that thread
-- ("Cody replied: …") until expires_at; the first one answers the agent there when it waits.
CREATE TABLE agent_relays (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    dm_conversation_id TEXT NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    sent_message_id TEXT NOT NULL,
    sender_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    target_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    requester_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_user_id TEXT,
    origin_conversation_id TEXT NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    origin_root_message_id TEXT,
    origin_thread_key TEXT NOT NULL,
    wait_for_reply BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    expires_at BIGINT NOT NULL,
    answered_at BIGINT,
    closed_at BIGINT
);

CREATE INDEX agent_relays_open ON agent_relays (dm_conversation_id, target_user_id) WHERE closed_at IS NULL;
