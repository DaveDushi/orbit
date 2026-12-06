-- Postgres: the same change as apps/server/migrations/20261206185311_go_bridge_upstream_tables.sql
--
-- Upstream's final Postgres schema of the same 56 tables at upstream commit 2de83b163: the 10 trigger functions
-- (pg_get_functiondef), then pg_dump --schema-only of the tables (constraints, identity, indexes, triggers), without
-- the "public." prefix, then the one seed row (mail_certificate). Do not edit it by hand.

CREATE FUNCTION mail_addresses_scope_insert_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM mail_domains
        JOIN mailboxes ON mailboxes.workspace_id = mail_domains.workspace_id
        WHERE mail_domains.id = NEW.domain_id AND mailboxes.id = NEW.mailbox_id
    )
    THEN
        RAISE EXCEPTION 'mail address must join a domain and a mailbox of one workspace';
    END IF;
    RETURN NEW;
END;
$function$
;

CREATE FUNCTION mail_domains_provider_scope_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    IF NEW.provider_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM mail_providers
        WHERE id = NEW.provider_id AND (workspace_id IS NULL OR workspace_id = NEW.workspace_id)
    )
    THEN
        RAISE EXCEPTION 'mail domain must use a provider of its workspace';
    END IF;
    RETURN NEW;
END;
$function$
;

CREATE FUNCTION mail_domains_send_route_scope_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    IF NEW.send_route_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM mail_send_routes
        WHERE id = NEW.send_route_id AND (workspace_id IS NULL OR workspace_id = NEW.workspace_id)
    )
    THEN
        RAISE EXCEPTION 'mail domain must use a send route of its workspace';
    END IF;
    RETURN NEW;
END;
$function$
;

CREATE FUNCTION mail_receipts_quarantine_blob_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    UPDATE attachment_blobs
    SET quarantine_until = GREATEST(
        quarantine_until,
        floor(EXTRACT(EPOCH FROM clock_timestamp()))::BIGINT * 1000 + 86400000
    )
    WHERE id = OLD.blob_id;
    RETURN NULL;
END;
$function$
;

CREATE FUNCTION mail_receipts_scope_immutable_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    RAISE EXCEPTION 'mail receipt scope is immutable';
END;
$function$
;

CREATE FUNCTION mail_receipts_scope_insert_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM attachment_blobs
        WHERE attachment_blobs.id = NEW.blob_id AND attachment_blobs.workspace_id = NEW.workspace_id
    )
    THEN
        RAISE EXCEPTION 'mail receipt scope mismatch';
    END IF;
    RETURN NEW;
END;
$function$
;

CREATE FUNCTION mail_search_delete_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    DELETE FROM mail_search WHERE rowid = OLD.row_id;
    RETURN NULL;
END;
$function$
;

CREATE FUNCTION mailbox_members_scope_insert_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM mailboxes
        JOIN memberships ON memberships.workspace_id = mailboxes.workspace_id
        WHERE mailboxes.id = NEW.mailbox_id AND memberships.id = NEW.membership_id
    )
    THEN
        RAISE EXCEPTION 'mailbox member must belong to the mailbox''s workspace';
    END IF;
    RETURN NEW;
END;
$function$
;

CREATE FUNCTION obsidian_imports_target_scope_insert_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    IF (NEW.target_teamspace_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM teamspaces
        WHERE teamspaces.id = NEW.target_teamspace_id AND teamspaces.workspace_id = NEW.workspace_id
    )) OR (NEW.target_parent_page_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM pages
        WHERE pages.id = NEW.target_parent_page_id AND pages.workspace_id = NEW.workspace_id
    ))
    THEN
        RAISE EXCEPTION 'obsidian import target scope mismatch';
    END IF;
    RETURN NEW;
END;
$function$
;

CREATE FUNCTION obsidian_imports_target_scope_update_fn()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    IF NEW.workspace_id <> OLD.workspace_id
        OR (NEW.target_teamspace_id IS NOT NULL AND NOT EXISTS (
            SELECT 1 FROM teamspaces
            WHERE teamspaces.id = NEW.target_teamspace_id AND teamspaces.workspace_id = NEW.workspace_id
        ))
        OR (NEW.target_parent_page_id IS NOT NULL AND NOT EXISTS (
            SELECT 1 FROM pages
            WHERE pages.id = NEW.target_parent_page_id AND pages.workspace_id = NEW.workspace_id
        ))
    THEN
        RAISE EXCEPTION 'obsidian import target scope mismatch';
    END IF;
    RETURN NEW;
END;
$function$
;

CREATE TABLE apns_devices (
    id text NOT NULL,
    user_id text NOT NULL,
    session_id text NOT NULL,
    token text NOT NULL,
    environment text NOT NULL,
    label text NOT NULL,
    created_at bigint NOT NULL,
    CONSTRAINT apns_devices_environment_check CHECK ((environment = ANY (ARRAY['production'::text, 'sandbox'::text]))),
    CONSTRAINT apns_devices_label_check CHECK ((length(label) <= 120)),
    CONSTRAINT apns_devices_token_check CHECK (((length(token) >= 16) AND (length(token) <= 200)))
);

CREATE TABLE asana_import_items (
    import_id text NOT NULL,
    kind text NOT NULL,
    asana_gid text NOT NULL,
    project_gid text NOT NULL,
    parent_gid text,
    "position" bigint NOT NULL,
    title text DEFAULT ''::text NOT NULL,
    data_json text,
    orbit_id text,
    state text DEFAULT 'pending'::text NOT NULL,
    error text,
    CONSTRAINT asana_import_items_kind_check CHECK ((kind = ANY (ARRAY['project'::text, 'task'::text]))),
    CONSTRAINT asana_import_items_position_check CHECK (("position" >= 0)),
    CONSTRAINT asana_import_items_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'created'::text, 'filled'::text, 'failed'::text])))
);

CREATE TABLE asana_imports (
    id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    status text NOT NULL,
    token_ciphertext bytea,
    asana_user_name text,
    tree_json text,
    selection_json text,
    total bigint DEFAULT 0 NOT NULL,
    done bigint DEFAULT 0 NOT NULL,
    failed bigint DEFAULT 0 NOT NULL,
    report_json text,
    error text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    started_at bigint,
    CONSTRAINT asana_imports_check CHECK (((token_ciphertext IS NULL) OR (status = ANY (ARRAY['scanning'::text, 'ready'::text, 'queued'::text, 'importing'::text])))),
    CONSTRAINT asana_imports_done_check CHECK ((done >= 0)),
    CONSTRAINT asana_imports_failed_check CHECK ((failed >= 0)),
    CONSTRAINT asana_imports_status_check CHECK ((status = ANY (ARRAY['scanning'::text, 'ready'::text, 'queued'::text, 'importing'::text, 'completed'::text, 'failed'::text, 'cancelled'::text, 'expired'::text]))),
    CONSTRAINT asana_imports_total_check CHECK ((total >= 0))
);

CREATE TABLE custom_pages (
    id text NOT NULL,
    workspace_id text NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    icon text,
    url text NOT NULL,
    admins_only bigint DEFAULT 0 NOT NULL,
    version bigint DEFAULT 0 NOT NULL,
    created_by text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT custom_pages_admins_only_check CHECK ((admins_only = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT custom_pages_name_check CHECK (((length(name) >= 1) AND (length(name) <= 60))),
    CONSTRAINT custom_pages_slug_check CHECK (((length(slug) >= 1) AND (length(slug) <= 48))),
    CONSTRAINT custom_pages_url_check CHECK (((length(url) >= 9) AND (length(url) <= 2048))),
    CONSTRAINT custom_pages_version_check CHECK ((version >= 0))
);

CREATE TABLE fcm_devices (
    id text NOT NULL,
    user_id text NOT NULL,
    session_id text NOT NULL,
    token text NOT NULL,
    label text NOT NULL,
    created_at bigint NOT NULL,
    CONSTRAINT fcm_devices_label_check CHECK ((length(label) <= 120)),
    CONSTRAINT fcm_devices_token_check CHECK (((length(token) >= 32) AND (length(token) <= 1024)))
);

CREATE TABLE import_people (
    id text NOT NULL,
    workspace_id text NOT NULL,
    source text NOT NULL,
    name text NOT NULL,
    name_key text NOT NULL,
    email text,
    user_id text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    assigning bigint DEFAULT 0 NOT NULL,
    CONSTRAINT import_people_assigning_check CHECK ((assigning = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT import_people_source_check CHECK ((source = ANY (ARRAY['asana'::text, 'linear'::text, 'trello'::text])))
);

CREATE TABLE import_people_backfill (
    import_id text NOT NULL,
    source text NOT NULL,
    CONSTRAINT import_people_backfill_source_check CHECK ((source = ANY (ARRAY['asana'::text, 'linear'::text, 'trello'::text])))
);

CREATE TABLE import_person_tasks (
    person_id text NOT NULL,
    task_id text NOT NULL
);

CREATE TABLE instance_alerts (
    kind text NOT NULL,
    message text NOT NULL,
    link text NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    resolved_at bigint,
    emailed_at bigint
);

CREATE TABLE linear_import_items (
    import_id text NOT NULL,
    kind text NOT NULL,
    linear_id text NOT NULL,
    team_id text NOT NULL,
    parent_id text,
    "position" bigint NOT NULL,
    title text DEFAULT ''::text NOT NULL,
    data_json text,
    orbit_id text,
    state text DEFAULT 'pending'::text NOT NULL,
    error text,
    CONSTRAINT linear_import_items_kind_check CHECK ((kind = ANY (ARRAY['team'::text, 'issue'::text, 'relation'::text]))),
    CONSTRAINT linear_import_items_position_check CHECK (("position" >= 0)),
    CONSTRAINT linear_import_items_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'created'::text, 'filled'::text, 'failed'::text])))
);

