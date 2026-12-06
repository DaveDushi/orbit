-- SQLite. Postgres: postgres/20261206185311_go_bridge_upstream_tables.sql.
--
-- Go schema bridge, part 1 of 2 (.ai/go-port.md). Upstream coollabsio/orbit moved its server to Go and the Go server
-- reads tables this fork never took (mail, importers, sign-in providers, APNs/FCM devices, custom pages, instance
-- alerts, trials). This migration creates those 56 tables (plus the 4 shadow tables of the FTS5 table mail_search)
-- with their indexes and triggers, so a later Go release of this fork runs on the same database with no migration,
-- and a rollback to the Rust release is a binary swap. The Rust server does not use these tables.
--
-- The SQL is upstream's final schema at upstream commit 2de83b163 (sqlite_master of a fresh database migrated by
-- upstream's own migrations), copied verbatim: tables, then indexes, then triggers, then upstream's one seed row
-- (mail_certificate). Do not edit it by hand.

CREATE TABLE asana_imports (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN (
        'scanning', 'ready', 'queued', 'importing', 'completed', 'failed', 'cancelled', 'expired'
    )),
    token_ciphertext BLOB,
    asana_user_name TEXT,
    tree_json TEXT,
    selection_json TEXT,
    total INTEGER NOT NULL DEFAULT 0 CHECK (total >= 0),
    done INTEGER NOT NULL DEFAULT 0 CHECK (done >= 0),
    failed INTEGER NOT NULL DEFAULT 0 CHECK (failed >= 0),
    report_json TEXT,
    error TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL, started_at INTEGER,
    CHECK (token_ciphertext IS NULL OR status IN ('scanning', 'ready', 'queued', 'importing'))
);

CREATE TABLE asana_import_items (
    import_id TEXT NOT NULL REFERENCES asana_imports(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('project', 'task')),
    asana_gid TEXT NOT NULL,
    project_gid TEXT NOT NULL,
    parent_gid TEXT,
    position INTEGER NOT NULL CHECK (position >= 0),
    title TEXT NOT NULL DEFAULT '',
    data_json TEXT,
    orbit_id TEXT,
    state TEXT NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'created', 'filled', 'failed')),
    error TEXT,
    PRIMARY KEY (import_id, kind, asana_gid),
    UNIQUE (import_id, position)
);

CREATE TABLE linear_imports (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN (
        'scanning', 'ready', 'queued', 'importing', 'completed', 'failed', 'cancelled', 'expired'
    )),
    token_ciphertext BLOB,
    linear_user_name TEXT,
    tree_json TEXT,
    selection_json TEXT,
    total INTEGER NOT NULL DEFAULT 0 CHECK (total >= 0),
    done INTEGER NOT NULL DEFAULT 0 CHECK (done >= 0),
    failed INTEGER NOT NULL DEFAULT 0 CHECK (failed >= 0),
    report_json TEXT,
    error TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL, stage TEXT CHECK (stage IN ('reading', 'creating', 'details', 'linking')), expected BIGINT NOT NULL DEFAULT 0 CHECK (expected >= 0), reading BIGINT NOT NULL DEFAULT 0 CHECK (reading >= 0), waiting_until BIGINT, started_at INTEGER,
    CHECK (token_ciphertext IS NULL OR status IN ('scanning', 'ready', 'queued', 'importing'))
);

CREATE TABLE linear_import_items (
    import_id TEXT NOT NULL REFERENCES linear_imports(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('team', 'issue', 'relation')),
    linear_id TEXT NOT NULL,
    team_id TEXT NOT NULL,
    parent_id TEXT,
    position INTEGER NOT NULL CHECK (position >= 0),
    title TEXT NOT NULL DEFAULT '',
    data_json TEXT,
    orbit_id TEXT,
    state TEXT NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'created', 'filled', 'failed')),
    error TEXT,
    PRIMARY KEY (import_id, kind, linear_id),
    UNIQUE (import_id, position)
);

CREATE TABLE trello_imports (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN (
        'scanning', 'ready', 'queued', 'importing', 'completed', 'failed', 'cancelled', 'expired'
    )),
    key_ciphertext BLOB,
    token_ciphertext BLOB,
    trello_user_name TEXT,
    tree_json TEXT,
    selection_json TEXT,
    total INTEGER NOT NULL DEFAULT 0 CHECK (total >= 0),
    done INTEGER NOT NULL DEFAULT 0 CHECK (done >= 0),
    failed INTEGER NOT NULL DEFAULT 0 CHECK (failed >= 0),
    report_json TEXT,
    error TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL, started_at INTEGER,
    CHECK (
        (key_ciphertext IS NULL AND token_ciphertext IS NULL)
        OR status IN ('scanning', 'ready', 'queued', 'importing')
    )
);

CREATE TABLE trello_import_items (
    import_id TEXT NOT NULL REFERENCES trello_imports(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('board', 'card')),
    trello_id TEXT NOT NULL,
    board_id TEXT NOT NULL,
    position INTEGER NOT NULL CHECK (position >= 0),
    title TEXT NOT NULL DEFAULT '',
    data_json TEXT,
    orbit_id TEXT,
    state TEXT NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'created', 'filled', 'failed')),
    error TEXT,
    PRIMARY KEY (import_id, kind, trello_id),
    UNIQUE (import_id, position)
);

CREATE TABLE obsidian_imports (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN (
        'scanning', 'ready', 'queued', 'importing', 'completed', 'failed', 'cancelled', 'expired'
    )),
    file_name TEXT NOT NULL DEFAULT '',
    archive_bytes INTEGER NOT NULL DEFAULT 0 CHECK (archive_bytes >= 0),
    archive_location TEXT CHECK (archive_location IN ('local', 'bucket', 'workspace_bucket')),
    tree_json TEXT,
    selection_json TEXT,
    target_teamspace_id TEXT REFERENCES teamspaces(id) ON DELETE SET NULL,
    target_private INTEGER NOT NULL DEFAULT 0 CHECK (target_private IN (0, 1)),
    target_parent_page_id TEXT REFERENCES pages(id) ON DELETE SET NULL,
    total INTEGER NOT NULL DEFAULT 0 CHECK (total >= 0),
    done INTEGER NOT NULL DEFAULT 0 CHECK (done >= 0),
    failed INTEGER NOT NULL DEFAULT 0 CHECK (failed >= 0),
    report_json TEXT,
    error TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL, started_at INTEGER,
    CHECK (target_private = 0 OR target_teamspace_id IS NULL)
);

