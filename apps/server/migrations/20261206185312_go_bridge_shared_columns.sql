-- SQLite. Postgres: postgres/20261206185312_go_bridge_shared_columns.sql.
--
-- Go schema bridge, part 2 of 2 (.ai/go-port.md): the columns upstream's Go server reads in tables this fork shares
-- with upstream, with upstream's own definitions and backfills (upstream commit 2de83b163; the upstream migration of
-- each block is named). The Rust server ignores them: every new column is NULL or has a default. Needs part 1
-- (20261206185311_go_bridge_upstream_tables) for instance_settings.mail_send_route_id.

-- Profile pronouns: upstream 0040 (this fork's 0061 dropped the column).
ALTER TABLE users ADD COLUMN pronouns TEXT CHECK (pronouns IS NULL OR length(pronouns) BETWEEN 1 AND 40);

-- Orbit Cloud trials (upstream 0097_owner_trials); only read when ORBIT_CLOUD is on. Existing trials keep their end.
ALTER TABLE users ADD COLUMN trial_started_at BIGINT;
ALTER TABLE workspaces ADD COLUMN trial_started_at BIGINT NOT NULL DEFAULT 0;
UPDATE workspaces SET trial_started_at = created_at;
UPDATE users SET trial_started_at = (
    SELECT MIN(workspaces.created_at) FROM memberships
    JOIN workspaces ON workspaces.id = memberships.workspace_id
    WHERE memberships.user_id = users.id AND memberships.role = 'owner' AND workspaces.billing_exempt = 0
);

-- Recent sign-in confirmation of a session (upstream 0061_sign_in_providers).
ALTER TABLE sessions ADD COLUMN reauthenticated_at INTEGER;

-- Import ids of tasks and comments (upstream 20261111122347_api_import_external_ids).
ALTER TABLE tasks ADD COLUMN external_id TEXT;
ALTER TABLE task_comments ADD COLUMN external_id TEXT;
CREATE UNIQUE INDEX tasks_external_id ON tasks (workspace_id, external_id);
CREATE UNIQUE INDEX task_comments_external_id ON task_comments (workspace_id, external_id);

-- The origin a GitHub app was registered from (upstream 20261119105541_github_pull_review).
ALTER TABLE github_apps ADD COLUMN callback_origin TEXT;

-- Import start time and "import finished" notices (upstream 0082_import_finished_notices). Upstream's table CHECKs
-- that tie these columns to the kind 'import_finished' are not added: this fork's kind CHECK does not allow that kind,
-- so the Rust server never reads a notice it does not know.
ALTER TABLE notion_imports ADD COLUMN started_at INTEGER;
ALTER TABLE notifications ADD COLUMN import_source TEXT
    CHECK (import_source IN ('asana', 'linear', 'trello', 'notion', 'obsidian'));
ALTER TABLE notifications ADD COLUMN import_id TEXT;
ALTER TABLE notifications ADD COLUMN import_status TEXT CHECK (import_status IN ('completed', 'failed'));

-- Who acted on GitHub, by login, on every GitHub pull request notice (upstream 20261119105541_github_pull_review).
-- This fork keeps the login only when the actor has no Orbit account (actor_github_login); the server writes both
-- columns from now on, and old notices take the login of the member's GitHub connection.
ALTER TABLE notifications ADD COLUMN github_actor_login TEXT;
UPDATE notifications SET github_actor_login = COALESCE(actor_github_login, (
    SELECT github_user_connections.login FROM github_user_connections
    WHERE github_user_connections.workspace_id = notifications.workspace_id
      AND github_user_connections.user_id = notifications.actor_user_id
))
WHERE github_repository IS NOT NULL;

-- Personal exports (upstream 0084_workspace_export_modes): one export per (workspace, requester, mode) is queued or
-- running at a time. The Rust server still allows one per workspace: it checks that itself before it inserts.
ALTER TABLE workspace_exports ADD COLUMN mode TEXT NOT NULL DEFAULT 'full'
    CHECK (mode IN ('full', 'personal'));
DROP INDEX workspace_exports_one_active;
CREATE UNIQUE INDEX workspace_exports_one_active ON workspace_exports (workspace_id, requested_by, mode)
    WHERE status IN ('queued', 'running');

-- Instance settings (upstream 20261111122204_mail, 20261111122359_files_bucket, 20261115110945_mail_send,
-- 20261121164030_oidc_provision, 20261125075245_frame_origins,
-- 20261125103650_custom_page_mode, 20261130104137_mail_hostname).
ALTER TABLE instance_settings ADD COLUMN mail_enabled INTEGER NOT NULL DEFAULT 0
    CHECK (mail_enabled IN (0, 1));
ALTER TABLE instance_settings ADD COLUMN mail_workspace_providers_enabled INTEGER NOT NULL DEFAULT 1
    CHECK (mail_workspace_providers_enabled IN (0, 1));
ALTER TABLE instance_settings ADD COLUMN mail_send_route_id TEXT REFERENCES mail_send_routes(id)
    ON DELETE SET NULL;
ALTER TABLE instance_settings ADD COLUMN mail_send_tiers TEXT NOT NULL
    DEFAULT '{"new":{"per_user_hour":30,"per_user_day":100,"per_ws_hour":60,"per_ws_day":200,"max_recipients":50},"standard":{"per_user_hour":500,"per_user_day":2000,"per_ws_hour":2000,"per_ws_day":10000,"max_recipients":100}}'
    CHECK (json_valid(mail_send_tiers));
ALTER TABLE instance_settings ADD COLUMN mail_hostname TEXT;
ALTER TABLE instance_settings ADD COLUMN oidc_provision BIGINT NOT NULL DEFAULT 0;
ALTER TABLE instance_settings ADD COLUMN custom_page_mode TEXT NOT NULL DEFAULT 'any'
    CHECK (custom_page_mode IN ('any', 'listed', 'off'));
ALTER TABLE instance_settings ADD COLUMN frame_origins TEXT NOT NULL DEFAULT '';
-- The bucket that may hold the attachment files: before upstream's version, files could be only in the bucket
-- saved in Admin.
ALTER TABLE instance_settings ADD COLUMN files_s3_endpoint TEXT;
ALTER TABLE instance_settings ADD COLUMN files_s3_bucket TEXT;
ALTER TABLE instance_settings ADD COLUMN files_s3_prefix TEXT;
UPDATE instance_settings
SET files_s3_endpoint = s3_endpoint, files_s3_bucket = s3_bucket, files_s3_prefix = s3_prefix
WHERE s3_endpoint IS NOT NULL AND s3_bucket IS NOT NULL;

-- Project grants: upstream's member_project_grants has no workspace_id, so the Go server inserts without it. A
-- grant without one takes its project's workspace. SQLite checks NOT NULL after BEFORE triggers but a trigger cannot
-- change NEW, so it inserts the filled row and drops the original (RAISE(IGNORE)).
CREATE TRIGGER member_project_grants_fill_workspace BEFORE INSERT ON member_project_grants
WHEN NEW.workspace_id IS NULL
BEGIN
    INSERT INTO member_project_grants (project_id, workspace_id, user_id, permission)
    VALUES (NEW.project_id, (SELECT workspace_id FROM projects WHERE id = NEW.project_id), NEW.user_id,
            NEW.permission);
    SELECT RAISE(IGNORE);
END;