CREATE TABLE linear_imports (
    id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    status text NOT NULL,
    token_ciphertext bytea,
    linear_user_name text,
    tree_json text,
    selection_json text,
    total bigint DEFAULT 0 NOT NULL,
    done bigint DEFAULT 0 NOT NULL,
    failed bigint DEFAULT 0 NOT NULL,
    report_json text,
    error text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    stage text,
    expected bigint DEFAULT 0 NOT NULL,
    reading bigint DEFAULT 0 NOT NULL,
    waiting_until bigint,
    started_at bigint,
    CONSTRAINT linear_imports_check CHECK (((token_ciphertext IS NULL) OR (status = ANY (ARRAY['scanning'::text, 'ready'::text, 'queued'::text, 'importing'::text])))),
    CONSTRAINT linear_imports_done_check CHECK ((done >= 0)),
    CONSTRAINT linear_imports_expected_check CHECK ((expected >= 0)),
    CONSTRAINT linear_imports_failed_check CHECK ((failed >= 0)),
    CONSTRAINT linear_imports_reading_check CHECK ((reading >= 0)),
    CONSTRAINT linear_imports_stage_check CHECK ((stage = ANY (ARRAY['reading'::text, 'creating'::text, 'details'::text, 'linking'::text]))),
    CONSTRAINT linear_imports_status_check CHECK ((status = ANY (ARRAY['scanning'::text, 'ready'::text, 'queued'::text, 'importing'::text, 'completed'::text, 'failed'::text, 'cancelled'::text, 'expired'::text]))),
    CONSTRAINT linear_imports_total_check CHECK ((total >= 0))
);

CREATE TABLE mail_addresses (
    id text NOT NULL,
    domain_id text NOT NULL,
    mailbox_id text NOT NULL,
    local_part text NOT NULL,
    kind text NOT NULL,
    created_at bigint NOT NULL,
    sender_name text,
    CONSTRAINT mail_addresses_kind_check CHECK ((kind = ANY (ARRAY['primary'::text, 'alias'::text]))),
    CONSTRAINT mail_addresses_local_part_check CHECK (((length(local_part) >= 1) AND (length(local_part) <= 64)))
);

CREATE TABLE mail_attachments (
    id text NOT NULL,
    message_id text NOT NULL,
    filename text,
    declared_type text NOT NULL,
    sniffed_type text NOT NULL,
    size bigint NOT NULL,
    part_id bigint NOT NULL,
    content_id text,
    disposition text NOT NULL,
    CONSTRAINT mail_attachments_disposition_check CHECK ((disposition = ANY (ARRAY['attachment'::text, 'inline'::text]))),
    CONSTRAINT mail_attachments_part_id_check CHECK ((part_id >= 0)),
    CONSTRAINT mail_attachments_size_check CHECK ((size >= 0))
);

CREATE TABLE mail_certificate (
    id bigint NOT NULL,
    account_directory text,
    account_sealed bytea,
    cert_pem text,
    key_sealed bytea,
    cert_hostname text,
    not_before bigint,
    not_after bigint,
    issued_at bigint,
    method text,
    version bigint DEFAULT 0 NOT NULL,
    order_method text,
    order_url text,
    order_hostname text,
    http_token text,
    http_key_authorization text,
    dns_name text,
    dns_value text,
    order_started_at bigint,
    last_error text,
    last_attempt_at bigint,
    dns_provider text,
    dns_zone_id text,
    dns_zone_name text,
    dns_token_sealed bytea,
    dns_record_id text,
    CONSTRAINT mail_certificate_check CHECK (((account_directory IS NULL) = (account_sealed IS NULL))),
    CONSTRAINT mail_certificate_check1 CHECK ((((cert_pem IS NULL) AND (key_sealed IS NULL) AND (cert_hostname IS NULL) AND (not_before IS NULL) AND (not_after IS NULL) AND (issued_at IS NULL) AND (method IS NULL)) OR ((cert_pem IS NOT NULL) AND (key_sealed IS NOT NULL) AND (cert_hostname IS NOT NULL) AND (not_before IS NOT NULL) AND (not_after IS NOT NULL) AND (issued_at IS NOT NULL) AND (method IS NOT NULL)))),
    CONSTRAINT mail_certificate_check2 CHECK ((((order_method IS NULL) AND (order_url IS NULL) AND (order_hostname IS NULL) AND (order_started_at IS NULL) AND (http_token IS NULL) AND (http_key_authorization IS NULL) AND (dns_name IS NULL) AND (dns_value IS NULL)) OR ((COALESCE(order_method, ''::text) = 'http'::text) AND (order_url IS NOT NULL) AND (order_hostname IS NOT NULL) AND (order_started_at IS NOT NULL) AND (http_token IS NOT NULL) AND (http_key_authorization IS NOT NULL) AND (dns_name IS NULL) AND (dns_value IS NULL)) OR ((COALESCE(order_method, ''::text) = 'dns'::text) AND (order_url IS NOT NULL) AND (order_hostname IS NOT NULL) AND (order_started_at IS NOT NULL) AND (dns_name IS NOT NULL) AND (dns_value IS NOT NULL) AND (http_token IS NULL) AND (http_key_authorization IS NULL)))),
    CONSTRAINT mail_certificate_dns_provider_check CHECK (((dns_provider IS NULL) OR (dns_provider = 'cloudflare'::text))),
    CONSTRAINT mail_certificate_id_check CHECK ((id = 1)),
    CONSTRAINT mail_certificate_method_check CHECK ((method = ANY (ARRAY['http'::text, 'dns'::text])))
);

CREATE TABLE mail_contacts (
    workspace_id text NOT NULL,
    membership_id text NOT NULL,
    address text NOT NULL,
    name text,
    send_count bigint DEFAULT 0 NOT NULL,
    last_sent_at bigint,
    hidden bigint DEFAULT 0 NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_contacts_address_check CHECK (((length(address) >= 3) AND (length(address) <= 320))),
    CONSTRAINT mail_contacts_hidden_check CHECK ((hidden = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT mail_contacts_send_count_check CHECK ((send_count >= 0))
);

CREATE TABLE mail_dkim_keys (
    id text NOT NULL,
    domain_id text NOT NULL,
    selector text NOT NULL,
    public_key text NOT NULL,
    private_sealed bytea NOT NULL,
    status text NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_dkim_keys_selector_check CHECK (((length(selector) >= 1) AND (length(selector) <= 63))),
    CONSTRAINT mail_dkim_keys_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'active'::text, 'retiring'::text, 'retired'::text])))
);

CREATE TABLE mail_domains (
    id text NOT NULL,
    workspace_id text NOT NULL,
    name text NOT NULL,
    status text NOT NULL,
    verify_token text NOT NULL,
    verified_at bigint,
    last_verified_at bigint,
    suspended_at bigint,
    catch_all_mailbox_id text,
    dns_report text,
    checked_at bigint,
    provider_id text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    send_route_id text,
    CONSTRAINT mail_domains_dns_report_check CHECK (((dns_report IS NULL) OR orbit_json_valid(dns_report))),
    CONSTRAINT mail_domains_name_check CHECK (((length(name) >= 1) AND (length(name) <= 253))),
    CONSTRAINT mail_domains_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'verified'::text, 'suspended'::text, 'disabled'::text])))
);