CREATE TABLE obsidian_import_items (
    import_id TEXT NOT NULL REFERENCES obsidian_imports(id) ON DELETE CASCADE,
    path TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('folder', 'note')),
    note_path TEXT,
    parent_path TEXT,
    position INTEGER NOT NULL CHECK (position >= 0),
    title TEXT NOT NULL DEFAULT '',
    page_id TEXT,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'created', 'done', 'failed')),
    error TEXT,
    PRIMARY KEY (import_id, path),
    UNIQUE (import_id, position)
);

CREATE TABLE apns_devices (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    -- The device token, lowercase hex. A phone has one: its row moves to whoever registers it last.
    token TEXT NOT NULL UNIQUE CHECK (length(token) BETWEEN 16 AND 200),
    -- `production` (App Store, TestFlight) or `sandbox` (development builds): which APNs host takes it.
    environment TEXT NOT NULL CHECK (environment IN ('production', 'sandbox')),
    -- What the user sees in the list of devices, e.g. "iPhone · iOS 26.1".
    label TEXT NOT NULL CHECK (length(label) <= 120),
    created_at INTEGER NOT NULL
);

CREATE TABLE import_people (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    source TEXT NOT NULL CHECK (source IN ('asana', 'linear', 'trello')),
    name TEXT NOT NULL,
    name_key TEXT NOT NULL,
    email TEXT,
    user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL, assigning BIGINT NOT NULL DEFAULT 0 CHECK (assigning IN (0, 1)),
    UNIQUE (workspace_id, source, name_key)
);

CREATE TABLE import_person_tasks (
    person_id TEXT NOT NULL REFERENCES import_people(id) ON DELETE CASCADE,
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    PRIMARY KEY (person_id, task_id)
);

CREATE TABLE import_people_backfill (
    import_id TEXT NOT NULL,
    source TEXT NOT NULL CHECK (source IN ('asana', 'linear', 'trello')),
    PRIMARY KEY (source, import_id)
);

CREATE TABLE orbit_imports (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN (
        'scanning', 'ready', 'queued', 'importing', 'completed', 'failed', 'cancelled', 'expired'
    )),
    -- While scanning: where the fetch is.
    phase TEXT CHECK (phase IN ('exporting', 'downloading', 'reading')),
    mode TEXT CHECK (mode IN ('full', 'personal')),
    source_kind TEXT NOT NULL CHECK (source_kind IN ('url', 'upload')),
    source_url TEXT,
    -- From manifest.json, once read; the dedupe key of `orbit_import_links`.
    source_workspace_id TEXT,
    source_workspace_name TEXT,
    exported_by_email TEXT,
    token_ciphertext BLOB,
    remote_export_id TEXT,
    archive_location TEXT CHECK (archive_location IN ('local', 'bucket', 'workspace_bucket')),
    archive_bytes INTEGER NOT NULL DEFAULT 0 CHECK (archive_bytes >= 0),
    tree_json TEXT,
    selection_json TEXT,
    total INTEGER NOT NULL DEFAULT 0 CHECK (total >= 0),
    done INTEGER NOT NULL DEFAULT 0 CHECK (done >= 0),
    failed INTEGER NOT NULL DEFAULT 0 CHECK (failed >= 0),
    report_json TEXT,
    error TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    CHECK (token_ciphertext IS NULL OR status IN ('scanning', 'ready', 'queued', 'importing'))
);

CREATE TABLE orbit_import_items (
    import_id TEXT NOT NULL REFERENCES orbit_imports(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('teamspace', 'project', 'task', 'page', 'channel')),
    source_id TEXT NOT NULL,
    parent_id TEXT,
    path TEXT NOT NULL DEFAULT '',
    position INTEGER NOT NULL CHECK (position >= 0),
    title TEXT NOT NULL DEFAULT '',
    orbit_id TEXT,
    state TEXT NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'created', 'filled', 'failed')),
    error TEXT,
    PRIMARY KEY (import_id, kind, source_id),
    UNIQUE (import_id, position)
);

CREATE TABLE orbit_import_links (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    source_workspace_id TEXT NOT NULL,
    scope TEXT NOT NULL,
    kind TEXT NOT NULL,
    source_id TEXT NOT NULL,
    orbit_id TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, source_workspace_id, scope, kind, source_id)
);

CREATE TABLE used_trials (
    email_key TEXT PRIMARY KEY,
    trial_started_at BIGINT NOT NULL
);

CREATE TABLE mail_providers (
    id TEXT PRIMARY KEY,
    workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('postshiba', 'cloudflare', 'postmark', 'mailgun', 'resend', 'ses')),
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    -- JSON of the kind's secrets, sealed with the app key; associated data `mail-provider:<id>`.
    secrets BLOB NOT NULL,
    -- MX hosts, region, bucket and prefix (JSON).
    settings TEXT NOT NULL CHECK (json_valid(settings)),
    last_received_at INTEGER,
    last_error TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE mailboxes (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('personal', 'shared')),
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    -- The member a personal mailbox belongs to (also its only member); NULL for a shared one.
    -- NULL as well once the owner left the workspace: the server suspends the mailbox in the
    -- same transaction, and it stays for the admins.
    owner_membership_id TEXT REFERENCES memberships(id) ON DELETE SET NULL,
    -- A suspended mailbox refuses mail (`550 5.2.1`).
    status TEXT NOT NULL CHECK (status IN ('active', 'suspended')),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    CHECK (kind = 'personal' OR owner_membership_id IS NULL)
);

CREATE TABLE mail_domains (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- Normalized by the server: lower case, IDNA A-label, no trailing dot.
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 253),
    status TEXT NOT NULL CHECK (status IN ('pending', 'verified', 'suspended', 'disabled')),
    -- Expected in the TXT record at `_orbit-verify.<name>`. A re-added domain gets a new one.
    verify_token TEXT NOT NULL,
    verified_at INTEGER,
    last_verified_at INTEGER,
    -- When a verified domain lost its TXT record; mail is still accepted for a grace period.
    suspended_at INTEGER,
    -- Receives mail for unknown local parts of the domain.
    catch_all_mailbox_id TEXT REFERENCES mailboxes(id) ON DELETE SET NULL,
    -- The last DNS check: a result for each record (verify, mx, dkim, spf, dmarc).
    dns_report TEXT CHECK (dns_report IS NULL OR json_valid(dns_report)),
    checked_at INTEGER,
    -- The provider that receives the domain's mail; NULL: Orbit's own SMTP listener. A provider in
    -- use cannot be deleted (NO ACTION, so a workspace's cascade still removes both).
    provider_id TEXT REFERENCES mail_providers(id),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
, send_route_id TEXT REFERENCES mail_send_routes(id));

