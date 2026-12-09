-- Postgres: the same change as apps/server/migrations/20261209183828_chat_voice_notes.sql
-- Voice notes in chat (docs/chat-voice-notes.md): a chat file recorded in the composer has its length and a small
-- waveform (the uploader's measure), and chat_voice_notes holds what the chat.voice job made of its stored version:
-- the transcript and, for a recording that iPhones cannot play (WebM, Ogg), an M4A (AAC) copy. One row for each
-- source blob, so a forward (a new chat_message_files row on the same blob) shares it.
-- Rollback: scripts/rollback/20261209183828_chat_voice_notes.postgres.sql.
ALTER TABLE chat_message_files ADD COLUMN voice_duration_ms BIGINT
    CHECK (voice_duration_ms IS NULL OR (voice_duration_ms >= 0 AND voice_duration_ms <= 600000));
ALTER TABLE chat_message_files ADD COLUMN voice_waveform TEXT
    CHECK (voice_waveform IS NULL OR length(voice_waveform) <= 200);

CREATE TABLE chat_voice_notes (
    source_blob_id TEXT PRIMARY KEY REFERENCES attachment_blobs(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- 'skipped': the transcriber (whisper.cpp) or its model is not installed on this server.
    status TEXT NOT NULL CHECK (status IN ('pending', 'ready', 'failed', 'skipped')),
    transcript TEXT CHECK (transcript IS NULL OR length(transcript) <= 20000),
    language TEXT CHECK (language IS NULL OR length(language) <= 16),
    -- The M4A copy for players that cannot play the original; NULL for an AAC original. Named blob_id so the blob
    -- reference count of the upload service (BlobReferenceCount) sees it.
    blob_id TEXT REFERENCES attachment_blobs(id) ON DELETE SET NULL,
    -- The length that ffmpeg measured; NULL until the job ran.
    duration_ms BIGINT CHECK (duration_ms IS NULL OR duration_ms >= 0),
    detail TEXT CHECK (detail IS NULL OR length(detail) <= 500),
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL
);

CREATE INDEX chat_voice_notes_workspace ON chat_voice_notes (workspace_id);
CREATE INDEX chat_voice_notes_blob ON chat_voice_notes (blob_id) WHERE blob_id IS NOT NULL;