CREATE TABLE mail_draft_files (
    id text NOT NULL,
    draft_id text NOT NULL,
    workspace_id text NOT NULL,
    blob_id text NOT NULL,
    filename text NOT NULL,
    content_type text NOT NULL,
    size bigint NOT NULL,
    content_id text,
    as_link bigint DEFAULT 0 NOT NULL,
    source_attachment_id text,
    created_at bigint NOT NULL,
    CONSTRAINT mail_draft_files_as_link_check CHECK ((as_link = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT mail_draft_files_filename_check CHECK (((length(filename) >= 1) AND (length(filename) <= 255))),
    CONSTRAINT mail_draft_files_size_check CHECK ((size >= 0))
);

CREATE TABLE mail_drafts (
    id text NOT NULL,
    workspace_id text NOT NULL,
    membership_id text NOT NULL,
    mailbox_id text NOT NULL,
    from_address_id text NOT NULL,
    thread_id text,
    parent_message_id text,
    mode text NOT NULL,
    to_addrs text DEFAULT '[]'::text NOT NULL,
    cc_addrs text DEFAULT '[]'::text NOT NULL,
    bcc_addrs text DEFAULT '[]'::text NOT NULL,
    subject text DEFAULT ''::text NOT NULL,
    body_html text DEFAULT ''::text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_drafts_bcc_addrs_check CHECK (orbit_json_valid(bcc_addrs)),
    CONSTRAINT mail_drafts_cc_addrs_check CHECK (orbit_json_valid(cc_addrs)),
    CONSTRAINT mail_drafts_mode_check CHECK ((mode = ANY (ARRAY['new'::text, 'reply'::text, 'reply_all'::text, 'forward'::text, 'forward_attached'::text]))),
    CONSTRAINT mail_drafts_to_addrs_check CHECK (orbit_json_valid(to_addrs)),
    CONSTRAINT mail_drafts_version_check CHECK ((version >= 1))
);

CREATE TABLE mail_file_links (
    id text NOT NULL,
    workspace_id text NOT NULL,
    outbound_id text NOT NULL,
    blob_id text NOT NULL,
    filename text NOT NULL,
    size bigint NOT NULL,
    token_sha256 text NOT NULL,
    expires_at bigint NOT NULL,
    revoked_at bigint,
    downloads bigint DEFAULT 0 NOT NULL,
    created_at bigint NOT NULL,
    CONSTRAINT mail_file_links_downloads_check CHECK ((downloads >= 0)),
    CONSTRAINT mail_file_links_filename_check CHECK (((length(filename) >= 1) AND (length(filename) <= 255))),
    CONSTRAINT mail_file_links_size_check CHECK ((size >= 0)),
    CONSTRAINT mail_file_links_token_sha256_check CHECK ((length(token_sha256) = 64))
);

CREATE TABLE mail_health_tests (
    id text NOT NULL,
    domain_id text NOT NULL,
    address_local text NOT NULL,
    expires_at bigint NOT NULL,
    result text,
    received_at bigint,
    created_at bigint NOT NULL,
    CONSTRAINT mail_health_tests_address_local_check CHECK (((length(address_local) >= 1) AND (length(address_local) <= 64))),
    CONSTRAINT mail_health_tests_result_check CHECK (((result IS NULL) OR orbit_json_valid(result)))
);

CREATE TABLE mail_keys (
    workspace_id text NOT NULL,
    version bigint NOT NULL,
    key_sealed bytea NOT NULL,
    created_at bigint NOT NULL,
    CONSTRAINT mail_keys_version_check CHECK ((version >= 1))
);

CREATE TABLE mail_labels (
    id text NOT NULL,
    workspace_id text NOT NULL,
    name text NOT NULL,
    color text NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_labels_name_check CHECK (((length(name) >= 1) AND (length(name) <= 80)))
);

CREATE TABLE mail_member_settings (
    membership_id text NOT NULL,
    undo_send_seconds bigint DEFAULT 10 NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_member_settings_undo_send_seconds_check CHECK ((undo_send_seconds = ANY (ARRAY[(0)::bigint, (5)::bigint, (10)::bigint, (20)::bigint, (30)::bigint])))
);

CREATE TABLE mail_messages (
    id text NOT NULL,
    workspace_id text NOT NULL,
    receipt_id text NOT NULL,
    raw_sha256 text NOT NULL,
    message_id_header text,
    in_reply_to text,
    reference_ids text DEFAULT '[]'::text NOT NULL,
    from_name text,
    from_addr text,
    sender text,
    reply_to text DEFAULT '[]'::text NOT NULL,
    to_addrs text DEFAULT '[]'::text NOT NULL,
    cc_addrs text DEFAULT '[]'::text NOT NULL,
    subject text DEFAULT ''::text NOT NULL,
    sent_at bigint,
    received_at bigint NOT NULL,
    snippet text DEFAULT ''::text NOT NULL,
    body_text text DEFAULT ''::text NOT NULL,
    has_attachments bigint DEFAULT 0 NOT NULL,
    size bigint NOT NULL,
    html_part bigint,
    warning text,
    created_at bigint NOT NULL,
    CONSTRAINT mail_messages_cc_addrs_check CHECK (orbit_json_valid(cc_addrs)),
    CONSTRAINT mail_messages_has_attachments_check CHECK ((has_attachments = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT mail_messages_html_part_check CHECK (((html_part IS NULL) OR (html_part >= 0))),
    CONSTRAINT mail_messages_raw_sha256_check CHECK ((length(raw_sha256) = 64)),
    CONSTRAINT mail_messages_reference_ids_check CHECK (orbit_json_valid(reference_ids)),
    CONSTRAINT mail_messages_reply_to_check CHECK (orbit_json_valid(reply_to)),
    CONSTRAINT mail_messages_size_check CHECK ((size >= 0)),
    CONSTRAINT mail_messages_to_addrs_check CHECK (orbit_json_valid(to_addrs))
);

CREATE TABLE mail_outbound (
    id text NOT NULL,
    workspace_id text NOT NULL,
    membership_id text,
    mailbox_id text NOT NULL,
    draft_id text,
    message_id text,
    route_id text,
    status text NOT NULL,
    release_at bigint NOT NULL,
    scheduled bigint DEFAULT 0 NOT NULL,
    hold_reason text,
    auto_reply text,
    automatic bigint DEFAULT 0 NOT NULL,
    release_failed_at bigint,
    delivery_summary text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_outbound_auto_reply_check CHECK (((auto_reply IS NULL) OR orbit_json_valid(auto_reply))),
    CONSTRAINT mail_outbound_automatic_check CHECK ((automatic = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT mail_outbound_delivery_summary_check CHECK (((delivery_summary IS NULL) OR orbit_json_valid(delivery_summary))),
    CONSTRAINT mail_outbound_scheduled_check CHECK ((scheduled = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT mail_outbound_status_check CHECK ((status = ANY (ARRAY['held'::text, 'cancelled'::text, 'released'::text, 'done'::text])))
);

CREATE TABLE mail_outbound_recipients (
    id text NOT NULL,
    outbound_id text NOT NULL,
    workspace_id text NOT NULL,
    membership_id text,
    address text NOT NULL,
    kind text NOT NULL,
    status text NOT NULL,
    attempts bigint DEFAULT 0 NOT NULL,
    attempt_id text,
    next_attempt_at bigint,
    last_response text,
    provider_message_id text,
    route_id text,
    bounce_kind text,
    released_at bigint,
    retried_at bigint,
    complained_at bigint,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_outbound_recipients_address_check CHECK (((length(address) >= 3) AND (length(address) <= 320))),
    CONSTRAINT mail_outbound_recipients_attempts_check CHECK ((attempts >= 0)),
    CONSTRAINT mail_outbound_recipients_bounce_kind_check CHECK (((bounce_kind IS NULL) OR (bounce_kind = ANY (ARRAY['hard'::text, 'rejected'::text, 'gave_up'::text, 'route'::text, 'unreadable'::text])))),
    CONSTRAINT mail_outbound_recipients_kind_check CHECK ((kind = ANY (ARRAY['to'::text, 'cc'::text, 'bcc'::text]))),
    CONSTRAINT mail_outbound_recipients_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'sending'::text, 'delivered'::text, 'deferred'::text, 'bounced'::text, 'suppressed'::text, 'cancelled'::text])))
);

CREATE TABLE mail_providers (
    id text NOT NULL,
    workspace_id text,
    kind text NOT NULL,
    name text NOT NULL,
    secrets bytea NOT NULL,
    settings text NOT NULL,
    last_received_at bigint,
    last_error text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_providers_kind_check CHECK ((kind = ANY (ARRAY['postshiba'::text, 'cloudflare'::text, 'postmark'::text, 'mailgun'::text, 'resend'::text, 'ses'::text]))),
    CONSTRAINT mail_providers_name_check CHECK (((length(name) >= 1) AND (length(name) <= 80))),
    CONSTRAINT mail_providers_settings_check CHECK (orbit_json_valid(settings))
);

CREATE TABLE mail_receipt_recipients (
    receipt_id text NOT NULL,
    address_id text,
    rcpt text NOT NULL,
    CONSTRAINT mail_receipt_recipients_rcpt_check CHECK (((length(rcpt) >= 3) AND (length(rcpt) <= 320)))
);

CREATE TABLE mail_receipts (
    id text NOT NULL,
    workspace_id text NOT NULL,
    source text NOT NULL,
    blob_id text NOT NULL,
    key_version bigint NOT NULL,
    raw_sha256 text NOT NULL,
    size bigint NOT NULL,
    mail_from text,
    peer_ip text NOT NULL,
    helo text NOT NULL,
    tls text,
    auth text NOT NULL,
    status text NOT NULL,
    attempts bigint DEFAULT 0 NOT NULL,
    error text,
    received_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_receipts_attempts_check CHECK ((attempts >= 0)),
    CONSTRAINT mail_receipts_auth_check CHECK (orbit_json_valid(auth)),
    CONSTRAINT mail_receipts_key_version_check CHECK ((key_version >= 1)),
    CONSTRAINT mail_receipts_raw_sha256_check CHECK ((length(raw_sha256) = 64)),
    CONSTRAINT mail_receipts_size_check CHECK ((size >= 0)),
    CONSTRAINT mail_receipts_source_check CHECK (((length(source) >= 1) AND (length(source) <= 32))),
    CONSTRAINT mail_receipts_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'ingested'::text, 'failed'::text]))),
    CONSTRAINT mail_receipts_tls_check CHECK (((tls IS NULL) OR orbit_json_valid(tls)))
);

CREATE TABLE mail_rejected_deliveries (
    id text NOT NULL,
    workspace_id text,
    provider_id text NOT NULL,
    mail_from text,
    recipient text NOT NULL,
    reason text NOT NULL,
    received_at bigint NOT NULL,
    CONSTRAINT mail_rejected_deliveries_reason_check CHECK ((reason = ANY (ARRAY['unknown_address'::text, 'wrong_route'::text, 'domain_unavailable'::text, 'mailbox_suspended'::text]))),
    CONSTRAINT mail_rejected_deliveries_recipient_check CHECK (((length(recipient) >= 1) AND (length(recipient) <= 320)))
);

CREATE TABLE mail_search (
    rowid bigint NOT NULL,
    subject text,
    people text,
    body text,
    search_vector tsvector GENERATED ALWAYS AS (((setweight(to_tsvector('public.orbit_search'::regconfig, regexp_replace(COALESCE(subject, ''::text), '[^[:alnum:]]+'::text, ' '::text, 'g'::text)), 'A'::"char") || setweight(to_tsvector('public.orbit_search'::regconfig, regexp_replace(COALESCE(people, ''::text), '[^[:alnum:]]+'::text, ' '::text, 'g'::text)), 'B'::"char")) || setweight(to_tsvector('public.orbit_search'::regconfig, regexp_replace(COALESCE(body, ''::text), '[^[:alnum:]]+'::text, ' '::text, 'g'::text)), 'C'::"char"))) STORED
);

CREATE TABLE mail_send_policies (
    workspace_id text NOT NULL,
    tier text NOT NULL,
    custom_limits text,
    link_days bigint DEFAULT 30 NOT NULL,
    first_release_at bigint,
    paused_at bigint,
    pause_reason text,
    first_paused_at bigint,
    resumed_by text,
    resumed_at bigint,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_send_policies_custom_limits_check CHECK (((custom_limits IS NULL) OR orbit_json_valid(custom_limits))),
    CONSTRAINT mail_send_policies_link_days_check CHECK (((link_days >= 1) AND (link_days <= 365))),
    CONSTRAINT mail_send_policies_tier_check CHECK ((tier = ANY (ARRAY['new'::text, 'standard'::text, 'custom'::text, 'unlimited'::text])))
);

