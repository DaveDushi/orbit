-- Postgres: the same change as apps/server/migrations/20261220151520_cloud_browser.sql
-- The cloud browser (.ai/cloud-browser.md): Admin → Cloud browser, and each person's choice of browser for agents.
-- The profiles themselves are sealed files on the browser host, never in the database.
CREATE TABLE cloud_browser_settings (
    id BIGINT PRIMARY KEY CHECK (id = 1),
    enabled BIGINT NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    -- everyone: members of a workspace (not guests); admins: installation admins; list: allowed_user_ids (JSON)
    access TEXT NOT NULL DEFAULT 'everyone' CHECK (access IN ('everyone', 'admins', 'list')),
    allowed_user_ids TEXT NOT NULL DEFAULT '[]',
    max_concurrent BIGINT NOT NULL DEFAULT 3 CHECK (max_concurrent BETWEEN 1 AND 10),
    idle_minutes BIGINT NOT NULL DEFAULT 10 CHECK (idle_minutes BETWEEN 2 AND 120),
    memory_mb BIGINT NOT NULL DEFAULT 1024 CHECK (memory_mb BETWEEN 512 AND 4096),
    updated_at BIGINT NOT NULL
);

-- Which browser agents use for the person: the desktop app first, the cloud browser only, the desktop app only.
CREATE TABLE cloud_browser_users (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    preference TEXT NOT NULL DEFAULT 'desktop_first'
        CHECK (preference IN ('desktop_first', 'cloud_only', 'desktop_only')),
    updated_at BIGINT NOT NULL
);
