# Go port: schema bridge (S0) and what S1 must know

Context: upstream coollabsio/orbit replaced its Rust server with Go (PR #205, `ef3cbaad7`). Study:
`/root/ops/upstream-check/reports/2026-12-06-go-rewrite-study.md` (step S0 = this file's work, S1 = fork on Go).

Goal of S0: the Rust fork ships migrations that give a production database every table and column upstream's Go
server reads. The Go release of the fork then adds no migration, and a rollback is a binary swap.

## Migrations (SQLite + Postgres, same version)

**Final schema version after S0: `20261206185312`.**

| Version | File | What |
|---|---|---|
| `20261206185311` | `go_bridge_upstream_tables.sql` | the 56 upstream-only tables (+ the 4 FTS5 shadow tables of `mail_search` on SQLite), 86 indexes, 12 SQLite triggers / 10 Postgres trigger functions, upstream's one seed row (`mail_certificate` id 1). Upstream's final schema at `2de83b163`, generated, not hand-edited. |
| `20261206185312` | `go_bridge_shared_columns.sql` | the 24 upstream columns in shared tables, with upstream's backfills; `member_project_grants` fill trigger; upstream's export index. |

### Bridged tables (56)
`apns_devices`, `fcm_devices`, `custom_pages`, `instance_alerts`, `sign_in_providers`, `user_identities`,
`used_trials`; importers: `asana_imports`, `asana_import_items`, `linear_imports`, `linear_import_items`,
`trello_imports`, `trello_import_items`, `obsidian_imports`, `obsidian_import_items`, `orbit_imports`,
`orbit_import_items`, `orbit_import_links`, `import_people`, `import_people_backfill`, `import_person_tasks`;
mail: `mailboxes`, `mailbox_members`, `mail_addresses`, `mail_attachments`, `mail_certificate`, `mail_contacts`,
`mail_dkim_keys`, `mail_domains`, `mail_draft_files`, `mail_drafts`, `mail_file_links`, `mail_health_tests`,
`mail_keys`, `mail_labels`, `mail_member_settings`, `mail_messages`, `mail_outbound`, `mail_outbound_recipients`,
`mail_providers`, `mail_receipt_recipients`, `mail_receipts`, `mail_rejected_deliveries`, `mail_search` (FTS5 on
SQLite, tsvector table on Postgres), `mail_send_policies`, `mail_send_routes`, `mail_sender_prefs`,
`mail_signatures`, `mail_snippets`, `mail_suppressions`, `mail_thread_labels`, `mail_thread_messages`,
`mail_thread_user_state`, `mail_threads`, `mail_vacation_replies`, `mail_vacations`.

### Bridged columns (24) and rules
- `users.pronouns` (re-added, upstream CHECK 1–40 chars), `users.trial_started_at`, `workspaces.trial_started_at`
  (NOT NULL DEFAULT 0, backfill = `created_at`, as upstream 0097; Rust-made workspaces get 0, read only with
  `ORBIT_CLOUD`).
- `sessions.reauthenticated_at`, `tasks.external_id`, `task_comments.external_id` (+ unique indexes
  `(workspace_id, external_id)`), `github_apps.callback_origin`, `notion_imports.started_at`, `workspace_exports.mode`.
- `notifications.github_actor_login`: backfilled for GitHub notices (from `actor_github_login`, else the actor's
  `github_user_connections.login`); Rust's `github/notify.rs` now writes it on every GitHub notice.
- `notifications.import_source`, `import_id`, `import_status` (column CHECKs only, see below).
- `instance_settings`: `mail_enabled`, `mail_workspace_providers_enabled`, `mail_send_route_id`, `mail_send_tiers`,
  `mail_hostname`, `oidc_provision`, `custom_page_mode`, `frame_origins`, `files_s3_endpoint`, `files_s3_bucket`,
  `files_s3_prefix` (backfill from `s3_*` as upstream `20261111122359`).
- `member_project_grants.workspace_id` (fork-only, NOT NULL): a BEFORE INSERT trigger
  `member_project_grants_fill_workspace` fills it from `projects.workspace_id` when the insert omits it (Go does).
  SQLite: re-insert + `RAISE(IGNORE)` (so Go sees 0 rows affected; Go does not check it). Postgres: sets `NEW`.
- `workspace_exports_one_active` is now upstream's `(workspace_id, requested_by, mode)`; Rust still allows one
  export per workspace (checked in code).

### Differences left on purpose (Go must live with them)
| Where | Fork | Upstream | Why kept |
|---|---|---|---|
| `notifications.actor_user_id` | nullable; exactly one of `actor_user_id` / `actor_github_login` | NOT NULL | support e-mail and GitHub comment notices have no Orbit actor (655 such rows in production on 2026-12-06) |
| `notifications` kind CHECK | has `task_commented`, `task_status_changed`; no `import_finished` | has `import_finished` | Rust must never read a kind it does not know (rollback) |
| `notifications` import table CHECKs | not added | tie `import_*` to `import_finished` | same |
| `member_project_grants` | `(workspace_id, user_id)` FK to memberships; index `(workspace_id, user_id)` | FK to users; index `(user_id)` | fork scoping; index is only speed |
| `chat_messages.body` CHECK (Postgres) | ≤ 40,000 | ≤ 4,000 | fork is looser (instance limit) |
| `page_files_scope_immutable` | `blob_id` may change | immutable | fork page file versions |
| SQLite `chat_message_max_chars`, `image_proxy_fetches` | `INTEGER` | `BIGINT` | same affinity |

## Migration history (the 0061 split) — how S1 handles it
The histories differ from 0061 on (same numbers, other files). S0 does not change that. The Go fork branch must
**replace upstream's `apps/server/migrations/` with this fork's directory** (all files, incl. `postgres/` and the
two bridge migrations). Go validates `schema_migrations` with the same checksum as Rust, so it accepts the
production history as is (checked: `migrate status` on a production copy = only the two bridge versions pending).
- Go's catalog allows 4-digit versions only up to `0099` (`lastSequentialVersion = 99` in
  `server/internal/platform/db/migrate.go`); the fork has `0100_github_comment_sync`. Set it to **100** (as
  `crates/platform/build.rs` `LAST_SEQUENTIAL_VERSION`).
- Never take an upstream migration file as is. A later upstream Go migration gets a new timestamp version in the
  fork, and its SQL must fit the fork schema (see the table above).

## What S1 must know (code, not schema)
- **Blob references, before Go ever runs on production data:** Go's `BlobReferenceCount` / `blobReferenceTables`
  (`server/internal/platform/files/upload.go`) must add the fork tables `page_file_versions`, `workspace_logos`
  and `file_preview_outputs` (as Rust's `BLOB_REFERENCE_COUNT`). Without them Go's startup reconcile treats those
  blobs as unreferenced and deletes them; on the production copy a RESTRICT key stopped it ("writable storage
  readiness failed … FOREIGN KEY constraint failed") and Go did not start. `file_preview_outputs` is ON DELETE
  CASCADE, so those rows would go silently. Rust now counts upstream's `mail_receipts`, `mail_file_links`,
  `mail_draft_files` too (rollback safety).
- Go reads `notifications.actor_user_id` into a non-null `id.ID` (`tasks/records.go`, `tokenapi/notifications.go`)
  and inner-joins users on it (`push/inbox.go`): fork rows with a NULL actor break or vanish. Make it nullable and
  add the fork kinds `task_commented`, `task_status_changed` and `actor_github_login`.
- Keep the importers' "import finished" notices off (kind not allowed), or bridge the CHECK in a later step.
- `instance_settings.files_s3_*` is set once by S0; the Rust server does not keep it up to date. If an admin changes
  the S3 bucket before the Go cutover, check these columns before the switch (Go refuses another bucket while
  files may be in the recorded one). Fork tiered storage is S2.
- Push: Go writes `apns_devices` / `fcm_devices`; the fork uses `push_devices` (S3).

## Verification (2026-12-06, production copy, no network)
- Schema diff (fresh fork DB + bridge vs a fresh upstream DB, both backends; and the Rust-migrated production
  copy): no upstream table or column is missing; the only differences are the table "Differences left on purpose".
- Rust `migrate run` on the production copy: 2 migrations, `foreign_key_check` and `integrity_check` clean, row
  counts unchanged. GET sweep of the fork OpenAPI (142 routes, signed in as the root user): the same status for
  every route as the production binary `e1622cb` on the unmigrated copy (91 × 200, no 5xx).
- Upstream Go (`2de83b163`, `-tags webdist`, fork migrations embedded, `lastSequentialVersion = 100`, the three
  blob tables added): `migrate status` = "database schema is current"; `serve` starts. GET sweep of upstream's
  OpenAPI: 96 × 200, 48 × 401 (public API needs an API token; Rust gives the same), 18 × 403 `mail_disabled`,
  1 × 500: `GET …/notifications` (NULL `actor_user_id`, see above). `POST …/projects` (private) works; its grant
  row gets `workspace_id` from the trigger.
- The copy had S3 settings removed (its secret needs the production app key); Go and Rust both refuse an S3
  secret they cannot decrypt.