CREATE TABLE mail_dkim_keys (
    id TEXT PRIMARY KEY,
    domain_id TEXT NOT NULL REFERENCES mail_domains(id) ON DELETE CASCADE,
    selector TEXT NOT NULL CHECK (length(selector) BETWEEN 1 AND 63),
    -- Base64 DER public key, as in the `p=` tag of the DNS record.
    public_key TEXT NOT NULL,
    -- The private key sealed with the app key; associated data `dkim:<domain_id>:<selector>`.
    private_sealed BLOB NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'active', 'retiring', 'retired')),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (domain_id, selector)
);

CREATE TABLE mail_addresses (
    id TEXT PRIMARY KEY,
    domain_id TEXT NOT NULL REFERENCES mail_domains(id) ON DELETE CASCADE,
    mailbox_id TEXT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    -- Lower case, without a `+tag`.
    local_part TEXT NOT NULL CHECK (length(local_part) BETWEEN 1 AND 64),
    kind TEXT NOT NULL CHECK (kind IN ('primary', 'alias')),
    created_at INTEGER NOT NULL, sender_name TEXT,
    UNIQUE (domain_id, local_part)
);

CREATE TABLE mailbox_members (
    mailbox_id TEXT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    membership_id TEXT NOT NULL REFERENCES memberships(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (mailbox_id, membership_id)
) WITHOUT ROWID;

CREATE TABLE mail_keys (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    version INTEGER NOT NULL CHECK (version >= 1),
    key_sealed BLOB NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, version)
) WITHOUT ROWID;

CREATE TABLE mail_receipts (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- How it arrived (`smtp`; later other adapters).
    source TEXT NOT NULL CHECK (length(source) BETWEEN 1 AND 32),
    -- The raw message sealed with data key `key_version`; associated data `mail-raw:<id>`.
    blob_id TEXT NOT NULL REFERENCES attachment_blobs(id) ON DELETE RESTRICT,
    key_version INTEGER NOT NULL CHECK (key_version >= 1),
    -- SHA-256 (hex) of the raw message before sealing: the dedupe key in a mailbox.
    raw_sha256 TEXT NOT NULL CHECK (length(raw_sha256) = 64),
    size INTEGER NOT NULL CHECK (size >= 0),
    -- NULL for the null sender `<>`.
    mail_from TEXT,
    peer_ip TEXT NOT NULL,
    helo TEXT NOT NULL,
    tls TEXT CHECK (tls IS NULL OR json_valid(tls)),
    -- SPF, DKIM and DMARC results and the aligned domain.
    auth TEXT NOT NULL CHECK (json_valid(auth)),
    status TEXT NOT NULL CHECK (status IN ('pending', 'ingested', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    error TEXT,
    received_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_receipt_recipients (
    receipt_id TEXT NOT NULL REFERENCES mail_receipts(id) ON DELETE CASCADE,
    -- NULL once the address is removed; the ingest then skips this recipient.
    address_id TEXT REFERENCES mail_addresses(id) ON DELETE SET NULL,
    -- The address as sent in `RCPT TO`, with its `+tag`.
    rcpt TEXT NOT NULL CHECK (length(rcpt) BETWEEN 3 AND 320),
    PRIMARY KEY (receipt_id, rcpt)
) WITHOUT ROWID;

CREATE TABLE mail_messages (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    receipt_id TEXT NOT NULL UNIQUE REFERENCES mail_receipts(id) ON DELETE CASCADE,
    raw_sha256 TEXT NOT NULL CHECK (length(raw_sha256) = 64),
    message_id_header TEXT,
    in_reply_to TEXT,
    -- The `References` header: up to 100 message ids (JSON array of strings).
    reference_ids TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(reference_ids)),
    from_name TEXT,
    from_addr TEXT,
    sender TEXT,
    reply_to TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(reply_to)),
    to_addrs TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(to_addrs)),
    cc_addrs TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(cc_addrs)),
    subject TEXT NOT NULL DEFAULT '',
    -- The `Date` header, when it parses.
    sent_at INTEGER,
    received_at INTEGER NOT NULL,
    snippet TEXT NOT NULL DEFAULT '',
    body_text TEXT NOT NULL DEFAULT '',
    has_attachments INTEGER NOT NULL DEFAULT 0 CHECK (has_attachments IN (0, 1)),
    size INTEGER NOT NULL CHECK (size >= 0),
    -- mail-parser's index of the HTML body part, when there is one (rendered on each view).
    html_part INTEGER CHECK (html_part IS NULL OR html_part >= 0),
    -- Why the message shows as plain text only (`parse_failed`, `limit`).
    warning TEXT,
    created_at INTEGER NOT NULL
);

CREATE TABLE mail_attachments (
    id TEXT PRIMARY KEY,
    message_id TEXT NOT NULL REFERENCES mail_messages(id) ON DELETE CASCADE,
    filename TEXT,
    -- The Content-Type of the part, and the type detected from its bytes (served).
    declared_type TEXT NOT NULL,
    sniffed_type TEXT NOT NULL,
    size INTEGER NOT NULL CHECK (size >= 0),
    -- mail-parser's index of the part in the raw message.
    part_id INTEGER NOT NULL CHECK (part_id >= 0),
    content_id TEXT,
    disposition TEXT NOT NULL CHECK (disposition IN ('attachment', 'inline')),
    UNIQUE (message_id, part_id)
);

CREATE TABLE mail_threads (
    -- Stable through VACUUM INTO (backups); the search index refers to it.
    row_id INTEGER PRIMARY KEY,
    id TEXT NOT NULL UNIQUE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    mailbox_id TEXT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    subject TEXT NOT NULL DEFAULT '',
    -- Lower case without `Re:`/`Fwd:` prefixes; a reply joins only on a match or a known sender.
    normalized_subject TEXT NOT NULL DEFAULT '',
    folder TEXT NOT NULL CHECK (folder IN ('inbox', 'archive', 'spam', 'trash')),
    -- The folder before trash, for Restore (inbox when NULL).
    restore_folder TEXT CHECK (restore_folder IS NULL OR restore_folder IN ('inbox', 'archive', 'spam')),
    -- Purged 30 days later.
    trashed_at INTEGER,
    spam_reason TEXT,
    last_message_at INTEGER NOT NULL,
    message_count INTEGER NOT NULL DEFAULT 0 CHECK (message_count >= 0),
    has_attachments INTEGER NOT NULL DEFAULT 0 CHECK (has_attachments IN (0, 1)),
    snippet TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL, last_sent_at INTEGER, last_incoming_at INTEGER,
    CHECK ((folder = 'trash') = (trashed_at IS NOT NULL))
);

