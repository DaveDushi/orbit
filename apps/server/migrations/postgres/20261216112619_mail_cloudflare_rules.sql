-- Postgres: the same change as apps/server/migrations/20261216112619_mail_cloudflare_rules.sql
-- Orbit manages the Cloudflare Email Routing rules of a domain: its settings, the rules Orbit made or adopted, and
-- the inbox item about rules that failed for a while (kind mail_rules_failed).
-- Rollback: scripts/rollback/20261216112619_mail_cloudflare_rules.postgres.sql.
CREATE TABLE mail_cloudflare_routing (
    domain_id TEXT PRIMARY KEY REFERENCES mail_domains(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    zone_id TEXT NOT NULL CHECK (length(zone_id) BETWEEN 1 AND 64),
    worker_name TEXT NOT NULL CHECK (length(worker_name) BETWEEN 1 AND 100),
    token_sealed BYTEA NOT NULL,
    last_synced_at BIGINT,
    last_error TEXT,
    failing_since BIGINT,
    notified_at BIGINT,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL
);
CREATE INDEX mail_cloudflare_routing_workspace ON mail_cloudflare_routing (workspace_id);

CREATE TABLE mail_cloudflare_rules (
    domain_id TEXT NOT NULL REFERENCES mail_cloudflare_routing(domain_id) ON DELETE CASCADE,
    address TEXT NOT NULL CHECK (length(address) BETWEEN 3 AND 320),
    rule_id TEXT NOT NULL CHECK (length(rule_id) BETWEEN 1 AND 64),
    origin TEXT NOT NULL CHECK (origin IN ('created', 'adopted')),
    created_at BIGINT NOT NULL,
    PRIMARY KEY (domain_id, address)
);

ALTER TABLE notifications ADD COLUMN mail_domain_id TEXT REFERENCES mail_domains(id) ON DELETE CASCADE;
CREATE INDEX notifications_mail_domain ON notifications (mail_domain_id) WHERE mail_domain_id IS NOT NULL;
ALTER TABLE notifications ADD CONSTRAINT notifications_mail_domain_check
    CHECK ((kind = 'mail_rules_failed') = (mail_domain_id IS NOT NULL));

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications DROP CONSTRAINT notifications_scope_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check
    CHECK (kind IN ('task_assigned', 'comment_mentioned', 'description_mentioned',
                    'page_comment_mentioned', 'page_mentioned', 'chat_mentioned',
                    'task_commented', 'task_status_changed', 'chat_reported',
                    'github_review_requested', 'github_review', 'github_merged', 'chat_message',
                    'mail_received', 'improvement_status', 'mail_rules_failed'));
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
                     'github_merged', 'chat_message', 'mail_received', 'improvement_status', 'mail_rules_failed')
            AND task_id IS NULL AND comment_id IS NULL
            AND page_id IS NULL AND page_thread_id IS NULL AND page_comment_id IS NULL
            AND page_block_id IS NULL)
    );