CREATE TABLE mail_send_routes (
    id text NOT NULL,
    workspace_id text,
    kind text NOT NULL,
    name text NOT NULL,
    provider_id text,
    secrets bytea NOT NULL,
    settings text NOT NULL,
    last_sent_at bigint,
    last_error text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_send_routes_kind_check CHECK ((kind = ANY (ARRAY['direct'::text, 'smtp'::text, 'postshiba'::text, 'postmark'::text, 'resend'::text, 'mailgun'::text, 'ses'::text, 'cloudflare'::text]))),
    CONSTRAINT mail_send_routes_name_check CHECK (((length(name) >= 1) AND (length(name) <= 80))),
    CONSTRAINT mail_send_routes_settings_check CHECK (orbit_json_valid(settings))
);

CREATE TABLE mail_sender_prefs (
    membership_id text NOT NULL,
    address text NOT NULL,
    load_images bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_sender_prefs_address_check CHECK (((length(address) >= 3) AND (length(address) <= 320))),
    CONSTRAINT mail_sender_prefs_load_images_check CHECK ((load_images = ANY (ARRAY[(0)::bigint, (1)::bigint])))
);

CREATE TABLE mail_signatures (
    id text NOT NULL,
    workspace_id text NOT NULL,
    membership_id text NOT NULL,
    address_id text NOT NULL,
    body_html text DEFAULT ''::text NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL
);

CREATE TABLE mail_snippets (
    id text NOT NULL,
    workspace_id text NOT NULL,
    membership_id text NOT NULL,
    name text NOT NULL,
    body_html text DEFAULT ''::text NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_snippets_name_check CHECK (((length(name) >= 1) AND (length(name) <= 80)))
);

CREATE TABLE mail_suppressions (
    workspace_id text NOT NULL,
    address text NOT NULL,
    reason text NOT NULL,
    detail text,
    recipient_id text,
    created_at bigint NOT NULL,
    CONSTRAINT mail_suppressions_address_check CHECK (((length(address) >= 3) AND (length(address) <= 320))),
    CONSTRAINT mail_suppressions_reason_check CHECK ((reason = ANY (ARRAY['hard_bounce'::text, 'complaint'::text, 'manual'::text])))
);

CREATE TABLE mail_thread_labels (
    thread_id text NOT NULL,
    label_id text NOT NULL
);

CREATE TABLE mail_thread_messages (
    thread_id text NOT NULL,
    message_id text NOT NULL,
    mailbox_id text NOT NULL,
    raw_sha256 text NOT NULL,
    external bigint DEFAULT 0 NOT NULL,
    created_at bigint NOT NULL,
    outgoing bigint DEFAULT 0 NOT NULL,
    CONSTRAINT mail_thread_messages_external_check CHECK ((external = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT mail_thread_messages_outgoing_check CHECK ((outgoing = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT mail_thread_messages_raw_sha256_check CHECK ((length(raw_sha256) = 64))
);

CREATE TABLE mail_thread_user_state (
    thread_id text NOT NULL,
    membership_id text NOT NULL,
    last_read_at bigint,
    starred bigint DEFAULT 0 NOT NULL,
    CONSTRAINT mail_thread_user_state_starred_check CHECK ((starred = ANY (ARRAY[(0)::bigint, (1)::bigint])))
);

CREATE TABLE mail_threads (
    row_id bigint NOT NULL,
    id text NOT NULL,
    workspace_id text NOT NULL,
    mailbox_id text NOT NULL,
    subject text DEFAULT ''::text NOT NULL,
    normalized_subject text DEFAULT ''::text NOT NULL,
    folder text NOT NULL,
    restore_folder text,
    trashed_at bigint,
    spam_reason text,
    last_message_at bigint NOT NULL,
    message_count bigint DEFAULT 0 NOT NULL,
    has_attachments bigint DEFAULT 0 NOT NULL,
    snippet text DEFAULT ''::text NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    last_sent_at bigint,
    last_incoming_at bigint,
    CONSTRAINT mail_threads_check CHECK (((folder = 'trash'::text) = (trashed_at IS NOT NULL))),
    CONSTRAINT mail_threads_folder_check CHECK ((folder = ANY (ARRAY['inbox'::text, 'archive'::text, 'spam'::text, 'trash'::text]))),
    CONSTRAINT mail_threads_has_attachments_check CHECK ((has_attachments = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT mail_threads_message_count_check CHECK ((message_count >= 0)),
    CONSTRAINT mail_threads_restore_folder_check CHECK (((restore_folder IS NULL) OR (restore_folder = ANY (ARRAY['inbox'::text, 'archive'::text, 'spam'::text]))))
);

ALTER TABLE mail_threads ALTER COLUMN row_id ADD GENERATED BY DEFAULT AS IDENTITY (
    SEQUENCE NAME mail_threads_row_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE mail_vacation_replies (
    mailbox_id text NOT NULL,
    sender text NOT NULL,
    replied_at bigint NOT NULL,
    CONSTRAINT mail_vacation_replies_sender_check CHECK (((length(sender) >= 3) AND (length(sender) <= 320)))
);

CREATE TABLE mail_vacations (
    mailbox_id text NOT NULL,
    enabled bigint DEFAULT 0 NOT NULL,
    starts_at bigint,
    ends_at bigint,
    subject text DEFAULT ''::text NOT NULL,
    body_html text DEFAULT ''::text NOT NULL,
    contacts_only bigint DEFAULT 0 NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mail_vacations_contacts_only_check CHECK ((contacts_only = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT mail_vacations_enabled_check CHECK ((enabled = ANY (ARRAY[(0)::bigint, (1)::bigint])))
);

CREATE TABLE mailbox_members (
    mailbox_id text NOT NULL,
    membership_id text NOT NULL,
    created_at bigint NOT NULL
);

CREATE TABLE mailboxes (
    id text NOT NULL,
    workspace_id text NOT NULL,
    kind text NOT NULL,
    name text NOT NULL,
    owner_membership_id text,
    status text NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT mailboxes_check CHECK (((kind = 'personal'::text) OR (owner_membership_id IS NULL))),
    CONSTRAINT mailboxes_kind_check CHECK ((kind = ANY (ARRAY['personal'::text, 'shared'::text]))),
    CONSTRAINT mailboxes_name_check CHECK (((length(name) >= 1) AND (length(name) <= 120))),
    CONSTRAINT mailboxes_status_check CHECK ((status = ANY (ARRAY['active'::text, 'suspended'::text])))
);

CREATE TABLE obsidian_import_items (
    import_id text NOT NULL,
    path text NOT NULL,
    kind text NOT NULL,
    note_path text,
    parent_path text,
    "position" bigint NOT NULL,
    title text DEFAULT ''::text NOT NULL,
    page_id text,
    status text DEFAULT 'pending'::text NOT NULL,
    error text,
    CONSTRAINT obsidian_import_items_kind_check CHECK ((kind = ANY (ARRAY['folder'::text, 'note'::text]))),
    CONSTRAINT obsidian_import_items_position_check CHECK (("position" >= 0)),
    CONSTRAINT obsidian_import_items_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'created'::text, 'done'::text, 'failed'::text])))
);

CREATE TABLE obsidian_imports (
    id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    status text NOT NULL,
    file_name text DEFAULT ''::text NOT NULL,
    archive_bytes bigint DEFAULT 0 NOT NULL,
    archive_location text,
    tree_json text,
    selection_json text,
    target_teamspace_id text,
    target_private bigint DEFAULT 0 NOT NULL,
    target_parent_page_id text,
    total bigint DEFAULT 0 NOT NULL,
    done bigint DEFAULT 0 NOT NULL,
    failed bigint DEFAULT 0 NOT NULL,
    report_json text,
    error text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    started_at bigint,
    CONSTRAINT obsidian_imports_archive_bytes_check CHECK ((archive_bytes >= 0)),
    CONSTRAINT obsidian_imports_archive_location_check CHECK ((archive_location = ANY (ARRAY['local'::text, 'bucket'::text, 'workspace_bucket'::text]))),
    CONSTRAINT obsidian_imports_check CHECK (((target_private = 0) OR (target_teamspace_id IS NULL))),
    CONSTRAINT obsidian_imports_done_check CHECK ((done >= 0)),
    CONSTRAINT obsidian_imports_failed_check CHECK ((failed >= 0)),
    CONSTRAINT obsidian_imports_status_check CHECK ((status = ANY (ARRAY['scanning'::text, 'ready'::text, 'queued'::text, 'importing'::text, 'completed'::text, 'failed'::text, 'cancelled'::text, 'expired'::text]))),
    CONSTRAINT obsidian_imports_target_private_check CHECK ((target_private = ANY (ARRAY[(0)::bigint, (1)::bigint]))),
    CONSTRAINT obsidian_imports_total_check CHECK ((total >= 0))
);

CREATE TABLE orbit_import_items (
    import_id text NOT NULL,
    kind text NOT NULL,
    source_id text NOT NULL,
    parent_id text,
    path text DEFAULT ''::text NOT NULL,
    "position" bigint NOT NULL,
    title text DEFAULT ''::text NOT NULL,
    orbit_id text,
    state text DEFAULT 'pending'::text NOT NULL,
    error text,
    CONSTRAINT orbit_import_items_kind_check CHECK ((kind = ANY (ARRAY['teamspace'::text, 'project'::text, 'task'::text, 'page'::text, 'channel'::text]))),
    CONSTRAINT orbit_import_items_position_check CHECK (("position" >= 0)),
    CONSTRAINT orbit_import_items_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'created'::text, 'filled'::text, 'failed'::text])))
);

CREATE TABLE orbit_import_links (
    workspace_id text NOT NULL,
    source_workspace_id text NOT NULL,
    scope text NOT NULL,
    kind text NOT NULL,
    source_id text NOT NULL,
    orbit_id text NOT NULL,
    created_at bigint NOT NULL
);

CREATE TABLE orbit_imports (
    id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    status text NOT NULL,
    phase text,
    mode text,
    source_kind text NOT NULL,
    source_url text,
    source_workspace_id text,
    source_workspace_name text,
    exported_by_email text,
    token_ciphertext bytea,
    remote_export_id text,
    archive_location text,
    archive_bytes bigint DEFAULT 0 NOT NULL,
    tree_json text,
    selection_json text,
    total bigint DEFAULT 0 NOT NULL,
    done bigint DEFAULT 0 NOT NULL,
    failed bigint DEFAULT 0 NOT NULL,
    report_json text,
    error text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    CONSTRAINT orbit_imports_archive_bytes_check CHECK ((archive_bytes >= 0)),
    CONSTRAINT orbit_imports_archive_location_check CHECK ((archive_location = ANY (ARRAY['local'::text, 'bucket'::text, 'workspace_bucket'::text]))),
    CONSTRAINT orbit_imports_check CHECK (((token_ciphertext IS NULL) OR (status = ANY (ARRAY['scanning'::text, 'ready'::text, 'queued'::text, 'importing'::text])))),
    CONSTRAINT orbit_imports_done_check CHECK ((done >= 0)),
    CONSTRAINT orbit_imports_failed_check CHECK ((failed >= 0)),
    CONSTRAINT orbit_imports_mode_check CHECK ((mode = ANY (ARRAY['full'::text, 'personal'::text]))),
    CONSTRAINT orbit_imports_phase_check CHECK ((phase = ANY (ARRAY['exporting'::text, 'downloading'::text, 'reading'::text]))),
    CONSTRAINT orbit_imports_source_kind_check CHECK ((source_kind = ANY (ARRAY['url'::text, 'upload'::text]))),
    CONSTRAINT orbit_imports_status_check CHECK ((status = ANY (ARRAY['scanning'::text, 'ready'::text, 'queued'::text, 'importing'::text, 'completed'::text, 'failed'::text, 'cancelled'::text, 'expired'::text]))),
    CONSTRAINT orbit_imports_total_check CHECK ((total >= 0))
);

CREATE TABLE sign_in_providers (
    provider text NOT NULL,
    client_id text NOT NULL,
    client_secret bytea NOT NULL,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    issuer text,
    display_name text,
    CONSTRAINT sign_in_providers_client_id_check CHECK (((length(client_id) >= 1) AND (length(client_id) <= 256))),
    CONSTRAINT sign_in_providers_display_name_check CHECK (((length(display_name) >= 1) AND (length(display_name) <= 200))),
    CONSTRAINT sign_in_providers_issuer_check CHECK (((length(issuer) >= 1) AND (length(issuer) <= 255))),
    CONSTRAINT sign_in_providers_oidc_check CHECK (((provider = 'oidc'::text) = ((issuer IS NOT NULL) AND (display_name IS NOT NULL)))),
    CONSTRAINT sign_in_providers_provider_check CHECK ((provider = ANY (ARRAY['google'::text, 'github'::text, 'oidc'::text])))
);

CREATE TABLE trello_import_items (
    import_id text NOT NULL,
    kind text NOT NULL,
    trello_id text NOT NULL,
    board_id text NOT NULL,
    "position" bigint NOT NULL,
    title text DEFAULT ''::text NOT NULL,
    data_json text,
    orbit_id text,
    state text DEFAULT 'pending'::text NOT NULL,
    error text,
    CONSTRAINT trello_import_items_kind_check CHECK ((kind = ANY (ARRAY['board'::text, 'card'::text]))),
    CONSTRAINT trello_import_items_position_check CHECK (("position" >= 0)),
    CONSTRAINT trello_import_items_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'created'::text, 'filled'::text, 'failed'::text])))
);