CREATE TABLE mail_thread_messages (
    thread_id TEXT NOT NULL REFERENCES mail_threads(id) ON DELETE CASCADE,
    message_id TEXT NOT NULL REFERENCES mail_messages(id) ON DELETE CASCADE,
    mailbox_id TEXT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    raw_sha256 TEXT NOT NULL CHECK (length(raw_sha256) = 64),
    -- From outside the workspace's domains into a thread that started inside them.
    external INTEGER NOT NULL DEFAULT 0 CHECK (external IN (0, 1)),
    created_at INTEGER NOT NULL, outgoing INTEGER NOT NULL DEFAULT 0
    CHECK (outgoing IN (0, 1)),
    PRIMARY KEY (thread_id, message_id),
    -- The dedupe key: the same raw message is delivered to a mailbox once.
    UNIQUE (mailbox_id, raw_sha256)
);

CREATE TABLE mail_thread_user_state (
    thread_id TEXT NOT NULL REFERENCES mail_threads(id) ON DELETE CASCADE,
    membership_id TEXT NOT NULL REFERENCES memberships(id) ON DELETE CASCADE,
    -- Unread while this is NULL or before the thread's `last_message_at`.
    last_read_at INTEGER,
    starred INTEGER NOT NULL DEFAULT 0 CHECK (starred IN (0, 1)),
    PRIMARY KEY (thread_id, membership_id)
) WITHOUT ROWID;

CREATE TABLE mail_labels (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    color TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_thread_labels (
    thread_id TEXT NOT NULL REFERENCES mail_threads(id) ON DELETE CASCADE,
    label_id TEXT NOT NULL REFERENCES mail_labels(id) ON DELETE CASCADE,
    PRIMARY KEY (thread_id, label_id)
) WITHOUT ROWID;

CREATE VIRTUAL TABLE mail_search USING fts5(
    subject,
    people,
    body,
    content = '',
    contentless_delete = 1,
    tokenize = 'unicode61 remove_diacritics 2'
);

CREATE TABLE mail_rejected_deliveries (
    id TEXT PRIMARY KEY,
    workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
    provider_id TEXT NOT NULL REFERENCES mail_providers(id) ON DELETE CASCADE,
    mail_from TEXT,
    recipient TEXT NOT NULL CHECK (length(recipient) BETWEEN 1 AND 320),
    reason TEXT NOT NULL CHECK (reason IN ('unknown_address', 'wrong_route', 'domain_unavailable',
        'mailbox_suspended')),
    received_at INTEGER NOT NULL
);

CREATE TABLE mail_health_tests (
    id TEXT PRIMARY KEY,
    domain_id TEXT NOT NULL REFERENCES mail_domains(id) ON DELETE CASCADE,
    address_local TEXT NOT NULL CHECK (length(address_local) BETWEEN 1 AND 64),
    expires_at INTEGER NOT NULL,
    -- Peer, TLS and SPF/DKIM/DMARC of the test message, once it arrived.
    result TEXT CHECK (result IS NULL OR json_valid(result)),
    received_at INTEGER,
    created_at INTEGER NOT NULL,
    UNIQUE (domain_id, address_local)
);

CREATE TABLE mail_sender_prefs (
    membership_id TEXT NOT NULL REFERENCES memberships(id) ON DELETE CASCADE,
    -- The normalized sender address.
    address TEXT NOT NULL CHECK (length(address) BETWEEN 3 AND 320),
    load_images INTEGER NOT NULL CHECK (load_images IN (0, 1)),
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (membership_id, address)
) WITHOUT ROWID;

CREATE TABLE user_identities (
    provider TEXT NOT NULL CHECK (provider IN ('google', 'github', 'oidc')),
    subject TEXT NOT NULL CHECK (length(subject) BETWEEN 1 AND 512),
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email TEXT,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (provider, subject),
    UNIQUE (user_id, provider)
);

CREATE TABLE mail_send_routes (
    id TEXT PRIMARY KEY,
    workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('direct', 'smtp', 'postshiba', 'postmark', 'resend', 'mailgun',
        'ses', 'cloudflare')),
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    -- The receiving provider this route belongs to, when there is one.
    provider_id TEXT REFERENCES mail_providers(id) ON DELETE SET NULL,
    -- JSON of the kind's secrets, sealed with the app key; associated data `mail-route:<id>`.
    secrets BLOB NOT NULL,
    -- Host, port, security, region, base URL, account ID, stream and max bytes (JSON).
    settings TEXT NOT NULL CHECK (json_valid(settings)),
    last_sent_at INTEGER,
    last_error TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_drafts (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    membership_id TEXT NOT NULL REFERENCES memberships(id) ON DELETE CASCADE,
    mailbox_id TEXT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    from_address_id TEXT NOT NULL REFERENCES mail_addresses(id) ON DELETE CASCADE,
    thread_id TEXT REFERENCES mail_threads(id) ON DELETE CASCADE,
    parent_message_id TEXT REFERENCES mail_messages(id) ON DELETE SET NULL,
    mode TEXT NOT NULL CHECK (mode IN ('new', 'reply', 'reply_all', 'forward', 'forward_attached')),
    to_addrs TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(to_addrs)),
    cc_addrs TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(cc_addrs)),
    bcc_addrs TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(bcc_addrs)),
    subject TEXT NOT NULL DEFAULT '',
    body_html TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 1 CHECK (version >= 1),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    -- One reply draft for each member and thread.
    UNIQUE (thread_id, membership_id)
);

