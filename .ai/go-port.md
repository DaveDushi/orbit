# Go port (branch `go-port`)

Hand-over for every session of the port. Read this file first, then the study
`/root/ops/upstream-check/reports/2026-12-06-go-rewrite-study.md` (sections 1–4).

## Facts

- Decision 2026-12-06 (David Dusi): "start the Go port on a branch, so we're prepared". Coordinator: Jean session
  a249c63d. Long-lived branch: 3–4 weeks, many sessions. Nothing from it is deployed before the cutover decision.
- Branch base: `main` `a319ab14c` (= production `e1622cbf` + docs).
- Upstream Go import: `9672de12a`, a path checkout (no merge) of upstream/main **`2de83b163`** (rewrite `ef3cbaad7`
  "feat(server): rewrite the server in Go (#205)" + one mail fix). This is the **upstream sync point**.
- The branch holds both servers: Go in `server/` (+ `go.mod`, `go.sum` at the root, module path
  `github.com/coollabsio/orbit` kept so upstream commits apply), and our Rust server (`apps/server/src`, `crates/`) as
  the reference. Rust is removed only at the cutover.
- Go embeds **our** `apps/server/migrations` (incl. `postgres/`) through `apps/server/migrations/embed.go`, the web
  build through `apps/web/embed.go` (`-tags webdist`), and `packages/api/src/generated/openapi.json` through
  `packages/api/embed.go`.

### Why a path checkout, not a merge
A merge of upstream/main would delete our Rust server and conflict in every shared file (the fork split at
migration 0061), and it would mark upstream's whole history as merged. A path checkout takes only the Go files and
keeps our tree. Sync later upstream Go commits like this (then fix conflicts, build, test):

```bash
git fetch upstream
git diff 2de83b163 upstream/main -- server go.mod go.sum apps/web/embed.go apps/web/embed_none.go \
  packages/api/embed.go apps/server/migrations/embed.go | git apply -3
# Never take upstream migration files: port an upstream migration as a new fork timestamp migration (lessons.md).
# Write the new sync point here and in the commit message.
```

## Rules for the whole port

1. Every fork feature keeps the same routes, JSON, status codes, MCP tool names and input schemas, OAuth/OIDC
   issuers (base origin, the orbit-hooks MCP host `ORBIT_PUBLIC_MCP_URL`, the app host `ORBIT_PUBLIC_APP_URL`) and
   the sidecar (`apps/agent`) internal API contracts. The diffharness (Rust fork = A, Go fork = B, one DB) is the judge.
2. Upstream server commits after `ef3cbaad7` come in as Go directly on this branch (sync above).
3. A server feature that lands on `main` (Rust) during the port must also be ported to Go here. List:
   `scripts/go-port-ledger` (open Rust server commits on local `main` after `a319ab14c`; mark one with
   `scripts/go-port-ledger done <sha>`, ledger `.ai/go-port-ledger.txt`). Also add it to "Ported twice" below.
4. Go builds: the Go toolchain directly (`go version` = 1.27.2 at `/usr/local/go`; go.mod says `go 1.27`).
   `go env -w GOMODCACHE=/root/.cache/go-mod GOTOOLCHAIN=local` is set for root; GOCACHE = `/root/.cache/go-build`.
   Run builds and tests through `orbit-build` (shared lock with Rust builds; when a Rust build holds the lock,
   start with `nohup … & disown` and poll, see lessons.md).
5. Mark every fork edit inside upstream Go files with a `Fork:` comment (`grep -rn "Fork:" server`), so an upstream
   sync shows our edits. Fork-only packages get their own files/packages; do not reformat upstream code.
6. Schema: Go runs on our migrations. Missing upstream tables/columns are added by fork migrations in the Rust
   fork first (S0, shipped with a Rust deploy), so the cutover itself has no migration and rollback = previous
   Rust image. A Go-only migration before the cutover needs the same change in Rust or a reason here.
7. Production copies: only `sqlite3 .backup` as root, mode 600, in `/tmp/gp` (mode 700), delete after. Run the Go
   server on a copy **only inside `unshare -n`** (loopback only) until S2 proves the storage tier logic on our
   settings: on the copy Go reads the real R2 settings, lists the bucket and starts the tier mover
   ("moving files of a workspace bucket"), which copies and deletes blobs. No APNs/SMTP credentials in the test
   env, never run Donna from a copy. Ports 4755–4759 for tests.
8. Database rules of `AGENTS.md` hold for Go too: SQLite and Postgres, `$n` placeholders, write-lock scopes,
   short transactions.

## Step plan (study §4) — status

