-- "Suggest a change" for members (docs/improvements.md): a category (bug or idea), the workspace it was sent from
-- (the author's inbox item goes there), approval of a member's request by an installation admin
-- (status pending_approval, needs_approval, approved_at), a screenshot (an attachment blob, like a profile picture),
-- and the inbox item that tells the author of a status change (kind improvement_status).
-- Rollback (an older binary refuses this schema): scripts/rollback/20261214093952_improvement_feedback_flow.sqlite.sql.
PRAGMA defer_foreign_keys = ON;

-- The status CHECK changes, so the table is rebuilt from its shape in 0073.
CREATE TABLE improvement_requests_backup AS SELECT * FROM improvement_requests;
DROP TABLE improvement_requests;

CREATE TABLE improvement_requests (
    id TEXT PRIMARY KEY,
    author_id TEXT NOT NULL REFERENCES users(id),
    body TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 4000),
    context_path TEXT NOT NULL CHECK (length(context_path) <= 2048),
    context_viewport TEXT NOT NULL CHECK (length(context_viewport) <= 32),
    context_revision TEXT NOT NULL CHECK (length(context_revision) <= 128),
    status TEXT NOT NULL DEFAULT 'new'
        CHECK (status IN ('pending_approval', 'new', 'building', 'review', 'live', 'declined')),
    status_note TEXT CHECK (status_note IS NULL OR length(status_note) BETWEEN 1 AND 2000),
    link TEXT CHECK (link IS NULL OR length(link) BETWEEN 1 AND 500),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    category TEXT NOT NULL DEFAULT 'idea' CHECK (category IN ('bug', 'idea')),
    workspace_id TEXT REFERENCES workspaces(id) ON DELETE SET NULL,
    -- A member's request waits for an installation admin; the operator sees it only once approved.
    needs_approval INTEGER NOT NULL DEFAULT 0 CHECK (needs_approval IN (0, 1)),
    approved_at INTEGER
);

INSERT INTO improvement_requests (id, author_id, body, context_path, context_viewport, context_revision, status,
                                  status_note, link, created_at, updated_at)
SELECT id, author_id, body, context_path, context_viewport, context_revision, status, status_note, link, created_at,
       updated_at
FROM improvement_requests_backup;

DROP TABLE improvement_requests_backup;

CREATE INDEX improvement_requests_status ON improvement_requests (status, created_at);
CREATE INDEX improvement_requests_created ON improvement_requests (created_at);
CREATE INDEX improvement_requests_author ON improvement_requests (author_id, created_at);
CREATE INDEX improvement_requests_workspace ON improvement_requests (workspace_id);

-- PNG, JPEG or WebP (checked by magic bytes, SVG refused), at most 5 MiB.
CREATE TABLE improvement_screenshots (
    request_id TEXT PRIMARY KEY REFERENCES improvement_requests(id) ON DELETE CASCADE,
    mime_type TEXT NOT NULL CHECK (mime_type IN ('image/png', 'image/jpeg', 'image/webp')),
    blob_id TEXT NOT NULL REFERENCES attachment_blobs(id) ON DELETE RESTRICT,
    byte_size INTEGER NOT NULL CHECK (byte_size BETWEEN 1 AND 5242880),
    created_at INTEGER NOT NULL
);
CREATE INDEX improvement_screenshots_blob ON improvement_screenshots (blob_id);

-- The kind CHECK changes, so the table is rebuilt from its last shape (20261210191104_mail_notifications).

CREATE TABLE notifications_backup AS SELECT * FROM notifications;
DROP TABLE notifications;

