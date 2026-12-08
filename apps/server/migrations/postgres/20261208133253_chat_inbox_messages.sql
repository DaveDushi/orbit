-- Postgres: the same change as apps/server/migrations/20261208133253_chat_inbox_messages.sql
-- Direct messages and replies in followed threads in the inbox (kind chat_message, one item for each DM or thread,
-- moved up by each new message), and the thread of a chat item (chat_thread_root_id).
-- Rollback: scripts/rollback/20261208133253_chat_inbox_messages.postgres.sql.
ALTER TABLE notifications ADD COLUMN chat_thread_root_id TEXT REFERENCES chat_messages(id) ON DELETE CASCADE;
CREATE INDEX notifications_chat_thread ON notifications (chat_thread_root_id, recipient_user_id)
    WHERE chat_thread_root_id IS NOT NULL;

-- The baseline's unnamed CHECK that ties chat_conversation_id to chat_mentioned, found by its definition.
DO $$
DECLARE name TEXT;
BEGIN
    FOR name IN SELECT conname FROM pg_constraint
        WHERE conrelid = 'notifications'::regclass AND contype = 'c'
          AND pg_get_constraintdef(oid) LIKE '%''chat_mentioned''::text) = (chat_conversation_id IS NOT NULL)%'
    LOOP
        EXECUTE format('ALTER TABLE notifications DROP CONSTRAINT %I', name);
    END LOOP;
END $$;
ALTER TABLE notifications ADD CONSTRAINT notifications_chat_check
    CHECK ((kind IN ('chat_mentioned', 'chat_message')) = (chat_conversation_id IS NOT NULL)
        AND (chat_thread_root_id IS NULL OR chat_conversation_id IS NOT NULL));

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications DROP CONSTRAINT notifications_scope_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check
    CHECK (kind IN ('task_assigned', 'comment_mentioned', 'description_mentioned',
                    'page_comment_mentioned', 'page_mentioned', 'chat_mentioned',
                    'task_commented', 'task_status_changed', 'chat_reported',
                    'github_review_requested', 'github_review', 'github_merged', 'chat_message'));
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
                     'github_merged', 'chat_message')
            AND task_id IS NULL AND comment_id IS NULL
            AND page_id IS NULL AND page_thread_id IS NULL AND page_comment_id IS NULL
            AND page_block_id IS NULL)
    );