CREATE TABLE trello_imports (
    id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    status text NOT NULL,
    key_ciphertext bytea,
    token_ciphertext bytea,
    trello_user_name text,
    tree_json text,
    selection_json text,
    total bigint DEFAULT 0 NOT NULL,
    done bigint DEFAULT 0 NOT NULL,
    failed bigint DEFAULT 0 NOT NULL,
    report_json text,
    error text,
    created_at bigint NOT NULL,
    updated_at bigint NOT NULL,
    started_at bigint,
    CONSTRAINT trello_imports_check CHECK ((((key_ciphertext IS NULL) AND (token_ciphertext IS NULL)) OR (status = ANY (ARRAY['scanning'::text, 'ready'::text, 'queued'::text, 'importing'::text])))),
    CONSTRAINT trello_imports_done_check CHECK ((done >= 0)),
    CONSTRAINT trello_imports_failed_check CHECK ((failed >= 0)),
    CONSTRAINT trello_imports_status_check CHECK ((status = ANY (ARRAY['scanning'::text, 'ready'::text, 'queued'::text, 'importing'::text, 'completed'::text, 'failed'::text, 'cancelled'::text, 'expired'::text]))),
    CONSTRAINT trello_imports_total_check CHECK ((total >= 0))
);

CREATE TABLE used_trials (
    email_key text NOT NULL,
    trial_started_at bigint NOT NULL
);

CREATE TABLE user_identities (
    provider text NOT NULL,
    subject text NOT NULL,
    user_id text NOT NULL,
    email text,
    created_at bigint NOT NULL,
    CONSTRAINT user_identities_provider_check CHECK ((provider = ANY (ARRAY['google'::text, 'github'::text, 'oidc'::text]))),
    CONSTRAINT user_identities_subject_check CHECK (((length(subject) >= 1) AND (length(subject) <= 512)))
);

ALTER TABLE ONLY apns_devices
    ADD CONSTRAINT apns_devices_pkey PRIMARY KEY (id);

ALTER TABLE ONLY apns_devices
    ADD CONSTRAINT apns_devices_token_key UNIQUE (token);

ALTER TABLE ONLY asana_import_items
    ADD CONSTRAINT asana_import_items_import_id_position_key UNIQUE (import_id, "position");

ALTER TABLE ONLY asana_import_items
    ADD CONSTRAINT asana_import_items_pkey PRIMARY KEY (import_id, kind, asana_gid);

ALTER TABLE ONLY asana_imports
    ADD CONSTRAINT asana_imports_pkey PRIMARY KEY (id);

ALTER TABLE ONLY custom_pages
    ADD CONSTRAINT custom_pages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY fcm_devices
    ADD CONSTRAINT fcm_devices_pkey PRIMARY KEY (id);

ALTER TABLE ONLY fcm_devices
    ADD CONSTRAINT fcm_devices_token_key UNIQUE (token);

ALTER TABLE ONLY import_people_backfill
    ADD CONSTRAINT import_people_backfill_pkey PRIMARY KEY (source, import_id);

ALTER TABLE ONLY import_people
    ADD CONSTRAINT import_people_pkey PRIMARY KEY (id);

ALTER TABLE ONLY import_people
    ADD CONSTRAINT import_people_workspace_id_source_name_key_key UNIQUE (workspace_id, source, name_key);

ALTER TABLE ONLY import_person_tasks
    ADD CONSTRAINT import_person_tasks_pkey PRIMARY KEY (person_id, task_id);

ALTER TABLE ONLY instance_alerts
    ADD CONSTRAINT instance_alerts_pkey PRIMARY KEY (kind);

ALTER TABLE ONLY linear_import_items
    ADD CONSTRAINT linear_import_items_import_id_position_key UNIQUE (import_id, "position");

ALTER TABLE ONLY linear_import_items
    ADD CONSTRAINT linear_import_items_pkey PRIMARY KEY (import_id, kind, linear_id);

ALTER TABLE ONLY linear_imports
    ADD CONSTRAINT linear_imports_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_addresses
    ADD CONSTRAINT mail_addresses_domain_id_local_part_key UNIQUE (domain_id, local_part);

ALTER TABLE ONLY mail_addresses
    ADD CONSTRAINT mail_addresses_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_attachments
    ADD CONSTRAINT mail_attachments_message_id_part_id_key UNIQUE (message_id, part_id);

ALTER TABLE ONLY mail_attachments
    ADD CONSTRAINT mail_attachments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_certificate
    ADD CONSTRAINT mail_certificate_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_contacts
    ADD CONSTRAINT mail_contacts_pkey PRIMARY KEY (membership_id, address);

ALTER TABLE ONLY mail_dkim_keys
    ADD CONSTRAINT mail_dkim_keys_domain_id_selector_key UNIQUE (domain_id, selector);

ALTER TABLE ONLY mail_dkim_keys
    ADD CONSTRAINT mail_dkim_keys_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_domains
    ADD CONSTRAINT mail_domains_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_draft_files
    ADD CONSTRAINT mail_draft_files_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_drafts
    ADD CONSTRAINT mail_drafts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_drafts
    ADD CONSTRAINT mail_drafts_thread_id_membership_id_key UNIQUE (thread_id, membership_id);

ALTER TABLE ONLY mail_file_links
    ADD CONSTRAINT mail_file_links_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_file_links
    ADD CONSTRAINT mail_file_links_token_sha256_key UNIQUE (token_sha256);

ALTER TABLE ONLY mail_health_tests
    ADD CONSTRAINT mail_health_tests_domain_id_address_local_key UNIQUE (domain_id, address_local);

ALTER TABLE ONLY mail_health_tests
    ADD CONSTRAINT mail_health_tests_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_keys
    ADD CONSTRAINT mail_keys_pkey PRIMARY KEY (workspace_id, version);

ALTER TABLE ONLY mail_labels
    ADD CONSTRAINT mail_labels_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_member_settings
    ADD CONSTRAINT mail_member_settings_pkey PRIMARY KEY (membership_id);

