-- Postgres: the same change as apps/server/migrations/20261123100025_github_pull_review.sql.
-- GitHub pull request review: the workspace App's OAuth client, one GitHub connection for each member, the
-- single-use states of the OAuth web flow (PKCE), and pull request notices in the inbox.
-- Rollback (an older binary refuses this schema): scripts/rollback/20261123100025_github_pull_review.postgres.sql.
ALTER TABLE github_apps ADD COLUMN client_id TEXT CHECK (client_id IS NULL OR length(client_id) BETWEEN 1 AND 100);
ALTER TABLE github_apps ADD COLUMN client_secret_encrypted BYTEA;

CREATE TABLE github_user_connections (
    workspace_id TEXT NOT NULL REFERENCES github_apps(workspace_id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    github_user_id BIGINT NOT NULL,
    login TEXT NOT NULL,
    access_token_encrypted BYTEA NOT NULL,
    access_expires_at BIGINT,
    refresh_token_encrypted BYTEA,
    refresh_expires_at BIGINT,
    broken BIGINT NOT NULL DEFAULT 0 CHECK (broken IN (0, 1)),
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (workspace_id, user_id),
    UNIQUE (workspace_id, github_user_id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES memberships(workspace_id, user_id) ON DELETE CASCADE
);
CREATE INDEX github_user_connections_user ON github_user_connections (user_id);

CREATE TABLE github_user_authorizations (
    state_hash BYTEA PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES github_apps(workspace_id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_verifier_encrypted BYTEA NOT NULL,
    client TEXT NOT NULL CHECK (client IN ('web', 'mobile')),
    return_url TEXT,
    -- After GitHub's callback: its code, and the hash of the one-time token the signed-in member finishes with.
    code_encrypted BYTEA,
    finish_hash BYTEA,
    expires_at BIGINT NOT NULL
);
CREATE INDEX github_user_authorizations_expiry ON github_user_authorizations (expires_at);
CREATE UNIQUE INDEX github_user_authorizations_finish ON github_user_authorizations (finish_hash);
CREATE INDEX github_user_authorizations_user ON github_user_authorizations (user_id);

-- Push for pull request notices; on by default.
ALTER TABLE notification_prefs ADD COLUMN github BIGINT NOT NULL DEFAULT 1 CHECK (github IN (0, 1));

ALTER TABLE notifications ADD COLUMN github_repository TEXT
    CHECK (github_repository IS NULL OR length(github_repository) BETWEEN 3 AND 200);
ALTER TABLE notifications ADD COLUMN github_pull_number BIGINT
    CHECK (github_pull_number IS NULL OR github_pull_number > 0);
ALTER TABLE notifications ADD COLUMN github_review_state TEXT
    CHECK (github_review_state IN ('approved', 'changes_requested', 'commented'));
ALTER TABLE notifications ADD COLUMN github_comment_id BIGINT;

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications DROP CONSTRAINT notifications_scope_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check
    CHECK (kind IN ('task_assigned', 'comment_mentioned', 'description_mentioned',
                    'page_comment_mentioned', 'page_mentioned', 'chat_mentioned',
                    'task_commented', 'task_status_changed', 'chat_reported',
                    'github_review_requested', 'github_review', 'github_merged'));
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
                     'github_merged')
            AND task_id IS NULL AND comment_id IS NULL
            AND page_id IS NULL AND page_thread_id IS NULL AND page_comment_id IS NULL
            AND page_block_id IS NULL)
    );
ALTER TABLE notifications ADD CONSTRAINT notifications_github_check
    CHECK (
        ((kind IN ('github_review_requested', 'github_review', 'github_merged')) = (github_repository IS NOT NULL))
        AND ((github_repository IS NULL) = (github_pull_number IS NULL))
        AND ((kind = 'github_review') = (github_review_state IS NOT NULL))
    );
