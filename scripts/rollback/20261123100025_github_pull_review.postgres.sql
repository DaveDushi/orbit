-- Rollback of migration 20261123100025_github_pull_review on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the members' GitHub connections, open connect flows, the GitHub OAuth client and pull request notices.
-- Kept: the GitHub App, its installations, project connections and the task, comment and label sync.
BEGIN;

DROP TABLE github_user_authorizations;
DROP TABLE github_user_connections;
ALTER TABLE github_apps DROP COLUMN client_secret_encrypted;
ALTER TABLE github_apps DROP COLUMN client_id;
ALTER TABLE notification_prefs DROP COLUMN github;

DELETE FROM notifications WHERE kind IN ('github_review_requested', 'github_review', 'github_merged');
ALTER TABLE notifications DROP CONSTRAINT notifications_github_check;
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications DROP CONSTRAINT notifications_scope_check;
ALTER TABLE notifications DROP COLUMN github_repository;
ALTER TABLE notifications DROP COLUMN github_pull_number;
ALTER TABLE notifications DROP COLUMN github_review_state;
ALTER TABLE notifications DROP COLUMN github_comment_id;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check
    CHECK (kind IN ('task_assigned', 'comment_mentioned', 'description_mentioned',
                    'page_comment_mentioned', 'page_mentioned', 'chat_mentioned',
                    'task_commented', 'task_status_changed', 'chat_reported'));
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
        OR (kind IN ('chat_mentioned', 'chat_reported')
            AND task_id IS NULL AND comment_id IS NULL
            AND page_id IS NULL AND page_thread_id IS NULL AND page_comment_id IS NULL
            AND page_block_id IS NULL)
    );

DELETE FROM schema_migrations WHERE version = 20261123100025;
COMMIT;