CREATE TABLE mail_draft_files (
    id TEXT PRIMARY KEY,
    draft_id TEXT NOT NULL REFERENCES mail_drafts(id) ON DELETE CASCADE,
    -- For the workspace purge, which removes blob references before the blobs.
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    blob_id TEXT NOT NULL REFERENCES attachment_blobs(id) ON DELETE RESTRICT,
    filename TEXT NOT NULL CHECK (length(filename) BETWEEN 1 AND 255),
    content_type TEXT NOT NULL,
    size INTEGER NOT NULL CHECK (size >= 0),
    -- The Content-ID of an inline image.
    content_id TEXT,
    -- Sent as a download link instead of an attachment.
    as_link INTEGER NOT NULL DEFAULT 0 CHECK (as_link IN (0, 1)),
    -- The received attachment this one was forwarded from.
    source_attachment_id TEXT REFERENCES mail_attachments(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL
);

CREATE TABLE mail_outbound (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- The author. NULL once the member left: the message stays (a held one is cancelled at its
    -- release, as its draft went with the member; a released one is still delivered).
    membership_id TEXT REFERENCES memberships(id) ON DELETE SET NULL,
    mailbox_id TEXT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    -- NULL for a send without a draft (a vacation reply). Unique: a draft is sent once.
    draft_id TEXT UNIQUE REFERENCES mail_drafts(id) ON DELETE SET NULL,
    -- The sent message, once released.
    message_id TEXT REFERENCES mail_messages(id) ON DELETE SET NULL,
    route_id TEXT REFERENCES mail_send_routes(id) ON DELETE SET NULL,
    status TEXT NOT NULL CHECK (status IN ('held', 'cancelled', 'released', 'done')),
    release_at INTEGER NOT NULL,
    scheduled INTEGER NOT NULL DEFAULT 0 CHECK (scheduled IN (0, 1)),
    hold_reason TEXT,
    -- A vacation reply (no draft): the message answered, the address it goes from and to, the
    -- subject and the sanitized body (JSON), read at release.
    auto_reply TEXT CHECK (auto_reply IS NULL OR json_valid(auto_reply)),
    -- 1 for a vacation reply, kept after release: its bounces and complaints do not count toward
    -- the rates that pause the workspace, and do not move its thread back to the Inbox.
    automatic INTEGER NOT NULL DEFAULT 0 CHECK (automatic IN (0, 1)),
    -- The first failed release that the job retries (`release_failed`): the sweep gives up a day
    -- after it.
    release_failed_at INTEGER,
    -- The final status of each recipient (JSON), kept after the recipient rows are purged.
    delivery_summary TEXT CHECK (delivery_summary IS NULL OR json_valid(delivery_summary)),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_outbound_recipients (
    id TEXT PRIMARY KEY,
    outbound_id TEXT NOT NULL REFERENCES mail_outbound(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- The author, for the per-member limits. NULL once the member left.
    membership_id TEXT REFERENCES memberships(id) ON DELETE SET NULL,
    address TEXT NOT NULL CHECK (length(address) BETWEEN 3 AND 320),
    kind TEXT NOT NULL CHECK (kind IN ('to', 'cc', 'bcc')),
    status TEXT NOT NULL CHECK (status IN ('queued', 'sending', 'delivered', 'deferred', 'bounced',
        'suppressed', 'cancelled')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    -- Set while one worker sends to this recipient.
    attempt_id TEXT,
    next_attempt_at INTEGER,
    last_response TEXT,
    provider_message_id TEXT,
    -- The route of the last attempt by a route: a provider's events match it.
    route_id TEXT REFERENCES mail_send_routes(id) ON DELETE SET NULL,
    -- Why a bounced recipient bounced: `hard` (a 5xx refusal of the address), `rejected` (Orbit
    -- refused the message itself: too large for the route or the server, or the receiving domain
    -- or mailbox of this instance is unavailable), `gave_up` (still deferred after the last
    -- retry), `route` (gave up on route errors), `unreadable` (the sent message could not be
    -- read). Only `hard` counts toward the bounce rate and suppressions.
    bounce_kind TEXT CHECK (bounce_kind IS NULL OR bounce_kind IN ('hard', 'rejected', 'gave_up',
        'route', 'unreadable')),
    -- When the send counted against the limits.
    released_at INTEGER,
    -- When a user last retried it (**Retry**). A delivery status notification is then ignored: it
    -- may be about the send before the retry.
    retried_at INTEGER,
    -- When a provider reported a complaint about this recipient: counts toward the complaint rate.
    complained_at INTEGER,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_suppressions (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    -- Lower case.
    address TEXT NOT NULL CHECK (length(address) BETWEEN 3 AND 320),
    reason TEXT NOT NULL CHECK (reason IN ('hard_bounce', 'complaint', 'manual')),
    detail TEXT,
    recipient_id TEXT REFERENCES mail_outbound_recipients(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, address)
) WITHOUT ROWID;

CREATE TABLE mail_signatures (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    membership_id TEXT NOT NULL REFERENCES memberships(id) ON DELETE CASCADE,
    address_id TEXT NOT NULL REFERENCES mail_addresses(id) ON DELETE CASCADE,
    body_html TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (membership_id, address_id)
);

CREATE TABLE mail_snippets (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    membership_id TEXT NOT NULL REFERENCES memberships(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    body_html TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_member_settings (
    membership_id TEXT PRIMARY KEY REFERENCES memberships(id) ON DELETE CASCADE,
    undo_send_seconds INTEGER NOT NULL DEFAULT 10 CHECK (undo_send_seconds IN (0, 5, 10, 20, 30)),
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_vacations (
    mailbox_id TEXT PRIMARY KEY REFERENCES mailboxes(id) ON DELETE CASCADE,
    enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    starts_at INTEGER,
    ends_at INTEGER,
    subject TEXT NOT NULL DEFAULT '',
    body_html TEXT NOT NULL DEFAULT '',
    contacts_only INTEGER NOT NULL DEFAULT 0 CHECK (contacts_only IN (0, 1)),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_vacation_replies (
    mailbox_id TEXT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    sender TEXT NOT NULL CHECK (length(sender) BETWEEN 3 AND 320),
    replied_at INTEGER NOT NULL,
    PRIMARY KEY (mailbox_id, sender)
) WITHOUT ROWID;

CREATE TABLE mail_contacts (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    membership_id TEXT NOT NULL REFERENCES memberships(id) ON DELETE CASCADE,
    address TEXT NOT NULL CHECK (length(address) BETWEEN 3 AND 320),
    name TEXT,
    send_count INTEGER NOT NULL DEFAULT 0 CHECK (send_count >= 0),
    last_sent_at INTEGER,
    hidden INTEGER NOT NULL DEFAULT 0 CHECK (hidden IN (0, 1)),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (membership_id, address)
) WITHOUT ROWID;

CREATE TABLE mail_file_links (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    outbound_id TEXT NOT NULL REFERENCES mail_outbound(id) ON DELETE CASCADE,
    blob_id TEXT NOT NULL REFERENCES attachment_blobs(id) ON DELETE RESTRICT,
    filename TEXT NOT NULL CHECK (length(filename) BETWEEN 1 AND 255),
    size INTEGER NOT NULL CHECK (size >= 0),
    token_sha256 TEXT NOT NULL CHECK (length(token_sha256) = 64),
    expires_at INTEGER NOT NULL,
    revoked_at INTEGER,
    downloads INTEGER NOT NULL DEFAULT 0 CHECK (downloads >= 0),
    created_at INTEGER NOT NULL,
    UNIQUE (token_sha256)
);

CREATE TABLE fcm_devices (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    -- The FCM registration token. A phone has one: its row moves to whoever registers it last.
    token TEXT NOT NULL UNIQUE CHECK (length(token) BETWEEN 32 AND 1024),
    -- What the user sees in the list of devices, e.g. "Pixel 9 · Android 16".
    label TEXT NOT NULL CHECK (length(label) <= 120),
    created_at INTEGER NOT NULL
);

CREATE TABLE mail_certificate (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    -- The ACME account (instant-acme credentials JSON, sealed with the app key) and the directory it belongs to.
    account_directory TEXT,
    account_sealed BLOB,
    -- The active certificate chain (PEM) and its key (PEM, sealed with the app key). Times in Unix seconds, but
    -- `issued_at` in milliseconds.
    cert_pem TEXT,
    key_sealed BLOB,
    cert_hostname TEXT,
    not_before INTEGER,
    not_after INTEGER,
    issued_at INTEGER,
    method TEXT CHECK (method IN ('http', 'dns')),
    version INTEGER NOT NULL DEFAULT 0,
    -- The pending order: an HTTP-01 one while the CA validates, a DNS-01 one until the admin clicks Verify.
    order_method TEXT,
    order_url TEXT,
    order_hostname TEXT,
    http_token TEXT,
    http_key_authorization TEXT,
    dns_name TEXT,
    dns_value TEXT,
    order_started_at INTEGER,
    last_error TEXT,
    last_attempt_at INTEGER, dns_provider TEXT CHECK (dns_provider IS NULL OR dns_provider IN ('cloudflare')), dns_zone_id TEXT, dns_zone_name TEXT, dns_token_sealed BLOB, dns_record_id TEXT,
    CHECK ((account_directory IS NULL) = (account_sealed IS NULL)),
    CHECK (
        (cert_pem IS NULL AND key_sealed IS NULL AND cert_hostname IS NULL AND not_before IS NULL
            AND not_after IS NULL AND issued_at IS NULL AND method IS NULL)
        OR (cert_pem IS NOT NULL AND key_sealed IS NOT NULL AND cert_hostname IS NOT NULL
            AND not_before IS NOT NULL AND not_after IS NOT NULL AND issued_at IS NOT NULL
            AND method IS NOT NULL)
    ),
    CHECK (
        (order_method IS NULL AND order_url IS NULL AND order_hostname IS NULL AND order_started_at IS NULL
            AND http_token IS NULL AND http_key_authorization IS NULL AND dns_name IS NULL AND dns_value IS NULL)
        OR (COALESCE(order_method, '') = 'http' AND order_url IS NOT NULL AND order_hostname IS NOT NULL
            AND order_started_at IS NOT NULL AND http_token IS NOT NULL AND http_key_authorization IS NOT NULL
            AND dns_name IS NULL AND dns_value IS NULL)
        OR (COALESCE(order_method, '') = 'dns' AND order_url IS NOT NULL AND order_hostname IS NOT NULL
            AND order_started_at IS NOT NULL AND dns_name IS NOT NULL AND dns_value IS NOT NULL
            AND http_token IS NULL AND http_key_authorization IS NULL)
    )
);

CREATE TABLE sign_in_providers (
    provider TEXT PRIMARY KEY CHECK (provider IN ('google', 'github', 'oidc')),
    client_id TEXT NOT NULL CHECK (length(client_id) BETWEEN 1 AND 256),
    client_secret BLOB NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    issuer TEXT CHECK (length(issuer) BETWEEN 1 AND 255),
    display_name TEXT CHECK (length(display_name) BETWEEN 1 AND 200),
    CHECK ((provider = 'oidc') = (issuer IS NOT NULL AND display_name IS NOT NULL))
);

CREATE TABLE custom_pages (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    slug TEXT NOT NULL CHECK (length(slug) BETWEEN 1 AND 48),
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    icon TEXT,
    url TEXT NOT NULL CHECK (length(url) BETWEEN 9 AND 2048),
    admins_only INTEGER NOT NULL DEFAULT 0 CHECK (admins_only IN (0, 1)),
    version INTEGER NOT NULL DEFAULT 0 CHECK (version >= 0),
    created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_send_policies (
    workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    tier TEXT NOT NULL CHECK (tier IN ('new', 'standard', 'custom', 'unlimited')),
    custom_limits TEXT CHECK (custom_limits IS NULL OR json_valid(custom_limits)),
    -- Days a file link of an outgoing message stays valid.
    link_days INTEGER NOT NULL DEFAULT 30 CHECK (link_days BETWEEN 1 AND 365),
    first_release_at INTEGER,
    paused_at INTEGER,
    pause_reason TEXT,
    -- The first time sending was paused: a workspace that was ever paused is never promoted.
    first_paused_at INTEGER,
    resumed_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    -- The last resume: the rates that pause a workspace count only recipients released after it.
    resumed_at INTEGER,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE instance_alerts (
    kind TEXT PRIMARY KEY,
    message TEXT NOT NULL,
    link TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL,
    resolved_at BIGINT,
    emailed_at BIGINT
);

CREATE INDEX asana_imports_user ON asana_imports (user_id, workspace_id, created_at);

CREATE INDEX asana_imports_workspace ON asana_imports (workspace_id);

CREATE INDEX asana_imports_status ON asana_imports (status, updated_at);

CREATE INDEX asana_import_items_orbit ON asana_import_items (orbit_id);

CREATE INDEX linear_imports_user ON linear_imports (user_id, workspace_id, created_at);

CREATE INDEX linear_imports_workspace ON linear_imports (workspace_id);

CREATE INDEX linear_imports_status ON linear_imports (status, updated_at);

CREATE INDEX linear_import_items_orbit ON linear_import_items (orbit_id);

CREATE INDEX trello_imports_user ON trello_imports (user_id, workspace_id, created_at);

CREATE INDEX trello_imports_workspace ON trello_imports (workspace_id);

CREATE INDEX trello_imports_status ON trello_imports (status, updated_at);

CREATE INDEX trello_import_items_orbit ON trello_import_items (orbit_id);

CREATE INDEX obsidian_imports_user ON obsidian_imports (user_id, workspace_id, created_at);

CREATE INDEX obsidian_imports_workspace ON obsidian_imports (workspace_id);

CREATE INDEX obsidian_imports_status ON obsidian_imports (status, updated_at);

CREATE INDEX obsidian_imports_target_teamspace ON obsidian_imports (target_teamspace_id);

CREATE INDEX obsidian_imports_target_parent ON obsidian_imports (target_parent_page_id);

CREATE INDEX obsidian_import_items_page ON obsidian_import_items (page_id);

CREATE INDEX apns_devices_user ON apns_devices (user_id);

CREATE INDEX apns_devices_session ON apns_devices (session_id);

CREATE INDEX import_people_email ON import_people (workspace_id, email);

CREATE INDEX import_people_user ON import_people (user_id);

CREATE INDEX import_person_tasks_task ON import_person_tasks (task_id);

CREATE INDEX orbit_imports_user ON orbit_imports (user_id, workspace_id, created_at);

CREATE INDEX orbit_imports_workspace ON orbit_imports (workspace_id);

CREATE INDEX orbit_imports_status ON orbit_imports (status, updated_at);

CREATE INDEX mail_providers_workspace ON mail_providers (workspace_id);

CREATE INDEX mailboxes_workspace ON mailboxes (workspace_id);

CREATE INDEX mailboxes_owner ON mailboxes (owner_membership_id)
    WHERE owner_membership_id IS NOT NULL;

CREATE INDEX mail_domains_provider ON mail_domains (provider_id) WHERE provider_id IS NOT NULL;

CREATE UNIQUE INDEX mail_domains_name ON mail_domains (lower(name));

CREATE INDEX mail_domains_workspace ON mail_domains (workspace_id);

CREATE INDEX mail_domains_catch_all ON mail_domains (catch_all_mailbox_id)
    WHERE catch_all_mailbox_id IS NOT NULL;

CREATE INDEX mail_domains_due ON mail_domains (status, checked_at);

CREATE INDEX mail_addresses_mailbox ON mail_addresses (mailbox_id);

CREATE UNIQUE INDEX mail_addresses_primary ON mail_addresses (mailbox_id) WHERE kind = 'primary';

CREATE INDEX mailbox_members_membership ON mailbox_members (membership_id);

CREATE INDEX mail_receipts_status ON mail_receipts (workspace_id, status);

CREATE INDEX mail_receipts_blob ON mail_receipts (blob_id);

CREATE INDEX mail_receipt_recipients_address ON mail_receipt_recipients (address_id)
    WHERE address_id IS NOT NULL;

CREATE INDEX mail_messages_message_id ON mail_messages (workspace_id, message_id_header);

CREATE INDEX mail_threads_folder ON mail_threads (mailbox_id, folder, last_message_at);

CREATE INDEX mail_threads_workspace ON mail_threads (workspace_id);

CREATE INDEX mail_threads_trashed ON mail_threads (trashed_at) WHERE trashed_at IS NOT NULL;

CREATE INDEX mail_thread_messages_message ON mail_thread_messages (message_id);

CREATE INDEX mail_thread_user_state_membership ON mail_thread_user_state (membership_id);

CREATE UNIQUE INDEX mail_labels_name ON mail_labels (workspace_id, lower(name));

CREATE INDEX mail_thread_labels_label ON mail_thread_labels (label_id);

CREATE INDEX mail_rejected_deliveries_workspace ON mail_rejected_deliveries (workspace_id, received_at);

CREATE INDEX mail_rejected_deliveries_received ON mail_rejected_deliveries (received_at);

CREATE INDEX mail_send_routes_workspace ON mail_send_routes (workspace_id);

CREATE INDEX mail_send_routes_provider ON mail_send_routes (provider_id) WHERE provider_id IS NOT NULL;

CREATE INDEX mail_domains_send_route ON mail_domains (send_route_id) WHERE send_route_id IS NOT NULL;

CREATE INDEX mail_drafts_member ON mail_drafts (membership_id, updated_at);

CREATE INDEX mail_drafts_mailbox ON mail_drafts (mailbox_id);

CREATE INDEX mail_drafts_workspace ON mail_drafts (workspace_id);

CREATE INDEX mail_draft_files_draft ON mail_draft_files (draft_id);

CREATE INDEX mail_draft_files_blob ON mail_draft_files (blob_id);

CREATE INDEX mail_draft_files_workspace ON mail_draft_files (workspace_id);

CREATE INDEX mail_outbound_due ON mail_outbound (status, release_at);

CREATE INDEX mail_outbound_workspace ON mail_outbound (workspace_id);

CREATE INDEX mail_outbound_membership ON mail_outbound (membership_id);

CREATE INDEX mail_outbound_mailbox ON mail_outbound (mailbox_id);

CREATE INDEX mail_outbound_message ON mail_outbound (message_id) WHERE message_id IS NOT NULL;

CREATE INDEX mail_outbound_route ON mail_outbound (route_id) WHERE route_id IS NOT NULL;

CREATE INDEX mail_outbound_recipients_outbound ON mail_outbound_recipients (outbound_id);

CREATE INDEX mail_outbound_recipients_due ON mail_outbound_recipients (status, next_attempt_at);

CREATE INDEX mail_outbound_recipients_workspace_limit ON mail_outbound_recipients (workspace_id, released_at);

CREATE INDEX mail_outbound_recipients_member_limit ON mail_outbound_recipients (membership_id, released_at);

CREATE INDEX mail_outbound_recipients_provider ON mail_outbound_recipients (provider_message_id)
    WHERE provider_message_id IS NOT NULL;

CREATE INDEX mail_outbound_recipients_route ON mail_outbound_recipients (route_id)
    WHERE route_id IS NOT NULL;

CREATE INDEX mail_signatures_address ON mail_signatures (address_id);

CREATE INDEX mail_signatures_workspace ON mail_signatures (workspace_id);

CREATE INDEX mail_snippets_member ON mail_snippets (membership_id);

CREATE INDEX mail_snippets_workspace ON mail_snippets (workspace_id);

CREATE INDEX mail_vacation_replies_replied ON mail_vacation_replies (replied_at);

CREATE INDEX mail_contacts_workspace ON mail_contacts (workspace_id);

CREATE INDEX mail_file_links_outbound ON mail_file_links (outbound_id);

CREATE INDEX mail_file_links_blob ON mail_file_links (blob_id);

CREATE INDEX mail_file_links_workspace ON mail_file_links (workspace_id);

CREATE INDEX mail_file_links_expires ON mail_file_links (expires_at);

CREATE INDEX mail_threads_sent ON mail_threads (mailbox_id, last_sent_at);

CREATE INDEX mail_messages_message_id_header ON mail_messages (message_id_header)
    WHERE message_id_header IS NOT NULL;

CREATE INDEX fcm_devices_user ON fcm_devices (user_id);

CREATE INDEX fcm_devices_session ON fcm_devices (session_id);

CREATE UNIQUE INDEX custom_pages_workspace_slug ON custom_pages (workspace_id, slug);

CREATE TRIGGER obsidian_imports_target_scope_insert
BEFORE INSERT ON obsidian_imports
WHEN (NEW.target_teamspace_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM teamspaces
    WHERE teamspaces.id = NEW.target_teamspace_id AND teamspaces.workspace_id = NEW.workspace_id
)) OR (NEW.target_parent_page_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM pages
    WHERE pages.id = NEW.target_parent_page_id AND pages.workspace_id = NEW.workspace_id
))
BEGIN
    SELECT RAISE(ABORT, 'obsidian import target scope mismatch');
END;

CREATE TRIGGER obsidian_imports_target_scope_update
BEFORE UPDATE OF workspace_id, target_teamspace_id, target_parent_page_id ON obsidian_imports
WHEN NEW.workspace_id <> OLD.workspace_id
    OR (NEW.target_teamspace_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM teamspaces
        WHERE teamspaces.id = NEW.target_teamspace_id AND teamspaces.workspace_id = NEW.workspace_id
    ))
    OR (NEW.target_parent_page_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM pages
        WHERE pages.id = NEW.target_parent_page_id AND pages.workspace_id = NEW.workspace_id
    ))
BEGIN
    SELECT RAISE(ABORT, 'obsidian import target scope mismatch');
END;

CREATE TRIGGER mail_domains_provider_scope_insert
BEFORE INSERT ON mail_domains
WHEN NEW.provider_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM mail_providers
    WHERE id = NEW.provider_id AND (workspace_id IS NULL OR workspace_id = NEW.workspace_id))
BEGIN SELECT RAISE(ABORT, 'mail domain must use a provider of its workspace'); END;

CREATE TRIGGER mail_domains_provider_scope_update
BEFORE UPDATE OF provider_id, workspace_id ON mail_domains
WHEN NEW.provider_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM mail_providers
    WHERE id = NEW.provider_id AND (workspace_id IS NULL OR workspace_id = NEW.workspace_id))
BEGIN SELECT RAISE(ABORT, 'mail domain must use a provider of its workspace'); END;

CREATE TRIGGER mail_addresses_scope_insert
BEFORE INSERT ON mail_addresses
WHEN NOT EXISTS (
    SELECT 1 FROM mail_domains
    JOIN mailboxes ON mailboxes.workspace_id = mail_domains.workspace_id
    WHERE mail_domains.id = NEW.domain_id AND mailboxes.id = NEW.mailbox_id
)
BEGIN
    SELECT RAISE(ABORT, 'mail address must join a domain and a mailbox of one workspace');
END;

CREATE TRIGGER mailbox_members_scope_insert
BEFORE INSERT ON mailbox_members
WHEN NOT EXISTS (
    SELECT 1 FROM mailboxes
    JOIN memberships ON memberships.workspace_id = mailboxes.workspace_id
    WHERE mailboxes.id = NEW.mailbox_id AND memberships.id = NEW.membership_id
)
BEGIN
    SELECT RAISE(ABORT, 'mailbox member must belong to the mailbox''s workspace');
END;

CREATE TRIGGER mail_receipts_scope_insert
BEFORE INSERT ON mail_receipts
WHEN NOT EXISTS (
    SELECT 1 FROM attachment_blobs
    WHERE attachment_blobs.id = NEW.blob_id AND attachment_blobs.workspace_id = NEW.workspace_id
)
BEGIN
    SELECT RAISE(ABORT, 'mail receipt scope mismatch');
END;

CREATE TRIGGER mail_receipts_scope_immutable
BEFORE UPDATE OF workspace_id, blob_id ON mail_receipts
WHEN NEW.workspace_id <> OLD.workspace_id OR NEW.blob_id <> OLD.blob_id
BEGIN
    SELECT RAISE(ABORT, 'mail receipt scope is immutable');
END;

CREATE TRIGGER mail_receipts_quarantine_blob
AFTER DELETE ON mail_receipts
BEGIN
    UPDATE attachment_blobs
    SET quarantine_until = MAX(
        quarantine_until,
        CAST(strftime('%s', 'now') AS INTEGER) * 1000 + 86400000
    )
    WHERE id = OLD.blob_id;
END;

CREATE TRIGGER mail_search_delete
AFTER DELETE ON mail_threads
BEGIN
    DELETE FROM mail_search WHERE rowid = OLD.row_id;
END;

CREATE TRIGGER mail_domains_send_route_scope_insert
BEFORE INSERT ON mail_domains
WHEN NEW.send_route_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM mail_send_routes
    WHERE id = NEW.send_route_id AND (workspace_id IS NULL OR workspace_id = NEW.workspace_id))
BEGIN SELECT RAISE(ABORT, 'mail domain must use a send route of its workspace'); END;

CREATE TRIGGER mail_domains_send_route_scope_update
BEFORE UPDATE OF send_route_id, workspace_id ON mail_domains
WHEN NEW.send_route_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM mail_send_routes
    WHERE id = NEW.send_route_id AND (workspace_id IS NULL OR workspace_id = NEW.workspace_id))
BEGIN SELECT RAISE(ABORT, 'mail domain must use a send route of its workspace'); END;

-- The one certificate row of the mail server (upstream 20261120150721_mail_certificate).
INSERT INTO mail_certificate (id) VALUES (1);
