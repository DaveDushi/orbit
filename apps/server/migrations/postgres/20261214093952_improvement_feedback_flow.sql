-- Postgres: the same change as apps/server/migrations/20261214093952_improvement_feedback_flow.sql
-- "Suggest a change" for members (docs/improvements.md): a category, the workspace it was sent from, approval of a
-- member's request, a screenshot, and the inbox item that tells the author of a status change.
-- Rollback: scripts/rollback/20261214093952_improvement_feedback_flow.postgres.sql.
ALTER TABLE improvement_requests DROP CONSTRAINT improvement_requests_status_check;
ALTER TABLE improvement_requests ADD CONSTRAINT improvement_requests_status_check
    CHECK (status IN ('pending_approval', 'new', 'building', 'review', 'live', 'declined'));
ALTER TABLE improvement_requests ADD COLUMN category TEXT NOT NULL DEFAULT 'idea'
    CHECK (category IN ('bug', 'idea'));
ALTER TABLE improvement_requests ADD COLUMN workspace_id TEXT REFERENCES workspaces(id) ON DELETE SET NULL;
ALTER TABLE improvement_requests ADD COLUMN needs_approval BIGINT NOT NULL DEFAULT 0 CHECK (needs_approval IN (0, 1));
ALTER TABLE improvement_requests ADD COLUMN approved_at BIGINT;
CREATE INDEX improvement_requests_author ON improvement_requests (author_id, created_at);
CREATE INDEX improvement_requests_workspace ON improvement_requests (workspace_id);

CREATE TABLE improvement_screenshots (
    request_id TEXT PRIMARY KEY REFERENCES improvement_requests(id) ON DELETE CASCADE,
    mime_type TEXT NOT NULL CHECK (mime_type IN ('image/png', 'image/jpeg', 'image/webp')),
    blob_id TEXT NOT NULL REFERENCES attachment_blobs(id) ON DELETE RESTRICT,
    byte_size BIGINT NOT NULL CHECK (byte_size BETWEEN 1 AND 5242880),
    created_at BIGINT NOT NULL
);
CREATE INDEX improvement_screenshots_blob ON improvement_screenshots (blob_id);

ALTER TABLE notifications ADD COLUMN improvement_request_id TEXT
    REFERENCES improvement_requests(id) ON DELETE CASCADE;
CREATE INDEX notifications_improvement_request ON notifications (improvement_request_id)
    WHERE improvement_request_id IS NOT NULL;
ALTER TABLE notifications ADD CONSTRAINT notifications_improvement_check
    CHECK ((kind = 'improvement_status') = (improvement_request_id IS NOT NULL));

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications DROP CONSTRAINT notifications_scope_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check
    CHECK (kind IN ('task_assigned', 'comment_mentioned', 'description_mentioned',
                    'page_comment_mentioned', 'page_mentioned', 'chat_mentioned',
                    'task_commented', 'task_status_changed', 'chat_reported',
                    'github_review_requested', 'github_review', 'github_merged', 'chat_message',
                    'mail_received', 'improvement_status'));
ALTER TABLE notifications ADD CONSTRAINT notifications_scope_check
    CHECK (
        (kind IN ('task_assigned', 'comment_mentioned', 'description_mentioned',
                  'task_commented', 'task_status_changed')
            AND task_id IS NOT NULL
            AND page_id IS NULL AND page_thread_id IS NULL AND page_comment_id IS NULL
            AND page_block_id IS NULL)
        OR (kind = 'page_comment_mentioned'
            AND task_id IS NULL AND comment_id IS NULL
            AND page_id IS NOT NULL AND page_thread_id IS NOT NULL AND page_comment_id IS NOT NULL
            AND page_block_id IS NULL)
        OR (kind = 'page_mentioned'
            AND task_id IS NULL AND comment_id IS NULL
            AND page_id IS NOT NULL AND page_thread_id IS NULL AND page_comment_id IS NULL)
        OR (kind IN ('chat_mentioned', 'chat_reported', 'github_review_requested', 'github_review',
                     'github_merged', 'chat_message', 'mail_received', 'improvement_status')
            AND task_id IS NULL AND comment_id IS NULL
            AND page_id IS NULL AND page_thread_id IS NULL AND page_comment_id IS NULL
            AND page_block_id IS NULL)
    );