| Step | Work | Sessions | Status |
|---|---|---|---|
| S0 | Schema bridge in the Rust fork (branch `go-schema-bridge`): upstream's missing tables/columns, `users.pronouns`, `member_project_grants.workspace_id` fill rule, `notifications.github_actor_login` | 2 | **done** 2026-12-06 (`50980a4aa`, merged into go-port; notes below "S0 schema bridge"); not deployed yet |
| S1 | Go server on the branch, our migrations, fork `ORBIT_*` settings, web dist + `orbit-build.json` revision, start on fresh DB and prod copy | 2 | **done 2026-12-06** except the clean start without a bridge (needs S0) |
| S2 | Platform deltas (F11): S3/tiered storage parity on our settings, log path redaction, rate limits, security/frame headers, update check off | 2 | open |
| S3 | Push (F8): `push_devices`, `/push/devices`, `/push/badge`, APNs sandbox (`APNSConfig.Sandbox` is parsed) | 2 | open |
| S4 | Shared-code deltas (F12, F10) and the fork edits of ported features | 4–5 | open |
| S5 | Drive family (F5) | 5–6 | open |
| S6 | Support desk (F6), Apps + OIDC + app host sign-in (F7), GitHub sync + label rules (F9) | 4–5 | open |
| S7 | Donna core (F1), sandbox/egress (F2), routines (F4) | 9–12 | open |
| S8 | External agents (F3) + fork MCP `tools.json` (dump the fork's `tools/list`) | 2 | open |
| S9 | Tests: harness Rust fork vs Go fork, `routes`, MCP sweep, `apps/agent` tests against Go, web e2e, iPhone on a test instance, Jean bridge live check | 4–5 | open |
| S10 | Soak 1 week on nightly prod copies, then cutover (`Dockerfile.go` → `Dockerfile`, remove Rust) | 1 week + 2 | open |

## Fork-only features (study §2) and target Go packages

| # | Feature | Target Go package(s) (new = fork-only) | Step |
|---|---|---|---|
| F1 | Donna team agent: sidecar internal API (`/api/internal/agent/*`), profiles, settings, memory, skills + packages, integrations + agent MCP OAuth, Shopify, GraphQL, task runs, jobs, trash, credentials, ChatGPT login; agent routes on databases; webhook bots | new `agent` (+ `agent/integrations`, `agent/skills`, `agent/memory`), edits in `databases`, `chat` | S7 |
| F2 | Agent sandbox + egress proxy + usage limits | new `agent/sandbox`, `agent/egress` | S7 |
| F3 | External agents: MCP files, cards, push (LogicPair), presence, access lists, Jean bridge tools | new `agent/external`; `mcp` tool list | S8 |
| F4 | Routines and scheduled messages | new `scheduled` | S7 |
| F5 | Drive (+ wellrox import, previews/transcode, shares, page/chat Drive files, Drive MCP, xlsx patch, file parse; CLI `drive`) | new `drive`, `previews`, `fileparse`; edits in `pagefiles`, `chat`, `mcp`, `cmd/orbit` | S5 |
| F6 | Support desk (Cloudflare SMTP replies, Message-ID threading, `POST /hooks/support/{mailbox_id}/{secret}`) | new `support` (reuse `smtpclient`) | S6 |
| F7 | Apps + Apps OIDC + "Sign in with Orbit" on the app host; `/.well-known/openid-configuration` | new `apps`, `appsoidc`; edits in `oauth`, `webapp`, `httpx` security | S6 |
| F8 | iPhone push rewrite (`push_devices`, `/push/devices`, `/push/badge`, APNs sandbox) | `push` (replace upstream APNs/FCM device routes) | S3 |
| F9 | GitHub comment sync, GitHub task labels, project label rules | `github`, new `labelrules`; `tasks` | S6 |
| F10 | Smaller features: suggest a change, home layout, workspace logo, task followers, task↔doc links, member suspension, chat hidden members, chat webhook read, chat conversation delete, page file versions, page markdown repair, MCP docs/setup/time | `workspaces`, `tasks`, `chat`, `pagefiles`, `pages`, `mcp`, new `improvements`, `homelayout` | S4 |
| F11 | Platform: S3/tiered/fake S3/uploads, log path redaction, rate limits, security headers/frame rules, config, CLI (`improvements`, `drive`) | `platform/*`, `httpx`, `cmd/orbit` | S2 (config done in S1) |
| F12 | Fork edits inside shared code (tasks, workspaces, token API, MCP, chat, OAuth, auth routes, workspace routes) | the matching upstream packages | S4, found by the harness |

## Fork `ORBIT_*` settings in Go

The Go config refuses an unknown `ORBIT_*` variable, as the Rust fork does. Status on this branch
(`server/internal/platform/config/config.go`, test `fork_test.go`):

| Setting | In production env | Go now | Used by (step) |
|---|---|---|---|
| `ORBIT_PUBLIC_HOOKS_URL` | yes | parsed, origin check, `HTTPConfig.HooksOrigin()` | chat webhooks, support hook (S4/S6) |
| `ORBIT_PUBLIC_MCP_URL` | yes | parsed, origin check, `HTTPConfig.MCPOrigin()` | MCP + OAuth second issuer (S6/S8) |
| `ORBIT_PUBLIC_APP_URL` | yes | parsed, origin check, `HTTPConfig.AppOrigin()` | app host sign-in, GitHub callback (S6) |
| `ORBIT_APNS_SANDBOX` | yes | parsed (`true/1/false/0`) → `APNSConfig.Sandbox` | push (S3) |
| `ORBIT_APNS_KEY_FILE`, `_KEY_ID`, `_TEAM_ID`, `_TOPIC` | yes | upstream; fork default topic `com.easytomanage.orbit` | push (S3) |
| `ORBIT_AGENT_*` (`URL`, `SECRET`, `SECRET_FILE`, `SANDBOX`, `SANDBOX_KEY_FILE`, `PUSH_ALLOW_LOCAL`, `INTEGRATION_TEST_HOSTS`, `SKILLS_GITHUB_API`, `SKILLS_GITHUB_RAW`) | URL, SECRET, SANDBOX_KEY_FILE | prefix accepted (ignored by config, as Rust) | agent packages read them (S7/S8) |
| `ORBIT_MEDIA_*` (`SANDBOX`, `DOCUMENT_MAX_BYTES`, `TRANSCODE_MAX_BYTES`) | no | prefix accepted (ignored by config, as Rust) | previews (S5) |
| `ORBIT_BUILD_REVISION` | build arg | build time only: web build env + `-ldflags "-X main.revision=<sha>"`; Go checks `orbit-build.json` `revision` (refuses a mismatch, tested) | — |
| `ORBIT_RATE_LIMIT_*` | 5 fields | same 10 field names in Go | — |
| Other production keys (`APP_KEY_FILE`, `ENV`, `PUBLIC_ORIGIN`, `TRUSTED_PROXIES`, `JOBS_CONCURRENCY`, `UPLOAD_MAX_*`, `BIND`, `PORT`, `DATABASE_PATH`, `ATTACHMENTS_PATH`, `BACKUPS_PATH`) | yes | upstream, same | — |

Not server settings (scripts/sidecar only): `ORBIT_VERIFY_*`, `ORBIT_FORWARDED_PROTO`, `ORBIT_URL`, `ORBIT_TOOLS`,
`ORBIT_WEBHOOK_BOT_TEST_HOSTS` (name in DEPLOYMENT.local.md only; the code uses `ORBIT_AGENT_INTEGRATION_TEST_HOSTS`).
Go-only settings that the fork never had: `ORBIT_UPDATE_CHECK` (upstream release check in Admin; set `false` in
tests, decide in S2), `ORBIT_MAIL_*`, `ORBIT_SMTP_*`/`ORBIT_S3_*` env layer, `ORBIT_GOOGLE_*`/`ORBIT_GITHUB_*`/
`ORBIT_OIDC_*`, `ORBIT_FCM_*`, `ORBIT_FRAME_ORIGINS`, `ORBIT_STRIPE_*`/`ORBIT_TRIAL_*` (off when unset).

## Fork edits in upstream Go files (S1)

- `server/internal/platform/config/config.go`: fork settings above (+ `fork_test.go`).
- `server/internal/platform/db/migrate.go`: `lastSequentialVersion = 100` (our 4-digit numbers end at `0100`).
- `server/cmd/orbit/main.go`: `version = "0.1.0"` (Cargo.toml version, recorded in `schema_migrations`), new
  `revision` (ldflags); `serve.go`, `internal/app/app.go`, `internal/webapp/webapp.go`: revision check.
- `Dockerfile.go` (not built yet): fork web stage (`apps/agent/src/ui-catalog.ts`, `ORBIT_BUILD_REVISION`), revision
  ldflag. `scripts/go-port-ledger`: fork base and ledger.

## How to build and run

```bash
# Build (API only, ~15 s warm). Release-like with our web app: build apps/web first.
orbit-build go build -o /tmp/gp-orbit-nodist ./server/cmd/orbit
bun install --frozen-lockfile
(cd apps/web && PATH=/root/.local/node/bin:$PATH ORBIT_BUILD_REVISION=$(git rev-parse HEAD) orbit-build bun --bun run build)
orbit-build go build -trimpath -tags webdist -ldflags "-s -w -X main.revision=$(git rev-parse HEAD)" -o /tmp/gp-orbit ./server/cmd/orbit

# Fresh DB, development, API only (no webdist: "serving the API without the web app")
ORBIT_ENV=development ORBIT_APP_KEY_FILE=/tmp/gp/appkey ORBIT_UPDATE_CHECK=false \
  /tmp/gp-orbit-nodist --database /tmp/gp/fresh/orbit.sqlite --attachments /tmp/gp/fresh/att \
  --backups /tmp/gp/fresh/bk serve --listen 127.0.0.1:4755
# First admin: POST /api/v1/setup/complete {token, display_name, email, password} with the printed setup token.

# Package tests (most need S0: without it they stop at "no such column: files_s3_endpoint")
orbit-build go test ./server/internal/platform/config/
```

Scratch scripts of S1 (in `/root/ops/go-port/s1-scripts`, not committed; they write to `/tmp/gp`): `scratch_bridge.py` (adds
upstream's missing tables/columns to a DB copy — a probe only, never a substitute for S0), `netns-run.sh`,
`netns-probe.sh` + `probe.py` + `add_session.py` (temporary session on a copy, GET sweep of every OpenAPI path with
only `{workspace_id}`), `netns-prodmode.sh` + `prod-env.sh` (production env without APNs/agent secrets).

### Harness (`server/tools/diffharness`, upstream README there)
`go build -o /tmp/diffh ./server/tools/diffharness`. A = Rust fork: copy `/orbit` out of the deployed image
(`docker create orbit:<sha>`, `docker cp <id>:/orbit /tmp/rust-orbit`) or build it. B = Go:
`/tmp/diffh replay --a-bin /tmp/rust-orbit --b-bin /tmp/gp-orbit --snapshot <copy.sqlite> <scenario.json>`;
`/tmp/diffh routes --a-url … --b-url …` for the route list. `replay` needs S0 (both binaries must accept one DB).
Run Rust against Rust first (`--b-bin` = Rust) so a scenario is known clean.

## S1 results (2026-12-06)

| Run | Result |
|---|---|
| Fresh DB, our migrations | all 147 migrations applied; first stop: `0100_github_comment_sync.sql: a new migration needs a UTC timestamp version` → fixed (`lastSequentialVersion`). Then **stops**: `object storage: the saved storage settings cannot be read: no such column: files_s3_endpoint` (S0). |
| Fresh DB + scratch bridge (56 tables, 24 columns) | starts, ready 200; setup, session, workspace create OK; project create **500**: `NOT NULL constraint failed: member_project_grants.workspace_id` (S0 fill rule). |
| Prod copy (147 migrations, version 20261206073755) | migration check passes (no checksum/newer error); **stops** at the same `files_s3_endpoint` (S0). |
| Prod copy + scratch bridge, netns, dev mode | starts, ready 200, stays up (40 s); S3 calls fail (no network, expected); tier mover tries to move blobs (see rule 7). GET sweep as an owner (3 workspaces): 128 OK, 37 not OK: 26 × 404 fork-only routes (`drive/*`, `home-layout`, `logo`, `chat/upload-limit`, `push/badge`, `billing`, `integrations/github/user/callback`), 7 × 400 (query parameter needed, not a gap), 1 × 400 GitHub manifest callback, 3 × 500: `admin/backups` (no network, expected), **`chat/threads`: "stored chat message blocks is invalid"** (fork message blocks, e.g. cards: S4/S8), **`notifications`: NULL `actor_user_id`** (agent/GitHub notifications without a user: S4/F9). |
| Prod copy + bridge, netns, **production mode**, webdist | starts; `/`, `/tasks`, `/orbit-build.json` 200, CSP `script-src 'self' 'sha256-…'` = manifest hash; `/.well-known/openid-configuration` 200 only as SPA fallback (F7 gap); `/api/v1/push/badge` 404 (F8). Revision mismatch build refuses to start (tested). |
| Go app tests (`./server/internal/app/`) | fail at `files_s3_endpoint` (S0); `TestRoutesMatchOpenAPI` will then compare Go routes with **our** openapi.json: expect the 87 fork-only operations as failures until ported. |

### Measurements (4 vCPU, 15 GiB VM)
| Item | Value |
|---|---|
| `go mod download` | 3.2 s, module cache 536 MB (`/root/.cache/go-mod`) |
| Cold build `server/cmd/orbit` (no webdist) | 48 s, peak RSS 0.76 GB, GOCACHE after: 398 MB |
| Warm rebuild after a `platform/config` edit | 15 s; `-trimpath -tags webdist` first time 56 s, then ~15 s |
| Web build (`bun --bun run build`) | 130 s |
| Binary | 61 MB (no web, symbols); 44 MB (no web, `-s -w`); **104 MB** with our web (`-s -w`) — Rust fork 188 MB |
| Idle RSS | fresh DB 92 MB (webdist, 30 s); prod copy 76→83 MB (API only, 40 s), 85 MB (production mode, webdist) — Rust ~104 MB |
| GOCACHE after S1 | 1.4 GB (several build flag sets + tests) |

## Ported twice (features on `main` during the port)

None yet (`scripts/go-port-ledger`: open 0 on 2026-12-06).

## Open items

- After S0: rerun the S1 starts without the scratch bridge; run `go test ./server/...` once for a baseline.
- Storage tier parity on our settings (rule 7) before any networked Go run on production data (S2).
- `ORBIT_UPDATE_CHECK`: upstream's release check would compare our 0.1.0 with upstream releases; default off for the fork? (S2)
- `Dockerfile.go` not built; build it at S9/S10 with the limited builder.

## S0 schema bridge (from branch `go-schema-bridge`, 50980a4aa)

Context: upstream coollabsio/orbit replaced its Rust server with Go (PR #205, `ef3cbaad7`). Study:
`/root/ops/upstream-check/reports/2026-12-06-go-rewrite-study.md` (step S0 = this file's work, S1 = fork on Go).

Goal of S0: the Rust fork ships migrations that give a production database every table and column upstream's Go
server reads. The Go release of the fork then adds no migration, and a rollback is a binary swap.

### Migrations (SQLite + Postgres, same version)

**Final schema version after S0: `20261206185312`.**

| Version | File | What |
|---|---|---|
| `20261206185311` | `go_bridge_upstream_tables.sql` | the 56 upstream-only tables (+ the 4 FTS5 shadow tables of `mail_search` on SQLite), 86 indexes, 12 SQLite triggers / 10 Postgres trigger functions, upstream's one seed row (`mail_certificate` id 1). Upstream's final schema at `2de83b163`, generated, not hand-edited. |
| `20261206185312` | `go_bridge_shared_columns.sql` | the 24 upstream columns in shared tables, with upstream's backfills; `member_project_grants` fill trigger; upstream's export index. |

#### Bridged tables (56)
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

#### Bridged columns (24) and rules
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

#### Differences left on purpose (Go must live with them)
| Where | Fork | Upstream | Why kept |
|---|---|---|---|
| `notifications.actor_user_id` | nullable; exactly one of `actor_user_id` / `actor_github_login` | NOT NULL | support e-mail and GitHub comment notices have no Orbit actor (655 such rows in production on 2026-12-06) |
| `notifications` kind CHECK | has `task_commented`, `task_status_changed`; no `import_finished` | has `import_finished` | Rust must never read a kind it does not know (rollback) |
| `notifications` import table CHECKs | not added | tie `import_*` to `import_finished` | same |
| `member_project_grants` | `(workspace_id, user_id)` FK to memberships; index `(workspace_id, user_id)` | FK to users; index `(user_id)` | fork scoping; index is only speed |
| `chat_messages.body` CHECK (Postgres) | ≤ 40,000 | ≤ 4,000 | fork is looser (instance limit) |
| `page_files_scope_immutable` | `blob_id` may change | immutable | fork page file versions |
| SQLite `chat_message_max_chars`, `image_proxy_fetches` | `INTEGER` | `BIGINT` | same affinity |

### Migration history (the 0061 split) — how S1 handles it
The histories differ from 0061 on (same numbers, other files). S0 does not change that. The Go fork branch must
**replace upstream's `apps/server/migrations/` with this fork's directory** (all files, incl. `postgres/` and the
two bridge migrations). Go validates `schema_migrations` with the same checksum as Rust, so it accepts the
production history as is (checked: `migrate status` on a production copy = only the two bridge versions pending).
- Go's catalog allows 4-digit versions only up to `0099` (`lastSequentialVersion = 99` in
  `server/internal/platform/db/migrate.go`); the fork has `0100_github_comment_sync`. Set it to **100** (as
  `crates/platform/build.rs` `LAST_SEQUENTIAL_VERSION`).
- Never take an upstream migration file as is. A later upstream Go migration gets a new timestamp version in the
  fork, and its SQL must fit the fork schema (see the table above).

### What S1 must know (code, not schema)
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

### Verification (2026-12-06, production copy, no network)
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