ALTER TABLE ONLY mail_messages
    ADD CONSTRAINT mail_messages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_messages
    ADD CONSTRAINT mail_messages_receipt_id_key UNIQUE (receipt_id);

ALTER TABLE ONLY mail_outbound
    ADD CONSTRAINT mail_outbound_draft_id_key UNIQUE (draft_id);

ALTER TABLE ONLY mail_outbound
    ADD CONSTRAINT mail_outbound_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_outbound_recipients
    ADD CONSTRAINT mail_outbound_recipients_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_providers
    ADD CONSTRAINT mail_providers_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_receipt_recipients
    ADD CONSTRAINT mail_receipt_recipients_pkey PRIMARY KEY (receipt_id, rcpt);

ALTER TABLE ONLY mail_receipts
    ADD CONSTRAINT mail_receipts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_rejected_deliveries
    ADD CONSTRAINT mail_rejected_deliveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_search
    ADD CONSTRAINT mail_search_pkey PRIMARY KEY (rowid);

ALTER TABLE ONLY mail_send_policies
    ADD CONSTRAINT mail_send_policies_pkey PRIMARY KEY (workspace_id);

ALTER TABLE ONLY mail_send_routes
    ADD CONSTRAINT mail_send_routes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_sender_prefs
    ADD CONSTRAINT mail_sender_prefs_pkey PRIMARY KEY (membership_id, address);

ALTER TABLE ONLY mail_signatures
    ADD CONSTRAINT mail_signatures_membership_id_address_id_key UNIQUE (membership_id, address_id);

ALTER TABLE ONLY mail_signatures
    ADD CONSTRAINT mail_signatures_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_snippets
    ADD CONSTRAINT mail_snippets_pkey PRIMARY KEY (id);

ALTER TABLE ONLY mail_suppressions
    ADD CONSTRAINT mail_suppressions_pkey PRIMARY KEY (workspace_id, address);

ALTER TABLE ONLY mail_thread_labels
    ADD CONSTRAINT mail_thread_labels_pkey PRIMARY KEY (thread_id, label_id);

ALTER TABLE ONLY mail_thread_messages
    ADD CONSTRAINT mail_thread_messages_mailbox_id_raw_sha256_key UNIQUE (mailbox_id, raw_sha256);

ALTER TABLE ONLY mail_thread_messages
    ADD CONSTRAINT mail_thread_messages_pkey PRIMARY KEY (thread_id, message_id);

ALTER TABLE ONLY mail_thread_user_state
    ADD CONSTRAINT mail_thread_user_state_pkey PRIMARY KEY (thread_id, membership_id);

ALTER TABLE ONLY mail_threads
    ADD CONSTRAINT mail_threads_id_key UNIQUE (id);

ALTER TABLE ONLY mail_threads
    ADD CONSTRAINT mail_threads_pkey PRIMARY KEY (row_id);

ALTER TABLE ONLY mail_vacation_replies
    ADD CONSTRAINT mail_vacation_replies_pkey PRIMARY KEY (mailbox_id, sender);

ALTER TABLE ONLY mail_vacations
    ADD CONSTRAINT mail_vacations_pkey PRIMARY KEY (mailbox_id);

ALTER TABLE ONLY mailbox_members
    ADD CONSTRAINT mailbox_members_pkey PRIMARY KEY (mailbox_id, membership_id);

ALTER TABLE ONLY mailboxes
    ADD CONSTRAINT mailboxes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY obsidian_import_items
    ADD CONSTRAINT obsidian_import_items_import_id_position_key UNIQUE (import_id, "position");

ALTER TABLE ONLY obsidian_import_items
    ADD CONSTRAINT obsidian_import_items_pkey PRIMARY KEY (import_id, path);

ALTER TABLE ONLY obsidian_imports
    ADD CONSTRAINT obsidian_imports_pkey PRIMARY KEY (id);

ALTER TABLE ONLY orbit_import_items
    ADD CONSTRAINT orbit_import_items_import_id_position_key UNIQUE (import_id, "position");

ALTER TABLE ONLY orbit_import_items
    ADD CONSTRAINT orbit_import_items_pkey PRIMARY KEY (import_id, kind, source_id);

ALTER TABLE ONLY orbit_import_links
    ADD CONSTRAINT orbit_import_links_pkey PRIMARY KEY (workspace_id, source_workspace_id, scope, kind, source_id);

ALTER TABLE ONLY orbit_imports
    ADD CONSTRAINT orbit_imports_pkey PRIMARY KEY (id);

ALTER TABLE ONLY sign_in_providers
    ADD CONSTRAINT sign_in_providers_pkey PRIMARY KEY (provider);

ALTER TABLE ONLY trello_import_items
    ADD CONSTRAINT trello_import_items_import_id_position_key UNIQUE (import_id, "position");

ALTER TABLE ONLY trello_import_items
    ADD CONSTRAINT trello_import_items_pkey PRIMARY KEY (import_id, kind, trello_id);

ALTER TABLE ONLY trello_imports
    ADD CONSTRAINT trello_imports_pkey PRIMARY KEY (id);

ALTER TABLE ONLY used_trials
    ADD CONSTRAINT used_trials_pkey PRIMARY KEY (email_key);

ALTER TABLE ONLY user_identities
    ADD CONSTRAINT user_identities_pkey PRIMARY KEY (provider, subject);

ALTER TABLE ONLY user_identities
    ADD CONSTRAINT user_identities_user_id_provider_key UNIQUE (user_id, provider);

CREATE INDEX apns_devices_session ON apns_devices USING btree (session_id);

CREATE INDEX apns_devices_user ON apns_devices USING btree (user_id);

CREATE INDEX asana_import_items_orbit ON asana_import_items USING btree (orbit_id);

CREATE INDEX asana_imports_status ON asana_imports USING btree (status, updated_at);

CREATE INDEX asana_imports_user ON asana_imports USING btree (user_id, workspace_id, created_at);

CREATE INDEX asana_imports_workspace ON asana_imports USING btree (workspace_id);

CREATE UNIQUE INDEX custom_pages_workspace_slug ON custom_pages USING btree (workspace_id, slug);

CREATE INDEX fcm_devices_session ON fcm_devices USING btree (session_id);

CREATE INDEX fcm_devices_user ON fcm_devices USING btree (user_id);

CREATE INDEX import_people_email ON import_people USING btree (workspace_id, email);

CREATE INDEX import_people_user ON import_people USING btree (user_id);

CREATE INDEX import_person_tasks_task ON import_person_tasks USING btree (task_id);

CREATE INDEX linear_import_items_orbit ON linear_import_items USING btree (orbit_id);

CREATE INDEX linear_imports_status ON linear_imports USING btree (status, updated_at);

CREATE INDEX linear_imports_user ON linear_imports USING btree (user_id, workspace_id, created_at);

CREATE INDEX linear_imports_workspace ON linear_imports USING btree (workspace_id);

CREATE INDEX mail_addresses_mailbox ON mail_addresses USING btree (mailbox_id);

CREATE UNIQUE INDEX mail_addresses_primary ON mail_addresses USING btree (mailbox_id) WHERE (kind = 'primary'::text);

CREATE INDEX mail_contacts_workspace ON mail_contacts USING btree (workspace_id);

CREATE INDEX mail_domains_catch_all ON mail_domains USING btree (catch_all_mailbox_id) WHERE (catch_all_mailbox_id IS NOT NULL);

CREATE INDEX mail_domains_due ON mail_domains USING btree (status, checked_at);

CREATE UNIQUE INDEX mail_domains_name ON mail_domains USING btree (lower(name));

CREATE INDEX mail_domains_provider ON mail_domains USING btree (provider_id) WHERE (provider_id IS NOT NULL);

CREATE INDEX mail_domains_send_route ON mail_domains USING btree (send_route_id) WHERE (send_route_id IS NOT NULL);

CREATE INDEX mail_domains_workspace ON mail_domains USING btree (workspace_id);

CREATE INDEX mail_draft_files_blob ON mail_draft_files USING btree (blob_id);

CREATE INDEX mail_draft_files_draft ON mail_draft_files USING btree (draft_id);

CREATE INDEX mail_draft_files_workspace ON mail_draft_files USING btree (workspace_id);

CREATE INDEX mail_drafts_mailbox ON mail_drafts USING btree (mailbox_id);

CREATE INDEX mail_drafts_member ON mail_drafts USING btree (membership_id, updated_at);

CREATE INDEX mail_drafts_workspace ON mail_drafts USING btree (workspace_id);

CREATE INDEX mail_file_links_blob ON mail_file_links USING btree (blob_id);

CREATE INDEX mail_file_links_expires ON mail_file_links USING btree (expires_at);

CREATE INDEX mail_file_links_outbound ON mail_file_links USING btree (outbound_id);

CREATE INDEX mail_file_links_workspace ON mail_file_links USING btree (workspace_id);

CREATE UNIQUE INDEX mail_labels_name ON mail_labels USING btree (workspace_id, lower(name));

CREATE INDEX mail_messages_message_id ON mail_messages USING btree (workspace_id, message_id_header);

CREATE INDEX mail_messages_message_id_header ON mail_messages USING btree (message_id_header) WHERE (message_id_header IS NOT NULL);

CREATE INDEX mail_outbound_due ON mail_outbound USING btree (status, release_at);

CREATE INDEX mail_outbound_mailbox ON mail_outbound USING btree (mailbox_id);

CREATE INDEX mail_outbound_membership ON mail_outbound USING btree (membership_id);

CREATE INDEX mail_outbound_message ON mail_outbound USING btree (message_id) WHERE (message_id IS NOT NULL);

CREATE INDEX mail_outbound_recipients_due ON mail_outbound_recipients USING btree (status, next_attempt_at);

CREATE INDEX mail_outbound_recipients_member_limit ON mail_outbound_recipients USING btree (membership_id, released_at);

