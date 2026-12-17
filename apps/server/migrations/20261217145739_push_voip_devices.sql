-- The iPhone app's PushKit (VoIP) tokens (.ai/huddles.md, "CallKit"): a huddle's ring reaches the phone as a phone
-- call. Apart from push_devices: PushKit gives the app another token, and APNs takes it on another topic
-- (<bundle id>.voip). As with push_devices, the row goes with the session that made it, and a token moves to whoever
-- registers it last. Additive only: a server without this table's code ignores it.
CREATE TABLE push_voip_devices (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    -- The PushKit token, lowercase hex.
    token TEXT NOT NULL UNIQUE CHECK (length(token) BETWEEN 32 AND 200),
    created_at INTEGER NOT NULL,
    -- Pushes that failed in a row; the server removes the device after a few (see push_devices.failures).
    failures INTEGER NOT NULL DEFAULT 0 CHECK (failures >= 0)
);

CREATE INDEX push_voip_devices_user ON push_voip_devices (user_id);
-- For the cascade when a session is deleted.
CREATE INDEX push_voip_devices_session ON push_voip_devices (session_id);
