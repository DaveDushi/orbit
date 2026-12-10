-- Postgres: the same change as apps/server/migrations/20261210191104_mail_notifications.sql
-- New mail in the inbox (kind mail_received, one item for each mail thread and reader) and the Mail switch of the
-- notification settings (docs/mail-notifications.md). The scope trigger is not changed: the ingest writes the item
-- in the thread's own workspace.
-- Rollback: scripts/rollback/20261210191104_mail_notifications.postgres.sql.
ALTER TABLE notifications ADD COLUMN mail_thread_id TEXT REFERENCES mail_threads(id) ON DELETE CASCADE;
CREATE INDEX notifications_mail_thread ON notifications (mail_thread_id, recipient_user_id)
    WHERE mail_thread_id IS NOT NULL;
ALTER TABLE notifications ADD CONSTRAINT notifications_mail_check
    CHECK ((kind = 'mail_received') = (mail_thread_id IS NOT NULL));

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications DROP CONSTRAINT notifications_scope_check;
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

ALTER TABLE notification_prefs ADD COLUMN mail BIGINT NOT NULL DEFAULT 1 CHECK (mail IN (0, 1));