CREATE INDEX mail_outbound_recipients_outbound ON mail_outbound_recipients USING btree (outbound_id);

CREATE INDEX mail_outbound_recipients_provider ON mail_outbound_recipients USING btree (provider_message_id) WHERE (provider_message_id IS NOT NULL);

CREATE INDEX mail_outbound_recipients_route ON mail_outbound_recipients USING btree (route_id) WHERE (route_id IS NOT NULL);

CREATE INDEX mail_outbound_recipients_workspace_limit ON mail_outbound_recipients USING btree (workspace_id, released_at);

CREATE INDEX mail_outbound_route ON mail_outbound USING btree (route_id) WHERE (route_id IS NOT NULL);

CREATE INDEX mail_outbound_workspace ON mail_outbound USING btree (workspace_id);

CREATE INDEX mail_providers_workspace ON mail_providers USING btree (workspace_id);

CREATE INDEX mail_receipt_recipients_address ON mail_receipt_recipients USING btree (address_id) WHERE (address_id IS NOT NULL);

CREATE INDEX mail_receipts_blob ON mail_receipts USING btree (blob_id);

CREATE INDEX mail_receipts_status ON mail_receipts USING btree (workspace_id, status);

CREATE INDEX mail_rejected_deliveries_received ON mail_rejected_deliveries USING btree (received_at);

CREATE INDEX mail_rejected_deliveries_workspace ON mail_rejected_deliveries USING btree (workspace_id, received_at);

CREATE INDEX mail_search_search_vector ON mail_search USING gin (search_vector);

CREATE INDEX mail_send_routes_provider ON mail_send_routes USING btree (provider_id) WHERE (provider_id IS NOT NULL);

CREATE INDEX mail_send_routes_workspace ON mail_send_routes USING btree (workspace_id);

CREATE INDEX mail_signatures_address ON mail_signatures USING btree (address_id);

CREATE INDEX mail_signatures_workspace ON mail_signatures USING btree (workspace_id);

CREATE INDEX mail_snippets_member ON mail_snippets USING btree (membership_id);

CREATE INDEX mail_snippets_workspace ON mail_snippets USING btree (workspace_id);

CREATE INDEX mail_thread_labels_label ON mail_thread_labels USING btree (label_id);

CREATE INDEX mail_thread_messages_message ON mail_thread_messages USING btree (message_id);

CREATE INDEX mail_thread_user_state_membership ON mail_thread_user_state USING btree (membership_id);

CREATE INDEX mail_threads_folder ON mail_threads USING btree (mailbox_id, folder, last_message_at);

CREATE INDEX mail_threads_sent ON mail_threads USING btree (mailbox_id, last_sent_at);

CREATE INDEX mail_threads_trashed ON mail_threads USING btree (trashed_at) WHERE (trashed_at IS NOT NULL);

CREATE INDEX mail_threads_workspace ON mail_threads USING btree (workspace_id);

CREATE INDEX mail_vacation_replies_replied ON mail_vacation_replies USING btree (replied_at);

CREATE INDEX mailbox_members_membership ON mailbox_members USING btree (membership_id);

CREATE INDEX mailboxes_owner ON mailboxes USING btree (owner_membership_id) WHERE (owner_membership_id IS NOT NULL);

CREATE INDEX mailboxes_workspace ON mailboxes USING btree (workspace_id);

CREATE INDEX obsidian_import_items_page ON obsidian_import_items USING btree (page_id);

CREATE INDEX obsidian_imports_status ON obsidian_imports USING btree (status, updated_at);

CREATE INDEX obsidian_imports_target_parent ON obsidian_imports USING btree (target_parent_page_id);

CREATE INDEX obsidian_imports_target_teamspace ON obsidian_imports USING btree (target_teamspace_id);

CREATE INDEX obsidian_imports_user ON obsidian_imports USING btree (user_id, workspace_id, created_at);

CREATE INDEX obsidian_imports_workspace ON obsidian_imports USING btree (workspace_id);

CREATE INDEX orbit_imports_status ON orbit_imports USING btree (status, updated_at);

CREATE INDEX orbit_imports_user ON orbit_imports USING btree (user_id, workspace_id, created_at);

CREATE INDEX orbit_imports_workspace ON orbit_imports USING btree (workspace_id);

CREATE INDEX trello_import_items_orbit ON trello_import_items USING btree (orbit_id);

CREATE INDEX trello_imports_status ON trello_imports USING btree (status, updated_at);

CREATE INDEX trello_imports_user ON trello_imports USING btree (user_id, workspace_id, created_at);

CREATE INDEX trello_imports_workspace ON trello_imports USING btree (workspace_id);

CREATE TRIGGER mail_addresses_scope_insert BEFORE INSERT ON mail_addresses FOR EACH ROW EXECUTE FUNCTION mail_addresses_scope_insert_fn();

CREATE TRIGGER mail_domains_provider_scope BEFORE INSERT OR UPDATE OF provider_id, workspace_id ON mail_domains FOR EACH ROW EXECUTE FUNCTION mail_domains_provider_scope_fn();

CREATE TRIGGER mail_domains_send_route_scope BEFORE INSERT OR UPDATE OF send_route_id, workspace_id ON mail_domains FOR EACH ROW EXECUTE FUNCTION mail_domains_send_route_scope_fn();

CREATE TRIGGER mail_receipts_quarantine_blob AFTER DELETE ON mail_receipts FOR EACH ROW EXECUTE FUNCTION mail_receipts_quarantine_blob_fn();

CREATE TRIGGER mail_receipts_scope_immutable BEFORE UPDATE OF workspace_id, blob_id ON mail_receipts FOR EACH ROW WHEN (((new.workspace_id <> old.workspace_id) OR (new.blob_id <> old.blob_id))) EXECUTE FUNCTION mail_receipts_scope_immutable_fn();

CREATE TRIGGER mail_receipts_scope_insert BEFORE INSERT ON mail_receipts FOR EACH ROW EXECUTE FUNCTION mail_receipts_scope_insert_fn();

CREATE TRIGGER mail_search_delete AFTER DELETE ON mail_threads FOR EACH ROW EXECUTE FUNCTION mail_search_delete_fn();

CREATE TRIGGER mailbox_members_scope_insert BEFORE INSERT ON mailbox_members FOR EACH ROW EXECUTE FUNCTION mailbox_members_scope_insert_fn();

CREATE TRIGGER obsidian_imports_target_scope_insert BEFORE INSERT ON obsidian_imports FOR EACH ROW EXECUTE FUNCTION obsidian_imports_target_scope_insert_fn();

CREATE TRIGGER obsidian_imports_target_scope_update BEFORE UPDATE OF workspace_id, target_teamspace_id, target_parent_page_id ON obsidian_imports FOR EACH ROW EXECUTE FUNCTION obsidian_imports_target_scope_update_fn();

ALTER TABLE ONLY apns_devices
    ADD CONSTRAINT apns_devices_session_id_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY apns_devices
    ADD CONSTRAINT apns_devices_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY asana_import_items
    ADD CONSTRAINT asana_import_items_import_id_fkey FOREIGN KEY (import_id) REFERENCES asana_imports(id) ON DELETE CASCADE;

ALTER TABLE ONLY asana_imports
    ADD CONSTRAINT asana_imports_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY asana_imports
    ADD CONSTRAINT asana_imports_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY custom_pages
    ADD CONSTRAINT custom_pages_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY custom_pages
    ADD CONSTRAINT custom_pages_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY fcm_devices
    ADD CONSTRAINT fcm_devices_session_id_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY fcm_devices
    ADD CONSTRAINT fcm_devices_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY import_people
    ADD CONSTRAINT import_people_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY import_people
    ADD CONSTRAINT import_people_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY import_person_tasks
    ADD CONSTRAINT import_person_tasks_person_id_fkey FOREIGN KEY (person_id) REFERENCES import_people(id) ON DELETE CASCADE;

ALTER TABLE ONLY import_person_tasks
    ADD CONSTRAINT import_person_tasks_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE;

ALTER TABLE ONLY linear_import_items
    ADD CONSTRAINT linear_import_items_import_id_fkey FOREIGN KEY (import_id) REFERENCES linear_imports(id) ON DELETE CASCADE;