CREATE TABLE notifications (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    recipient_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    actor_user_id TEXT REFERENCES users(id) ON DELETE RESTRICT,
    kind TEXT NOT NULL
        CHECK (kind IN ('task_assigned', 'comment_mentioned', 'description_mentioned',
                        'page_comment_mentioned', 'page_mentioned', 'chat_mentioned',
                        'task_commented', 'task_status_changed', 'chat_reported',
                        'github_review_requested', 'github_review', 'github_merged', 'chat_message',
                        'mail_received', 'improvement_status')),
    task_id TEXT REFERENCES tasks(id) ON DELETE CASCADE,
    comment_id TEXT REFERENCES task_comments(id) ON DELETE CASCADE,
    page_id TEXT REFERENCES pages(id) ON DELETE CASCADE,
    page_thread_id TEXT REFERENCES page_threads(id) ON DELETE CASCADE,
    page_comment_id TEXT REFERENCES page_comments(id) ON DELETE CASCADE,
    page_block_id TEXT CHECK (page_block_id IS NULL OR length(page_block_id) BETWEEN 1 AND 64),
    chat_conversation_id TEXT REFERENCES chat_conversations(id) ON DELETE CASCADE,
    chat_message_id TEXT REFERENCES chat_messages(id) ON DELETE CASCADE,
    dedupe_key TEXT NOT NULL UNIQUE,
    read_at INTEGER,
    created_at INTEGER NOT NULL,
    pushed_at INTEGER,
    actor_github_login TEXT CHECK (actor_github_login IS NULL OR length(actor_github_login) BETWEEN 1 AND 100),
    chat_report_id TEXT REFERENCES chat_message_reports(id) ON DELETE CASCADE,
    -- GitHub pull request notices: the repository (`owner/repo`), the number, the review's result and the comment
    -- to open. Who acted is actor_user_id (a member who connected that GitHub account) or actor_github_login.
    github_repository TEXT CHECK (github_repository IS NULL OR length(github_repository) BETWEEN 3 AND 200),
    github_pull_number INTEGER CHECK (github_pull_number IS NULL OR github_pull_number > 0),
    github_review_state TEXT CHECK (github_review_state IN ('approved', 'changes_requested', 'commented')),
    github_comment_id INTEGER,
    import_source TEXT CHECK (import_source IN ('asana', 'linear', 'trello', 'notion', 'obsidian')),
    import_id TEXT,
    import_status TEXT CHECK (import_status IN ('completed', 'failed')),
    github_actor_login TEXT,
    -- The thread of a chat item whose message is a reply that shows only in the thread.
    chat_thread_root_id TEXT REFERENCES chat_messages(id) ON DELETE CASCADE,
    -- The mail thread of a mail_received item (one item for each thread, moved up by each new message).
    mail_thread_id TEXT REFERENCES mail_threads(id) ON DELETE CASCADE,
    -- The request of an improvement_status item (one item for each request, moved up by each change).
    improvement_request_id TEXT REFERENCES improvement_requests(id) ON DELETE CASCADE,
    CHECK ((actor_user_id IS NULL) <> (actor_github_login IS NULL)),
    CHECK ((kind IN ('github_review_requested', 'github_review', 'github_merged')) = (github_repository IS NOT NULL)),
    CHECK ((github_repository IS NULL) = (github_pull_number IS NULL)),
    CHECK ((kind = 'github_review') = (github_review_state IS NOT NULL)),
    CHECK ((kind = 'chat_reported') = (chat_report_id IS NOT NULL)),
    CHECK ((kind IN ('chat_mentioned', 'chat_message')) = (chat_conversation_id IS NOT NULL)),
    CHECK (chat_thread_root_id IS NULL OR chat_conversation_id IS NOT NULL),
    CHECK ((chat_conversation_id IS NULL) = (chat_message_id IS NULL)),
    CHECK ((kind = 'mail_received') = (mail_thread_id IS NOT NULL)),
    CHECK ((kind = 'improvement_status') = (improvement_request_id IS NOT NULL)),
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
    )
);

INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_user_id, kind, task_id,
                           comment_id, page_id, page_thread_id, page_comment_id, page_block_id,
                           chat_conversation_id, chat_message_id, dedupe_key, read_at, created_at,
                           pushed_at, actor_github_login, chat_report_id, github_repository,
                           github_pull_number, github_review_state, github_comment_id, import_source, import_id,
                           import_status, github_actor_login, chat_thread_root_id, mail_thread_id)
