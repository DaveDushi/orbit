-- Rollback of migration 20261214093952_improvement_feedback_flow on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the inbox items of suggestion status changes, the screenshots (reconcile deletes their blobs), the category,
-- the workspace and the approval of each request. Requests that wait for approval become declined ("Withdrawn").
BEGIN;

DELETE FROM notifications WHERE kind = 'improvement_status';
ALTER TABLE notifications DROP CONSTRAINT notifications_improvement_check;
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications DROP CONSTRAINT notifications_scope_check;
DROP INDEX notifications_improvement_request;
ALTER TABLE notifications DROP COLUMN improvement_request_id;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check
    CHECK (kind IN ('task_assigned', 'comment_mentioned', 'description_mentioned',
                    'page_comment_mentioned', 'page_mentioned', 'chat_mentioned',
                    'task_commented', 'task_status_changed', 'chat_reported',
                    'github_review_requested', 'github_review', 'github_merged', 'chat_message',
                    'mail_received'));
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
                     'github_merged', 'chat_message', 'mail_received')
            AND task_id IS NULL AND comment_id IS NULL
            AND page_id IS NULL AND page_thread_id IS NULL AND page_comment_id IS NULL
            AND page_block_id IS NULL)
    );

DROP TABLE improvement_screenshots;
UPDATE improvement_requests SET status = 'declined', status_note = 'Withdrawn'
    WHERE status = 'pending_approval' OR (needs_approval = 1 AND approved_at IS NULL);
DROP INDEX improvement_requests_author;
DROP INDEX improvement_requests_workspace;
ALTER TABLE improvement_requests DROP COLUMN category;
ALTER TABLE improvement_requests DROP COLUMN workspace_id;
ALTER TABLE improvement_requests DROP COLUMN needs_approval;
ALTER TABLE improvement_requests DROP COLUMN approved_at;
ALTER TABLE improvement_requests DROP CONSTRAINT improvement_requests_status_check;
ALTER TABLE improvement_requests ADD CONSTRAINT improvement_requests_status_check
    CHECK (status IN ('new', 'building', 'review', 'live', 'declined'));

DELETE FROM schema_migrations WHERE version = 20261214093952;
COMMIT;