ALTER TABLE ONLY linear_imports
    ADD CONSTRAINT linear_imports_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY linear_imports
    ADD CONSTRAINT linear_imports_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_addresses
    ADD CONSTRAINT mail_addresses_domain_id_fkey FOREIGN KEY (domain_id) REFERENCES mail_domains(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_addresses
    ADD CONSTRAINT mail_addresses_mailbox_id_fkey FOREIGN KEY (mailbox_id) REFERENCES mailboxes(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_attachments
    ADD CONSTRAINT mail_attachments_message_id_fkey FOREIGN KEY (message_id) REFERENCES mail_messages(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_contacts
    ADD CONSTRAINT mail_contacts_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_contacts
    ADD CONSTRAINT mail_contacts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_dkim_keys
    ADD CONSTRAINT mail_dkim_keys_domain_id_fkey FOREIGN KEY (domain_id) REFERENCES mail_domains(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_domains
    ADD CONSTRAINT mail_domains_catch_all_mailbox_id_fkey FOREIGN KEY (catch_all_mailbox_id) REFERENCES mailboxes(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_domains
    ADD CONSTRAINT mail_domains_provider_id_fkey FOREIGN KEY (provider_id) REFERENCES mail_providers(id);

ALTER TABLE ONLY mail_domains
    ADD CONSTRAINT mail_domains_send_route_id_fkey FOREIGN KEY (send_route_id) REFERENCES mail_send_routes(id);

ALTER TABLE ONLY mail_domains
    ADD CONSTRAINT mail_domains_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_draft_files
    ADD CONSTRAINT mail_draft_files_blob_id_fkey FOREIGN KEY (blob_id) REFERENCES attachment_blobs(id) ON DELETE RESTRICT;

ALTER TABLE ONLY mail_draft_files
    ADD CONSTRAINT mail_draft_files_draft_id_fkey FOREIGN KEY (draft_id) REFERENCES mail_drafts(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_draft_files
    ADD CONSTRAINT mail_draft_files_source_attachment_id_fkey FOREIGN KEY (source_attachment_id) REFERENCES mail_attachments(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_draft_files
    ADD CONSTRAINT mail_draft_files_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_drafts
    ADD CONSTRAINT mail_drafts_from_address_id_fkey FOREIGN KEY (from_address_id) REFERENCES mail_addresses(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_drafts
    ADD CONSTRAINT mail_drafts_mailbox_id_fkey FOREIGN KEY (mailbox_id) REFERENCES mailboxes(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_drafts
    ADD CONSTRAINT mail_drafts_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_drafts
    ADD CONSTRAINT mail_drafts_parent_message_id_fkey FOREIGN KEY (parent_message_id) REFERENCES mail_messages(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_drafts
    ADD CONSTRAINT mail_drafts_thread_id_fkey FOREIGN KEY (thread_id) REFERENCES mail_threads(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_drafts
    ADD CONSTRAINT mail_drafts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_file_links
    ADD CONSTRAINT mail_file_links_blob_id_fkey FOREIGN KEY (blob_id) REFERENCES attachment_blobs(id) ON DELETE RESTRICT;

ALTER TABLE ONLY mail_file_links
    ADD CONSTRAINT mail_file_links_outbound_id_fkey FOREIGN KEY (outbound_id) REFERENCES mail_outbound(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_file_links
    ADD CONSTRAINT mail_file_links_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_health_tests
    ADD CONSTRAINT mail_health_tests_domain_id_fkey FOREIGN KEY (domain_id) REFERENCES mail_domains(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_keys
    ADD CONSTRAINT mail_keys_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_labels
    ADD CONSTRAINT mail_labels_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_member_settings
    ADD CONSTRAINT mail_member_settings_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_messages
    ADD CONSTRAINT mail_messages_receipt_id_fkey FOREIGN KEY (receipt_id) REFERENCES mail_receipts(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_messages
    ADD CONSTRAINT mail_messages_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_outbound
    ADD CONSTRAINT mail_outbound_draft_id_fkey FOREIGN KEY (draft_id) REFERENCES mail_drafts(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_outbound
    ADD CONSTRAINT mail_outbound_mailbox_id_fkey FOREIGN KEY (mailbox_id) REFERENCES mailboxes(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_outbound
    ADD CONSTRAINT mail_outbound_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_outbound
    ADD CONSTRAINT mail_outbound_message_id_fkey FOREIGN KEY (message_id) REFERENCES mail_messages(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_outbound_recipients
    ADD CONSTRAINT mail_outbound_recipients_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_outbound_recipients
    ADD CONSTRAINT mail_outbound_recipients_outbound_id_fkey FOREIGN KEY (outbound_id) REFERENCES mail_outbound(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_outbound_recipients
    ADD CONSTRAINT mail_outbound_recipients_route_id_fkey FOREIGN KEY (route_id) REFERENCES mail_send_routes(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_outbound_recipients
    ADD CONSTRAINT mail_outbound_recipients_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_outbound
    ADD CONSTRAINT mail_outbound_route_id_fkey FOREIGN KEY (route_id) REFERENCES mail_send_routes(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_outbound
    ADD CONSTRAINT mail_outbound_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_providers
    ADD CONSTRAINT mail_providers_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_receipt_recipients
    ADD CONSTRAINT mail_receipt_recipients_address_id_fkey FOREIGN KEY (address_id) REFERENCES mail_addresses(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_receipt_recipients
    ADD CONSTRAINT mail_receipt_recipients_receipt_id_fkey FOREIGN KEY (receipt_id) REFERENCES mail_receipts(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_receipts
    ADD CONSTRAINT mail_receipts_blob_id_fkey FOREIGN KEY (blob_id) REFERENCES attachment_blobs(id) ON DELETE RESTRICT;

ALTER TABLE ONLY mail_receipts
    ADD CONSTRAINT mail_receipts_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_rejected_deliveries
    ADD CONSTRAINT mail_rejected_deliveries_provider_id_fkey FOREIGN KEY (provider_id) REFERENCES mail_providers(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_rejected_deliveries
    ADD CONSTRAINT mail_rejected_deliveries_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_send_policies
    ADD CONSTRAINT mail_send_policies_resumed_by_fkey FOREIGN KEY (resumed_by) REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_send_policies
    ADD CONSTRAINT mail_send_policies_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_send_routes
    ADD CONSTRAINT mail_send_routes_provider_id_fkey FOREIGN KEY (provider_id) REFERENCES mail_providers(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_send_routes
    ADD CONSTRAINT mail_send_routes_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_sender_prefs
    ADD CONSTRAINT mail_sender_prefs_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_signatures
    ADD CONSTRAINT mail_signatures_address_id_fkey FOREIGN KEY (address_id) REFERENCES mail_addresses(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_signatures
    ADD CONSTRAINT mail_signatures_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_signatures
    ADD CONSTRAINT mail_signatures_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_snippets
    ADD CONSTRAINT mail_snippets_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_snippets
    ADD CONSTRAINT mail_snippets_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_suppressions
    ADD CONSTRAINT mail_suppressions_recipient_id_fkey FOREIGN KEY (recipient_id) REFERENCES mail_outbound_recipients(id) ON DELETE SET NULL;

ALTER TABLE ONLY mail_suppressions
    ADD CONSTRAINT mail_suppressions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_thread_labels
    ADD CONSTRAINT mail_thread_labels_label_id_fkey FOREIGN KEY (label_id) REFERENCES mail_labels(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_thread_labels
    ADD CONSTRAINT mail_thread_labels_thread_id_fkey FOREIGN KEY (thread_id) REFERENCES mail_threads(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_thread_messages
    ADD CONSTRAINT mail_thread_messages_mailbox_id_fkey FOREIGN KEY (mailbox_id) REFERENCES mailboxes(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_thread_messages
    ADD CONSTRAINT mail_thread_messages_message_id_fkey FOREIGN KEY (message_id) REFERENCES mail_messages(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_thread_messages
    ADD CONSTRAINT mail_thread_messages_thread_id_fkey FOREIGN KEY (thread_id) REFERENCES mail_threads(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_thread_user_state
    ADD CONSTRAINT mail_thread_user_state_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_thread_user_state
    ADD CONSTRAINT mail_thread_user_state_thread_id_fkey FOREIGN KEY (thread_id) REFERENCES mail_threads(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_threads
    ADD CONSTRAINT mail_threads_mailbox_id_fkey FOREIGN KEY (mailbox_id) REFERENCES mailboxes(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_threads
    ADD CONSTRAINT mail_threads_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_vacation_replies
    ADD CONSTRAINT mail_vacation_replies_mailbox_id_fkey FOREIGN KEY (mailbox_id) REFERENCES mailboxes(id) ON DELETE CASCADE;

ALTER TABLE ONLY mail_vacations
    ADD CONSTRAINT mail_vacations_mailbox_id_fkey FOREIGN KEY (mailbox_id) REFERENCES mailboxes(id) ON DELETE CASCADE;

ALTER TABLE ONLY mailbox_members
    ADD CONSTRAINT mailbox_members_mailbox_id_fkey FOREIGN KEY (mailbox_id) REFERENCES mailboxes(id) ON DELETE CASCADE;

ALTER TABLE ONLY mailbox_members
    ADD CONSTRAINT mailbox_members_membership_id_fkey FOREIGN KEY (membership_id) REFERENCES memberships(id) ON DELETE CASCADE;

ALTER TABLE ONLY mailboxes
    ADD CONSTRAINT mailboxes_owner_membership_id_fkey FOREIGN KEY (owner_membership_id) REFERENCES memberships(id) ON DELETE SET NULL;

ALTER TABLE ONLY mailboxes
    ADD CONSTRAINT mailboxes_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY obsidian_import_items
    ADD CONSTRAINT obsidian_import_items_import_id_fkey FOREIGN KEY (import_id) REFERENCES obsidian_imports(id) ON DELETE CASCADE;

ALTER TABLE ONLY obsidian_imports
    ADD CONSTRAINT obsidian_imports_target_parent_page_id_fkey FOREIGN KEY (target_parent_page_id) REFERENCES pages(id) ON DELETE SET NULL;

ALTER TABLE ONLY obsidian_imports
    ADD CONSTRAINT obsidian_imports_target_teamspace_id_fkey FOREIGN KEY (target_teamspace_id) REFERENCES teamspaces(id) ON DELETE SET NULL;

ALTER TABLE ONLY obsidian_imports
    ADD CONSTRAINT obsidian_imports_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY obsidian_imports
    ADD CONSTRAINT obsidian_imports_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY orbit_import_items
    ADD CONSTRAINT orbit_import_items_import_id_fkey FOREIGN KEY (import_id) REFERENCES orbit_imports(id) ON DELETE CASCADE;

ALTER TABLE ONLY orbit_import_links
    ADD CONSTRAINT orbit_import_links_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY orbit_imports
    ADD CONSTRAINT orbit_imports_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY orbit_imports
    ADD CONSTRAINT orbit_imports_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY trello_import_items
    ADD CONSTRAINT trello_import_items_import_id_fkey FOREIGN KEY (import_id) REFERENCES trello_imports(id) ON DELETE CASCADE;

ALTER TABLE ONLY trello_imports
    ADD CONSTRAINT trello_imports_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY trello_imports
    ADD CONSTRAINT trello_imports_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_identities
    ADD CONSTRAINT user_identities_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

-- The one certificate row of the mail server (upstream 20261120150721_mail_certificate).
INSERT INTO mail_certificate (id) VALUES (1);