SELECT id, workspace_id, recipient_user_id, actor_user_id, kind, task_id,
       comment_id, page_id, page_thread_id, page_comment_id, page_block_id,
       chat_conversation_id, chat_message_id, dedupe_key, read_at, created_at, pushed_at,
       actor_github_login, chat_report_id, github_repository, github_pull_number, github_review_state,
       github_comment_id, import_source, import_id, import_status, github_actor_login, chat_thread_root_id,
       mail_thread_id
FROM notifications_backup;

DROP TABLE notifications_backup;

CREATE INDEX notifications_inbox ON notifications (
    workspace_id,
    recipient_user_id,
    created_at,
    id
);
CREATE INDEX notifications_task ON notifications (task_id);
CREATE INDEX notifications_comment ON notifications (comment_id);
CREATE INDEX notifications_page ON notifications (page_id);
CREATE INDEX notifications_page_thread ON notifications (page_thread_id);
CREATE INDEX notifications_page_comment ON notifications (page_comment_id);
CREATE INDEX notifications_recipient ON notifications (recipient_user_id);
CREATE INDEX notifications_actor ON notifications (actor_user_id);
CREATE INDEX notifications_chat_message ON notifications (chat_message_id);
-- Reading a conversation marks its unread mention notifications as read.
CREATE INDEX notifications_chat_unread ON notifications (chat_conversation_id, recipient_user_id)
    WHERE read_at IS NULL AND chat_conversation_id IS NOT NULL;
-- The 10-minute dedupe looks up the recipient's latest page mention of a page.
CREATE INDEX notifications_page_mentions ON notifications (page_id, recipient_user_id, created_at)
    WHERE kind = 'page_mentioned';

CREATE INDEX notifications_unpushed ON notifications (id) WHERE pushed_at IS NULL;
CREATE INDEX notifications_chat_report ON notifications (chat_report_id);
-- Reading a thread marks its unread chat items as read.
CREATE INDEX notifications_chat_thread ON notifications (chat_thread_root_id, recipient_user_id)
    WHERE chat_thread_root_id IS NOT NULL;
-- Reading a mail thread marks its unread item as read; a purged thread takes its items along.
CREATE INDEX notifications_mail_thread ON notifications (mail_thread_id, recipient_user_id)
    WHERE mail_thread_id IS NOT NULL;
CREATE INDEX notifications_improvement_request ON notifications (improvement_request_id)
    WHERE improvement_request_id IS NOT NULL;

CREATE TRIGGER notifications_validate_scope_insert
BEFORE INSERT ON notifications
WHEN NOT EXISTS (
    SELECT 1 FROM memberships
    WHERE memberships.workspace_id = NEW.workspace_id
      AND memberships.user_id = NEW.recipient_user_id
) OR (
    NEW.task_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM tasks
        WHERE tasks.id = NEW.task_id AND tasks.workspace_id = NEW.workspace_id
    )
) OR (
    NEW.comment_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM task_comments
        WHERE task_comments.id = NEW.comment_id
          AND task_comments.task_id = NEW.task_id
          AND task_comments.workspace_id = NEW.workspace_id
    )
) OR (
    NEW.page_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM pages
        WHERE pages.id = NEW.page_id
          AND pages.workspace_id = NEW.workspace_id
          AND (pages.owner_id IS NULL OR pages.owner_id = NEW.recipient_user_id)
    )
) OR (
    NEW.chat_message_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM chat_messages
        JOIN chat_conversations ON chat_conversations.id = chat_messages.conversation_id
        WHERE chat_messages.id = NEW.chat_message_id
          AND chat_messages.conversation_id = NEW.chat_conversation_id
          AND chat_conversations.workspace_id = NEW.workspace_id
    )
) OR (
    NEW.page_comment_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM page_comments
        WHERE page_comments.id = NEW.page_comment_id
          AND page_comments.thread_id = NEW.page_thread_id
          AND page_comments.page_id = NEW.page_id
          AND page_comments.workspace_id = NEW.workspace_id
    )
) OR (
    NEW.mail_thread_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM mail_threads
        WHERE mail_threads.id = NEW.mail_thread_id AND mail_threads.workspace_id = NEW.workspace_id
    )
)
BEGIN
    SELECT RAISE(ABORT, 'notification must belong to the workspace task, a page the recipient can see, a chat message or a mail thread');
END;
