# Go port (branch `go-port`)

Hand-over for every session of the port. Read this file first, then the study
`/root/ops/upstream-check/reports/2026-12-06-go-rewrite-study.md` (sections 1–4).

## Facts

- Decision 2026-12-06 (David Dusi): "start the Go port on a branch, so we're prepared". Coordinator: Jean session
  a249c63d. Long-lived branch: 3–4 weeks, many sessions. Nothing from it is deployed before the cutover decision.
- Branch base: `main` `a319ab14c` (= production `e1622cbf` + docs).
- Upstream Go import: `9672de12a`, a path checkout (no merge) of upstream/main **`2de83b163`** (rewrite `ef3cbaad7`
  "feat(server): rewrite the server in Go (#205)" + one mail fix). This is the **upstream sync point**.
  2026-12-11: synced to upstream **`051fba0fa`** (branch upstream-1211-databases-scale: databases at scale #211/#212,
  the mail SPF note; the 12-08 commits were ported before). Diff later syncs from `051fba0fa`.
  Commits taken one by one after it (by `git show <sha> | git apply -3`, not a range): 82bb3145, cb1cf34f,
  532ac66e, 5de2f9fe (fork form), af12e7d9, 928c5e11, e925d126, 41c8a339, and 2026-12-14 the search 95ee425f +
  e21868fd (branch upstream-1214-search). A later range sync from `051fba0fa` must skip their hunks.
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
git diff 051fba0fa upstream/main -- server go.mod go.sum apps/web/embed.go apps/web/embed_none.go \
  packages/api/embed.go apps/server/migrations/embed.go | git apply -3
# Never take upstream migration files: port an upstream migration as a new fork timestamp migration (lessons.md).
# Write the new sync point here and in the commit message.
```

## Rules for the whole port

1. Every fork feature keeps the same routes, JSON, status codes, MCP tool names and input schemas, OAuth/OIDC
   issuers (base origin, the orbit-hooks MCP host `ORBIT_PUBLIC_MCP_URL`, the app host `ORBIT_PUBLIC_APP_URL`) and
   the sidecar (`apps/agent`) internal API contracts. The diffharness (Rust fork = A, Go fork = B, one DB) is the judge.
2. Upstream server commits after `ef3cbaad7` come in as Go directly on this branch (sync above).
3. (Ended with the Rust removal, 2026-12-16.) During the port, a server feature that landed on `main` (Rust) was
   also ported to Go here; `scripts/go-port-ledger` tracked the open commits (removed with the Rust sources). See
   "Ported twice" below.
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
| S0 | Schema bridge in the Rust fork (branch `go-schema-bridge`): upstream's missing tables/columns, `users.pronouns`, `member_project_grants.workspace_id` fill rule, `notifications.github_actor_login` | 2 | **done** 2026-12-06 (`50980a4aa`, merged into go-port and into `main` as `b1933fe80`; its deploy image was building on 2026-12-06 20:30 UTC); notes below "S0 schema bridge" |
| S1 | Go server on the branch, our migrations, fork `ORBIT_*` settings, web dist + `orbit-build.json` revision, start on fresh DB and prod copy | 2 | **done 2026-12-06** (S1 + S1b, see "S1b results") |
| S2 | Platform deltas (F11): S3/tiered storage parity on our settings, log path redaction, rate limits, security/frame headers, update check off | 2 | **done** (S2c merged, round 3: image built, runbook) |
| S3 | Push (F8): `push_devices`, `/push/devices`, `/push/badge`, APNs sandbox (`APNSConfig.Sandbox` is parsed) | 2 | **done** (round 1) |
| S4 | Shared-code deltas (F12, F10) and the fork edits of ported features | 4–5 | **done** (S4c merged, round 3) |
| S5 | Drive family (F5) | 5–6 | **done** (S5c merged, round 3) |
| S6 | Support desk (F6), Apps + OIDC + app host sign-in (F7), GitHub sync + label rules (F9) | 4–5 | **done** (round 2) |
| S7 | Donna core (F1), sandbox/egress (F2), routines (F4) | 9–12 | **done** (S7c merged 2026-12-07) |
| S8 | External agents (F3) + fork MCP `tools.json` (switched to the fork's list) | 2 | **done** (S8c merged, round 3) |
| S9 | Tests: harness Rust fork vs Go fork, `routes`, MCP sweep, `apps/agent` tests against Go, web e2e, iPhone on a test instance, Jean bridge live check | 4–5 | **done** 2026-12-07 (see "Merge of S7c and S9 end-to-end") |
| S10 | Soak 1 week on nightly prod copies, then cutover (`Dockerfile.go` → `Dockerfile`, remove Rust) | 1 week + 2 | **done 2026-12-07**: user chose to switch at once after the first CLEAN soak; production runs Go `6cddef70` since 11:25:38 UTC (see "Cutover (S10)"); Rust sources removed 2026-12-16 (commit `10d143046`: `apps/server/src`, `apps/server/tests`, `crates/`, Cargo files, `rust-toolchain.toml`, `.cargo/`, the ledger; `apps/server/migrations` stays) |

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
- S1b: `platform/files/upload.go` (blob references: `page_file_versions`, `workspace_logos`, `file_preview_outputs`;
  admin delete spares workspace logos), `tasks/records.go` + `tasks/social_notifications.go` +
  `tokenapi/notifications.go` (nullable `actor_user_id`, `actor_github_login`, fork kinds `task_commented` /
  `task_status_changed`), `chat/blocks.go` + new `chat/fork_ui.go` (the agent's `ui` card block: stored, read,
  written; checks and clicks are S7/S8), new `app/fork_upstream_only.go` + `registerUpstreamOnly` in 7 mount files +
  `production.go` + `mount_publicapi_mail.go` (mail, importers, import people, custom pages off; no `mail.*`
  schedules), new `apitokens/fork_scopes.go` (scope constants only), `app/openapi_test.go` (per-area
  `openapi_pending_<area>.txt`, `openapi_extra.txt`), new `mcp/tools_fork.json` (reference, not embedded).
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

| Rust commit on `main` | Go side |
|---|---|
| `50980a4aa` S0 schema bridge (Rust: GitHub notices write `github_actor_login`, blob reconcile counts `mail_*`) | merged into go-port; Go already writes `github_actor_login` and counts `mail_*`; fork blob tables added in S1b. Ledger: done. |
| `779ea755a` chat: a lone token mark in Slack-style webhook text no longer repeats the text before it (a port of upstream's Go fix) | Go already has it (`chat/blocks.go` `restoreTokens`, from upstream); `main` merged into go-port 2026-12-07. Ledger: done. |

## S1b results (2026-12-06)

Done on `go-port` (S0 merged, then the Go-side musts of S0):

| Item | Result |
|---|---|
| Merge | `go-schema-bridge` (`50980a4aa`) merged; `.ai/go-port.md` = both sides' notes. |
| Blob references | Go counts `page_file_versions`, `workspace_logos`, `file_preview_outputs` (13 tables = Rust `BLOB_REFERENCE_COUNT`; `file_previews.source_blob_id` is CASCADE and not counted, as Rust; Drive uses `drive_blobs`). Admin "delete file" spares workspace logos. |
| Notifications | `actor_user_id` nullable + `actor_github_login` in the web and token API records; `task_commented`, `task_status_changed` visible as task notices in the token API. Push inbox still skips NULL-actor rows (S3). |
| Chat blocks | `ui` card block read/stored/written as Rust (`chat/fork_ui.go`); payloads still cannot post it. |
| Mail, importers off | mail (web, transport, SMTP listener 2525), Asana/Linear/Trello/Obsidian/Orbit importers, import people, custom pages are not mounted (`registerUpstreamOnly`); no `mail.*` schedules (only Rust-known schedule kinds are created); no mail in public API/MCP. `notion.cleanup` runs only the Notion step, as Rust. |
| Permissions | `policy` = our 27 permissions in our order (7 fork ones; `mail.manage`, `workspace.export_personal` not published), our grantable rule. |
| MCP | `mcp/tools_fork.json` = the Rust fork's `tools/list` (130 tools; 9 `drive_*` not in Go; 41 differ; 54 Go-only). Not embedded yet (S8). |
| OpenAPI test | 91 operations of our contract that Go lacks, split per area (`openapi_pending_<area>.txt`: S3 4, S4 17, S5 51, S6 15, S7 4); 79 Go routes our contract lacks, split per area (`openapi_extra_<area>.txt`: S2 7, S3 6, S4 66, of which 37 public mail routes that answer 404 with mail off). |
| Fresh DB, clean (no scratch patch) | 149 migrations (version `20261206185312`), ready 200, schedules = the 5 Rust kinds; setup 201, workspace, **project 201** (S0 trigger fills `member_project_grants.workspace_id`), task 201, notifications 200, mail route 404. |
| Production copy, clean, netns | Go applied the 2 bridge migrations itself (147 → 149 rows), started, ready 200; schedules stay the 7 production kinds (no `mail.*`). GET sweep as the owner (3 workspaces): **130 OK, 35 not OK** — 0 × 5xx from code (was 2: `chat/threads`, `notifications`); 1 × 500 `admin/backups` (no network, expected); 26 × 404 fork routes not ported (`drive/*`, `home-layout`, `logo`, `chat/upload-limit`, `push/badge`, `billing`, `integrations/github/user/callback`); 8 × 400 (7 need query parameters, 1 GitHub manifest callback). Production mode + our web build: `/`, `/tasks`, `/orbit-build.json` 200, CSP hash equal, RSS 89 MB. Log: only "could not reach S3" (netns) and "recording the bucket of the attachment files failed" (S2: the files bucket record). Copy deleted. |
| `go test ./server/...` baseline (SQLite) | First run: 67 packages ok, 4 failed: `app` (wiring: mail jobs/importer steps; 79 extra routes), `databases` (replays upstream migration 0089, not ours), `linear` (importer notice kind not in our CHECK), `policy` (our permission table); plus `platform/db` (catalog tests: 0100, destructive 0021/0076) in the targeted run. All fixed or skipped with a `Fork:` reason (2 skips: `linear` import notice, `databases` filter migration 0089), `workspaces` role test adapted. Second full run (`go test -p 2 ./server/...`, SQLite): **71 packages ok, 0 failed**; `app` again after the extra-list split: ok. Postgres baseline not run yet (S2 first task). |
| Build | `go build ./server/...` + `go vet` of the touched packages clean; one full `go test` ≈ 155 s of package time (with `-p 2`), most of the 1,511 s wall time was the wait for the shared lock behind a Rust image build. |

## Parallel work (from S1b on)

Seven area branches run at the same time, each off `go-port` (create the branch from `go-port` HEAD, not from
`main`). A merge session merges them back into `go-port` one by one (build + `go test ./server/...` + harness after
each). The plan stays in this file; an area writes its notes to `.ai/go-port/<area>.md` (its own file), never to this
file. The merge session folds those notes in here.

### Ownership map (who may edit which existing file)

An area edits **existing** files only in the packages it owns. In any other package it may only **add new files**
named `fork_<area>_*.go` (for example `server/internal/chat/fork_s5_drive_files.go`) and register them through its
own mount file. A needed change in a file someone else owns goes to the owner as a note in your `.ai/go-port/<area>.md`
("needs from S4: …"), not into the file.

| Area (branch) | Owns (existing files it may edit) | Adds | Never edits |
|---|---|---|---|
| S2 platform (`go-port-s2-platform`) | `platform/*` (incl. `files`, `objectstorage`, `config`, `backup`, `jobs`), `httpx`, `webapp`, `workspacestorage`, `admin`, `cmd/orbit/*`, `app/app.go`, `app/mount.go`, `app/production.go`, `app/health.go`, `app/fork_upstream_only.go`, `app/*_test.go` | `app/mount_s2_*.go`, `hooks/zz_s2.go` | other domains |
| S3 push (`go-port-s3-push`) | `push/*`, `app/mount_push.go` | new files as needed | `tasks` (notification rows), `chat` |
| S4 shared (`go-port-s4-shared`) | `policy`, `tasks`, `workspaces`, `pages`, `pagecomments`, `chat` (all files except `files.go`, `routes_files.go`), `tokenapi`, `publicapi`, `identity`, `access`, `views`, `webhooks`, `teamspaces`, `realtime`, `live`, `collab`, `notion`, `attachments`, `audit`, `session` | `improvements`, `homelayout` (new), `mcp/fork_s4_*.go`, `app/mount_s4_*.go`, `hooks/zz_s4.go` | `databases`, `pagefiles`, `push`, `github`, `oauth`, `mcp` core |
| S5 drive (`go-port-s5-drive`) | `pagefiles`, `chat/files.go`, `chat/routes_files.go`, `imageproxy`, `linkpreview` | `drive`, `previews`, `fileparse`, `xlsxpatch` (new), `chat/fork_s5_*.go`, `tokenapi/fork_s5_*.go`, `mcp/fork_s5_drive_tools.go`, `cmd/orbit/fork_drive.go`, `app/mount_s5_*.go`, `hooks/zz_s5.go` | `platform/files` (ask S2), `mcp` core |
| S6 support/apps/github (`go-port-s6-support-apps-github`) | `github`, `oauth`, `integrations`, `smtpclient`, `mailer` | `support`, `apps`, `appsoidc`, `labelrules` (new), `tasks/fork_s6_*.go`, `app/mount_s6_*.go`, `hooks/zz_s6.go` | `push`, `mcp` core |
| S7 Donna (`go-port-s7-donna`) | `databases` | `agent/…` (core, sandbox, egress, integrations, skills, memory), `scheduled` (new), `chat/fork_s7_*.go`, `app/mount_s7_*.go`, `hooks/zz_s7.go`, `cmd/orbit/fork_s7_*.go` | `agent/external` (S8), `mcp` core |
| S8 external agents + MCP + tokens (`go-port-s8-external`) | `mcp/*` (core, `tools.go`, `tools.json`, transport), `apitokens` | `agent/external` (new), `chat/fork_s8_*.go`, `app/mount_s8_*.go`, `hooks/zz_s8.go` | `agent` core (S7) |

Shared rules for all areas:
- `packages/api/src/generated/openapi.json` is the Rust fork's contract: never edit it. Each area deletes the lines of
  its routes from its own `server/internal/app/openapi_pending_<area>.txt` as they land (the test fails while a
  served route is still listed). Go routes that our contract lacks are listed per area in
  `openapi_extra_<area>.txt` (S2 admin, S3 push, S4 the rest): unregister each one or keep it with a reason in your
  notes, then delete its line. A new permission goes into `policy` (S4) by note.
- No migration. If an area needs a schema change, stop and write it in your notes: it must ship in Rust first (rule 6).
- Every Rust job kind must have a Go handler before the cutover (Go fails an unknown kind permanently). Production
  job kinds: `agent.sign_in_notices` (S7), `backup.scheduled`, `integrity.weekly`, `workspace.retention`,
  `notion.cleanup`, `docs.search_text` (Go has them), `drive.maintenance`, `file.preview`, `file.preview.backfill`
  (S5), `github.comment` (S6), `support.send` (S6), `webhook.deliver`, `workspace.export` (Go has them; S4 checks
  them), plus the agent kinds of `apps/server/src/agent/jobs.rs` and `scheduled/` (S7).
- Ports per area: S2 4760–4764, S3 4765–4769, S4 4770–4774, S5 4775–4779, S6 4780–4784, S7 4785–4789, S8 4790–4794.
- Harness: A = the Rust fork with S0: `docker create orbit:b1933fe` (or a newer `main` image), `docker cp <id>:/orbit
  /tmp/<area>/rust-orbit`; B = your Go build. Write fork scenarios as
  `server/tools/diffharness/scenarios/fork-<area>-*.json` (hand-written or `diffh record` against Rust). A scenario
  counts only after it replays clean Rust vs Rust; then it must replay clean Rust vs Go. Base DB: a fresh DB made by
  the Rust binary (`seed`, development mode) or a production copy with the S0 migrations applied by the Rust
  binary (`migrate run`), always inside `unshare -n` (rule 7).
- Tests: `orbit-build go test ./server/internal/<your packages>/...` on SQLite, then the same with
  `ORBIT_TEST_POSTGRES_URL=postgres://orbit:orbit@127.0.0.1:15432/orbit`. Port the Rust tests of your feature that
  check business rules (not the ones the harness covers better). `gofmt -l server` empty; `go vet` your packages.
- Build through `orbit-build` (shared lock; a Rust image build can hold it 30–90 min: start long builds with
  `nohup … & disown` and poll). Disk: stop under 8 GB free. Production read-only; no Donna from a copy; commit on your
  branch, no push, merge or deploy.

### Parallel briefs (round 1: sent and done; Round 2 briefs below "Round 2")

Every brief starts with the same frame (send it with the brief):

> Go port, area **<AREA>**. Make a worktree branch `<BRANCH>` from `go-port` HEAD (not from `main`). Read first:
> `AGENTS.md`, `.ai/lessons.md`, then `.ai/go-port.md` (Rules, "Parallel work": ownership map and shared rules, and
> this brief). Edit existing files only in the packages your area owns; elsewhere add `fork_<area>_*.go` files.
> Notes, needs from other areas and results go to `.ai/go-port/<area>.md`. Done = your routes/tools/jobs served by
> Go, your `openapi_pending_<area>.txt` empty, your fork scenarios clean Rust vs Rust and Rust vs Go, your package
> tests green on SQLite and Postgres, `go build ./server/...` and the `app` tests green. Commit on your branch; no
> push, merge or deploy. End with: what is ported, scenario results, tests, what is left.

#### S2 platform — `go-port-s2-platform`
- Goal: F11 and the server frame. (1) **Storage tier parity first**: prove that Go picks the same active tier,
  bucket and `workspace_storage` behavior as Rust on our settings (`instance_settings.s3_*` and the S0-filled
  `files_s3_*`, tiered/fake S3), before any networked run on production data; test with a local S3 (RustFS image,
  see lessons) and a production copy in `unshare -n`. (2) Log path redaction (secret path parts in request logs), rate
  limits, security headers, frame rules and CSP as Rust (incl. the app host and hooks host variants). (3)
  `ORBIT_UPDATE_CHECK` off by default for the fork. (4) CLI parity for `config`, `migrate`, `backup`, `attachments`,
  `db`, `root`, `setup-token`, `recovery-link`, `seed` (S4 adds `improvements`/`pages`, S5 `drive`, S7
  `egress-proxy`). (5) Startup order and services as `apps/server/src/app.rs` (ownership lock, schedules: Go must
  create no schedule kind that Rust lacks; fix "recording the bucket of the attachment files failed" on our settings).
  (6) The 7 admin routes of `openapi_extra_s2_platform.txt` (settings for sign-in providers, OIDC provision, custom
  pages, alerts, update): unregister or keep with a reason. Keep `go test ./server/internal/app/` green.
- Rust sources: `crates/platform/src/{files,http,config.rs,backup*,jobs,integrity.rs,observability.rs}`,
  `apps/server/src/{object_storage.rs,static_assets.rs,metrics.rs,cli.rs,app.rs,cluster.rs,router.rs}`.
- Go target: `platform/*`, `httpx`, `webapp`, `workspacestorage`, `admin`, `cmd/orbit`, `app/{app,mount,production,health}.go`.
- Harness: `diffh routes` (both servers, our openapi.json): status and `code` equal for every route; upstream
  `w5-*` config/CLI scenarios and `d10-cli-compare.sh` adapted to our CLI; a fork scenario that compares response
  headers (CSP, frame, security) on `/`, `/api/v1/…`, the hooks and app hosts.
- Tests: `platform/files` tier tests on SQLite + Postgres with a fake S3; config tests; app tests.

#### S3 push — `go-port-s3-push`
- Goal: F8, our iPhone push contract: `push_devices` (one table), `GET/POST/DELETE /api/v1/push/devices`,
  `POST /api/v1/push/badge`, the APNs sandbox host (`config.APNSConfig.Sandbox`), the badge count, the default topic.
  The inbox push must handle notices without an Orbit actor (`actor_user_id` NULL: support mail, GitHub; today
  `push/inbox.go` inner-joins users and skips them) and our kinds `task_commented`, `task_status_changed`. Upstream's
  `apns_devices`/`fcm_devices` routes are not in our contract: unregister them (they must answer as Rust does) and
  empty `openapi_extra_s3_push.txt`.
- Rust sources: `apps/server/src/push/*` (`mod.rs`, `apns.rs`, `badge.rs`, routes), the push calls in chat/tasks.
- Go target: `push/*`, `app/mount_push.go`. Chat mention pushes are sent from `chat` (S4): agree the hook by note.
- Harness: upstream `d6-push.json` (APNs stand-in) adapted to our routes; a fork scenario: register a device, a
  mention, a task assignment, a GitHub notice with NULL actor, a badge call; compare the payloads that the APNs
  stand-in receives (Rust vs Go) and the `push_devices` rows.
- Tests: push package tests (payloads, badge, device limit 20, sandbox host).

#### S4 shared — `go-port-s4-shared`
- Goal: F10 + F12: the 17 routes of `openapi_pending_s4_shared.txt` (conversation delete + deletion status, message
  actions, chat webhook read, home layout, workspace logo, member suspension, task followers, task↔doc links, page
  linked tasks), chat hidden members, "Suggest a change" (`improvements`, incl. CLI `improvements`), page markdown
  repair (+ CLI `pages`), and every fork edit in shared code that the harness finds (tasks, workspaces, token API,
  public API, chat, auth routes, workspace routes). JSON parity: the notification record must match ours exactly
  (`actor_user_id` nullable, `actor_github_login`; Go's extra fields `import_*`, `github_actor_login`,
  `task_status_*` must not appear unless Rust sends them). Fix the 4 auth-order differences (fork 400 vs Go 401 on
  `passkeys/register/start`, `two-factor/disable`, `two-factor/recovery-codes`, `two-factor/totp/setup`). Own
  `openapi_extra_s4_shared.txt` (66 Go routes our contract lacks: public mail 37, public teamspaces/exports/docs
  extras, provider sign-in, passkey app sign-in, connected accounts, billing trial): unregister each or record why it
  stays. Personal export (`workspace.export_personal` is not our permission any more): match Rust.
- Rust sources: `apps/server/src/{workspace_routes.rs,task_routes.rs,page_routes.rs,improvements.rs,
  page_markdown_repair.rs,token_api*,public_api*,auth_routes*,chat_routes/*}` (not `files.rs`),
  `repositories/{tasks.rs,workspaces.rs,chat/*,…}`, `mcp/{docs,setup,time}.rs` (as `mcp/fork_s4_*.go`).
- Go target: the packages S4 owns (map), new `improvements`, `homelayout`.
- Harness: upstream hand/recorded scenarios of tasks, workspaces, chat, pages, token API, replayed Rust fork vs Go
  fork on one base DB (every difference is either a fork edit to port or a Rust-only fix); fork scenarios for each
  F10 feature; `diffh routes` for the auth-order cases.
- Tests: the packages' Go tests (SQLite + Postgres) plus new tests for followers, linked docs, suspension, logo.

#### S5 drive — `go-port-s5-drive`
- Goal: F5, the 51 routes of `openapi_pending_s5_drive.txt` (Drive nodes, folders, uploads, downloads, search,
  trash, shares + public shares, page Drive files and page file versions, chat files from Drive, chat upload limit,
  previews), the 9 MCP tools `drive_*` (definitions in `server/internal/mcp/tools_fork.json`; handlers in
  `mcp/fork_s5_drive_tools.go`, token API in `tokenapi/fork_s5_*.go`; scopes `apitokens.DriveRead/DriveWrite`
  exist as constants, S8 adds their rules), the jobs `drive.maintenance`, `file.preview`, `file.preview.backfill`,
  previews/transcode with `ORBIT_MEDIA_*`, file parse, xlsx patch, the wellrox import and CLI `drive`.
- Rust sources: `apps/server/src/{drive.rs,drive_routes.rs,drive_content_routes.rs,drive_share_routes.rs,
  drive_import.rs,previews/*,file_parse.rs,xlsx_patch.rs,file_content.rs,mcp_drive.rs,page_drive_routes.rs,
  page_file_routes.rs,chat_routes/files.rs}`, `repositories/{drive*,chat/files.rs}`; tables `drive_*`,
  `chat_drive_files`, `file_previews`, `file_preview_outputs`, `page_file_versions`.
- Go target: new `drive`, `previews`, `fileparse`, `xlsxpatch`; owned `pagefiles`, `chat/files.go`,
  `chat/routes_files.go`. Blob storage through `platform/files` (S2 owns: ask by note).
- Harness: fork scenarios per route group (multipart uploads, Range downloads, shares with and without a session,
  previews with a stand-in for the media sandbox, MCP `drive_*` calls); a local S3 (RustFS) for blob parity.
- Tests: drive tree rules (move into own subtree, names, trash, 30-day purge), quotas, previews, xlsx patch.
  Likely 2–3 sessions on this branch, in that order: Drive core + shares → page/chat files + MCP → previews + import.

#### S6 support, apps, GitHub — `go-port-s6-support-apps-github`
- Goal: F6, F7, F9: the 15 routes of `openapi_pending_s6_support_apps_github.txt` (support mailbox per project,
  support messages, task support thread, `POST /hooks/support/{mailbox_id}/{secret}`, label rules + settings), the
  `support.send` and `github.comment` jobs, Apps (`/api/v1/…/apps` routes, not in OpenAPI: register undocumented),
  Apps OIDC (`/.well-known/openid-configuration` on every host Rust serves it, JWKS, `oidc_signing_keys`,
  `app_oidc_codes/tokens`), "Sign in with Orbit" from the app host (`ORBIT_PUBLIC_APP_URL`), the OAuth issuer on the
  MCP host (`ORBIT_PUBLIC_MCP_URL`) and the hooks host (`ORBIT_PUBLIC_HOOKS_URL`), GitHub comment sync, GitHub task
  labels. Support notices write notifications with a NULL actor.
- Rust sources: `apps/server/src/{support/*,support_routes.rs,apps/*,oauth.rs,github_comments.rs,github/*,
  label_rule_routes.rs}`, `repositories/{support.rs,label_rules*,github*}`.
- Go target: new `support`, `apps`, `appsoidc`, `labelrules`; owned `github`, `oauth`, `integrations`,
  `smtpclient`, `mailer`; task hooks as `tasks/fork_s6_*.go`. Host-specific headers: ask S2 by note.
- Harness: upstream `d1b-oauth.json` replayed fork vs fork (issuers on 3 hosts); fork scenarios: support inbound
  hook (signed secret, threading by Message-ID) and reply (SMTP stand-in: compare the sent message), apps OIDC code
  flow + userinfo, label rules applied on task create, GitHub comment sync with upstream's demo GitHub
  (`d10-github-prep.sh`).
- Tests: Message-ID threading, OIDC token/ID token signing and expiry, label rule matching, comment sync mapping.

#### S7 Donna — `go-port-s7-donna`
- Goal: F1, F2, F4: the sidecar internal API (`/api/internal/agent/*`, ~22 routes, undocumented) and the
  `/api/v1/…/agent*` routes (~25, undocumented), the 4 database agent routes of `openapi_pending_s7_donna.txt`,
  profiles, settings, memory, skills + skill packages, integrations + agent MCP OAuth, Shopify, GraphQL, task runs,
  jobs, trash, credentials, ChatGPT login, webhook bots, agent cards (`chat/fork_ui.go` has the `ui` block: add its
  checks and clicks), sandbox + egress proxy (CLI `egress-proxy`) + usage limits, routines and scheduled messages,
  job `agent.sign_in_notices` and every kind of `agent/jobs.rs` and `scheduled/`. The sidecar (`apps/agent`) must
  work against Go unchanged: its JSON contract is the judge.
- Rust sources: `apps/server/src/agent/*` except `external*.rs`, `presence.rs`; `agent_scope.rs`,
  `database_routes/agent.rs`, `scheduled/*`; settings `ORBIT_AGENT_*`.
- Go target: new `agent/…`, `scheduled`; owned `databases`; chat hooks as `chat/fork_s7_*.go`.
- Harness: record the sidecar's traffic against Rust with `diffh record` (sidecar pointed at the recording proxy, a
  mock model; never a real Donna run and never from a production copy), replay Rust vs Go; `apps/agent` tests
  (`npm test` with Node 24, see lessons) against a Go server.
- Tests: scope rules (`agent_scope.rs`), memory, skills package parsing, routine schedule math, sandbox key checks.
  Likely 3 sessions on this branch: internal API + profiles/settings/memory → integrations/skills/MCP OAuth →
  sandbox/egress/routines.

#### S8 external agents, MCP, tokens — `go-port-s8-external`
- Goal: F3 and the MCP/token frame. (1) Switch `mcp/tools.json` to our tool list: `tools_fork.json` (130 tools from
  the Rust fork's `tools/list`, generated by `/root/ops/go-port/s1-scripts/gen_fork_tools.py`) + the 5 external-agent
  tools (`wait_for_messages`, `send_message`, `set_status`, `upload_file`, `get_message_file`, listed for `orb_agent_`
  tokens only); 41 tools differ from upstream's definitions (scopes/descriptions); upstream-only tools (mail …) leave
  the list. Handlers of other areas (`drive_*` S5, docs/setup/time S4) come as `mcp/fork_<area>_*.go`: keep the
  "every tool has a handler" test green with a temporary stub list that those areas shrink. (2) `apitokens`: our
  scopes `tasks:manage`, `docs:manage`, `drive:read`, `drive:write` (constants exist), their rules, token creation
  validation, OAuth grant scopes. (3) External agents: `orb_agent_` tokens on `/mcp` (also on the MCP host), files
  send/receive, cards, LogicPair push (`ORBIT_AGENT_PUSH_ALLOW_LOCAL`), presence, access lists, the Jean bridge
  tools. Agent core tables (profiles, bot users) are S7's: read them in `agent/external` and note what to unify.
- Rust sources: `apps/server/src/{mcp.rs,mcp/*,agent/external.rs,agent/external_files.rs,agent/external_push.rs,
  agent/presence.rs,agent/handle.rs}`, `repositories/api_tokens.rs`; migrations `20261118180902`,
  `20261119125533`, `20261202143046`, `20261206073755`.
- Go target: owned `mcp/*`, `apitokens`; new `agent/external`.
- Harness: upstream `d8b-mcp-tools.json` regenerated for our list (`tools/list` byte-equal Rust vs Go for each scope
  and for an agent token), fork scenarios for the 5 external tools and the push to a local stand-in.
- Tests: scope matrix (which tool for which scope), agent token auth, file size limits, presence expiry.

### Open items

- Storage tier parity on our settings: proven by S2 (test `objectstorage.TestForkProductionSettingsKeepFilesOnDisk`,
  production copy in a netns). Rule 7 stays: never run Go or Rust on a production copy with network and the real key.
- `ORBIT_UPDATE_CHECK`: off unless `=true` (S2). Rust refuses this variable: never put it in production's env file
  and never pass it to a harness run (both sides get the same env).
- `Dockerfile.go` not built; build it at S9/S10 with the limited builder.
- The 41 MCP tools whose definition differs from upstream's (mostly our `tasks:manage`/`docs:manage` scopes) and the
  5 external-agent tools that `tools_fork.json` lacks (they show only for `orb_agent_` tokens): S8.

## Merge round 1 (2026-12-06)

The seven area branches of run 1 are merged into `go-port`, in this order, with a full check after each merge
(`go build ./server/...`, `gofmt`, `go vet ./server/...`, `go test -p 2 ./server/...` on SQLite, and `diffh routes`:
Rust `orbit:b1933fe` = A, Go = B, a fresh DB made by the Rust binary's `seed`). Area notes stay in
`.ai/go-port/<area>.md` (what each area ported, its scenarios and results); this section has the merge results and the
open work.

| Merge | Commit | Conflicts / breakage fixed at the merge | Tests (SQLite) | `diffh routes` (609 ops) |
|---|---|---|---|---|
| before | `a9aec5c5f` | — | 71 ok | 514 same, 8 differ, 87 not ported |
| S2 platform | `e35841922` | none | 71 ok | 514 / 8 / 87 |
| S3 push | `00561d655` | none | 71 ok | 518 / 8 / 83 |
| S8 external, MCP, tokens | `5608a1f7d` | none | 73 ok | 518 / 8 / 83 |
| S4 shared | `7c0bd2f8e` + `c5e30da2a` | `publicapi/mail_test.go` (both skipped mail); `tokenapi.need()`: the public API authorizes with the write scope and checks the manage scope itself, MCP with the manage scope (4 public API tests); importer tests see S4's follower notices (importers off: allowed) | 77 ok after the fix | 539 / 2 / 68 |
| S6 support, apps, GitHub | `7b817ad51` | `tasks/core_write.go` (followers + label rules), `tasks/social_comments.go` (followers + GitHub comment queue + S4's `recordWrite`) | 76 ok | 554 / 2 / 53 |
| S5 Drive (run 1) | `2751f4c5b` | `diffharness/config.json`; `mcp`: 8 `drive_*` names out of S8's `pendingTools` (`drive_read` stays), `result()` passes `driveToolResult` through | (check rerun below) | 595 / 3 / 11 |
| cross-area part 1 | `f1acc4d1b` | see "Cross-area items done" | | |
| S7 Donna (part 1) | `d982c0424` + `87b2beee4` + `c433e9973` | duplicate code: S7 and S8 both ported `check_ui` (kept S8's `CheckUI`, sorted keys), S4 and S7 both `sent_agent_actions` (kept S7's); `collab/doc` converter version test (the fork schema gives the Rust fork's value `8089829563338177212`, which production rows carry) | 77 ok (+1 fixed) | **599 same, 3 differ, 7 not ported** |

Final run on the merged head (`c433e9973`): `go test -count=1 -p 2 ./server/...` **SQLite 78 packages ok, 0 failed; Postgres (`ORBIT_TEST_POSTGRES_URL`, dev Postgres 15432) 78 packages ok, 0 failed**; `gofmt -l server` empty; `go vet ./server/...` clean.

Routes left: 7 not ported (S5: chat Drive files, file content, preview routes), 3 differ: `POST …/chat/files/drive`
(S5, 405), and 2 page file version routes where Rust's path extractor answers a plain-text 400 (S5 kept on purpose).

### Cross-area items done in the merge session

| Need (from → owner) | Done | Files |
|---|---|---|
| S8 → S4 **security**: agent card in the token API | docs list/get/search, link titles, doc create (parent / private / teamspace, default teamspace named) and update, every database method (14) + create refused, chat search (SQL `ConversationSQL("c")` + conversation check). Test `publicapi/fork_agent_card_test.go` | `tokenapi/fork_agent_docs.go`, `docs.go`, `doc_actions.go`, `databases.go`, `chat.go`; `chat/search.go` (`SearchInput.AgentSQL`) |
| S8 → S4: online agents in the live hello frame | `chat.SetOnlineAgents` (setter, no import cycle), set from `external.OnlineAgents` | `chat/fork_online_agents.go`, `chat/socket.go`, `app/mount_mcp.go` |
| S6 → S8: OAuth on the MCP host | MCP checks OAuth tokens with `AuthenticateRequest` (a token works only on the host it was issued for); the MCP mount's `oauth.State` has the MCP origin | `mcp/mcp.go`, `app/mount_mcp.go` |
| S5 → S8: Drive tools | `drive_*` handlers registered (8), `driveToolResult` passed through | `mcp/fork_agents.go`, `mcp/calls.go` |
| S3 → S4: badge pushes | `hooks.PushBadgeChanged(actor)` after mark-read / mark-all-read and after every chat write (`publish`) | `tasks/routes_social.go`, `chat/routes.go` |
| S5 → S4: chat file record | `drive_node_id`, `preview` (always present, null) in Rust's order | `chat/types.go` |
| S5 → S4: fork blocknote schema | `collab/doc/blocknote-schema.json` = `apps/server/src/collab/blocknote-schema.json` (driveFile) | `collab/doc/` |
| S5/S4: DM delete purges its Drive folders | `chat.SetChatDrivePurge(drive.PurgeChatFolders)`; objects go with the hourly `drive.maintenance` | `app/mount_s5_drive.go` |
| S7 → S4: agent inputs | `RecordAgentInput` in `SendMessage`'s transaction; send body `page_context` (Rust's enums, `deny_unknown_fields`, title cleaned, `item: null` kept); `TypedByPerson` = no `orbit-agent.` token | `chat/messages.go`, `chat/routes_messages.go`, `chat/fork_page_context.go` |
| S7 → S4: card clicks | `QueueAgentAction` before the integration path, form `values` | `chat/routes_interactions.go` |
| S7 → S2: schedule | `agent.sign_in_notices` every 6 h (`drive.maintenance` is ensured by S5's mount) | `app/production.go` |
| S6 → S4: `apps.RevokeMember` on leave | already done by S4 (`workspaces/fork.go revokeAppSignIns`, same SQL) | — |
| S2 for S6/S7/S5 (origin, body limit, redaction, timeouts, rate classes, app host) | already done in S2's run (see `.ai/go-port/s2-platform.md`) | — |
| S4: auth order 400 vs 401 | already done in S4's run (`diffh routes`: same) | — |

## Round 2 (open work, by area)

Status per area after run 1 (details in `.ai/go-port/<area>.md`): S2 done except the items below; S3 done; S4 run 1
done (17 routes, records, public API, auth); S5 ~60 % (core, shares, pages; chat files, parse, previews, import
open); S6 done except GitHub details; S7 part 1 (internal API, settings, memory, scope, cards, task-run queue); S8
done except the card REST routes and the cross items.

| Area | Item | Files / where | Source of the need |
|---|---|---|---|
| S2b | Downloads: stored media type, inline only `INLINE_IMAGE_TYPES` (Rust `download_metadata`); one name-based type detection for uploads too (`fork_s6_media.go`, CSV) | `platform/files` | S4, S5, S8 |
| S2b | An unreadable `ORBIT_APNS_KEY_FILE` logs and starts with APNs off (Rust), not a config error | `platform/config`, `app/mount_push.go` | S3 |
| S2b | Re-run the header scenario (`fork-s2-headers.sh`) and S5/S6 scenarios on the merged head: CSP and `/oauth/userinfo` Origin rule, public Drive share rate class (`rate_limit_windows` row) | `httpx` | S4, S5, S6 |
| S2b | Guard test: every Rust job kind has a Go handler (list from production `jobs`/`schedules` + Rust constants) | `app/*_test.go` | rule |
| S2b | `reconcile_github_attribution` at startup (Rust `TaskRepository`) | `app/app.go` or S6 | S2 |
| S2b | Cluster `StorageChanged` message (several servers) | `platform/files`, `hooks` | S2 left |
| S4b | **Security**: databases rows: relation targets on writes (`relation_targets_allowed`) and `hide_related_for_agent` (related pages/rollups/formulas outside the card); doc links: Drive names only with `drive:read` for an agent | `tokenapi/databases.go`, `docs.go` (+ `databases` read by note to S7) | S8 |
| S4b | Agent hooks from S7: `hooks.AgentTaskAssigned` (assignee change tx, `automated`), `AgentTaskCommented`, `AgentTaskDeleted`, `AgentProjectDeleted`, `AgentMayUse` (assign = unknown user; DM open), `AgentUnusableSQL` (chat safety, member lists); chat file download by an agent session: images only | `tasks/core_write.go`, `social_comments.go`, `meta_projects.go`, `chat/conversations.go`, `chat/safety.go`, `workspaces/members.go`, `chat/files.go`(S5: by note) | S7 |
| S4b | `require_dm_agents_usable` in DM sends | `chat/messages.go` | S8 |
| S4b | Chat search filters `mentions_me`, `has_link`, `threads_only`, `oldest_first` (Rust `search.rs`; check that the web's query params are accepted) | `chat/search.go`, `chat/routes*.go`, `tokenapi/chat.go` | merge |
| S4b | S6's diffs: update audit `changes` from the request (rule-added assignees not listed); `task_status_changed` when a support reply moves the ticket (fork status notices on that path) | `tasks/core_write.go` | S6 |
| S4b | Personal export as Rust (one per workspace, list the workspace's); d8a audit row without `api_token_id`; empty 400 body of an invalid trash cursor | `workspaceexport` (S4 takes it), `tasks` | S4 left |
| S4b | Invitation mail with the workspace logo (template from S6's `mailer`) | `workspaces/invitations.go`, `mailer` (S6) | S6 |
| S4b | Upstream scenarios not run yet: d6 live/realtime/files/images/safety, d4 files/collab/export, d2a; Rust business-rule tests as Go tests (followers, linked docs, suspension, logo) | harness | S4 left |
| S5b | Chat Drive files (`POST chat/files/drive`, preview routes, `chat_drive_files` in listings, Drive-backed download redirect, forward copies, fill `drive_node_id`/`preview`) | `chat/files.go`, `chat/routes_files.go`, `drive` | S5 left |
| S5b | File parse + content routes (`drive/nodes/{id}/content`, `chat/files/{id}/content`, page file content GET/PUT), MCP `drive_read` (delete it from `mcp/fork_agents.go` `pendingTools`), xlsx patch; `external.FileReader` for S8's `get_message_file` | `fileparse`, `xlsxpatch`, `drive`, `mcp/fork_s5_drive_tools.go` | S5 left, S8 |
| S5b | Previews: `file.preview`, `file.preview.backfill` handlers + start-up `queue_backfill`, converter (`ORBIT_MEDIA_*`, ffmpeg/LibreOffice). Production has these jobs queued: Go fails them until then | `previews`, `app/mount_s5_*.go` | S5, S2 |
| S5b | wellrox import + CLI `drive` (`forkCommands["drive"]` in your own `cmd/orbit/fork_drive.go`); Range on page/chat file downloads; `DriveConversationSQL` in Drive reads for agents | `drive`, `cmd/orbit` | S5, S8 |
| S6b | GitHub: revoke member tokens at disconnect/client replace, audit PR merge/branch delete, GitHub-person check before a stored member token, branch name `.`/`..`, diff `github_links.rs` | `github`, `integrations` | S6 left |
| S6b | OAuth consent "as agent" (`agent_profile_id` grants, `approve_agent`; `oauth.SetAgentHooks` with S8's `external.Service.Principal`); DB-level tests for support/apps/label rules | `oauth`, `support`, `apps`, `tasks/fork_s6_*` | S6, S8 |
| S7b | Profiles routes (`/agents`, default card, avatars, channels, access lists) — first, S8b's card routes build on them | `agent` | S7 left |
| S7b | Integrations + MCP OAuth + outbound + token cache + GraphQL + Shopify + jobs + trash + agent Drive tools; skills + packages; sandbox (broker, egress, usage, typed yes) + `egress-proxy` CLI; routines and scheduled messages | `agent/…`, `scheduled` | S7 left |
| S7b | `chat.PushChatMessage` from every agent chat writer (routes, sandbox, task runs, routines); `external.Hooks` (`StartQueuedTaskRuns`, `ThreadReported`, `RefuseMention`); one copy of the private-memory drop (S4 deletes `agent_memory_scopes` inline in `workspaces/fork.go`; S7 has `hooks.AgentDropPrivateMemory`: keep one, Rust `memory::drop_private`); sidecar harness (record against Rust, mock model) | `agent`, `chat/fork_s7_*.go` | S3, S8, merge |
| S8b | Agent card REST routes (create/update external card, tokens, disconnect, push secret) and the card view — after S7b's profiles | `agent/external` | S8 left |
| S8b | MCP error texts: `tokenapi.ErrPurgeNeedsManage` ("Deleting a task forever needs a connection with the Manage level …"), `ForbiddenError` of workspace views; a token with an upstream-only scope (`workspace:export`) is refused with 401 (d8a-core step 12) | `mcp/calls.go`, `apitokens` | S4 |
| S8b | `/api/internal/agent/health` (presence, `external.UsageLimit` + `Announce`); `get_message_file` for PDF/Docx/sheets via S5's reader; unify `agent_profiles` reads with S7 | `agent/external`, `mcp` | S7, S8 |

### Round 2 briefs

Every brief starts with this frame (send it with the brief):

> Go port, round 2, area **<AREA>**. Make a worktree branch `<BRANCH>` from `go-port` HEAD (after merge round 1, not
> from `main`). Read first: `AGENTS.md`, `.ai/lessons.md`, `.ai/go-port.md` (Rules, "Parallel work": ownership map
> and shared rules, "Merge round 1", "Round 2"), then your area notes `.ai/go-port/<area>.md`. Your work is every
> row of your area in the "Round 2" table, in the order of your brief. Edit existing files only in the packages your
> area owns; elsewhere add `fork_<area>_*.go` files and register them from your own mount file. Write notes, needs
> from other areas and results to `.ai/go-port/<area>.md` (add a "Round 2" section). Done = your rows ported, your
> fork scenarios clean Rust (`orbit:b1933fe`) vs Rust and Rust vs Go, your packages' tests green on SQLite and
> Postgres, `go build ./server/...`, `go vet` of your packages and the `app` tests green. Commit on your branch; no
> push, merge or deploy. End with: what is ported, scenario results, tests, what is left.

#### S2b platform — `go-port-s2b-platform`
Order: (1) downloads = Rust `download_metadata` (stored media type; inline only `INLINE_IMAGE_TYPES`; everything
else `attachment`) and one name-based media type detection for uploads (fold `platform/files/fork_s6_media.go`,
CSV); prove it with the d8a content-files steps and S8's `/mcp/files` steps that differ today. (2) Unreadable
`ORBIT_APNS_KEY_FILE`: log and start with APNs off, as Rust. (3) Re-run `fork-s2-headers.sh`, the S5 shares and S6
apps scenarios on the merged head; fix what is still yours (CSP, `/oauth/userinfo` Origin, Drive share rate class).
(4) A guard test in `app`: every job kind that Rust runs (production `jobs` and `schedules` kinds + Rust constants,
listed in the test) has a Go handler (start it with the kinds that are still owed as an `inProgress`-style list per
area). (5) `reconcile_github_attribution` at startup, if S6b does not take it (agree by note). (6) Cluster
`StorageChanged`. Rust: `crates/platform/src/files/*`, `crates/platform/src/http/*`, `apps/server/src/push/apns.rs`
(config part), `apps/server/src/app.rs`.

#### S4b shared — `go-port-s4b-shared`
Order: (1) **Security first**: in `tokenapi/databases.go` the agent rules of Rust `token_api/databases.rs`:
`relation_targets_allowed` on row writes and `hide_related_for_agent` on row reads (related pages, rollups, formulas
outside the card); doc links: Drive names only with `drive:read` for an agent (`token_api.rs` `doc_links`). Helpers:
`tokenapi/fork_agent_docs.go`, `apitokens/fork_agent.go`; extend `publicapi/fork_agent_card_test.go`. (2) S7's agent
hooks at the call sites listed in the Round 2 table (Rust `repositories/tasks.rs` 2293, 4422, 3742, 3190, 1161, 4990;
`conversations.rs` 500; `safety.rs` 386; `workspaces.rs` 1040); `require_dm_agents_usable` on DM sends. (3) Chat
search filters `mentions_me`, `has_link`, `threads_only`, `oldest_first` (web route, token API, MCP), check the web
app's query. (4) S6's two diffs (`updatedFields` from the request; `task_status_changed` on the support reply path).
(5) Personal export as Rust, d8a audit row, trash cursor 400 body, invitation mail with logo (ask S6 for the template).
(6) The upstream scenarios not run yet (d6 live/realtime/files/images/safety, d4 files/collab/export, d2a) and Go
tests for followers, linked docs, suspension, logo.

#### S5b Drive — `go-port-s5b-drive`
Order (your run-1 "Left" list, now unblocked: `ChatFileRecord.DriveNodeID/Preview`, the fork blocknote schema and the
DM purge hook are merged): (1) chat Drive files (`POST chat/files/drive`, preview routes, `chat_drive_files` in
listings, Drive-backed download redirect, forward copies; fill `drive_node_id`/`preview`); (2) file parse, content
routes, xlsx patch, MCP `drive_read` (delete it from `pendingTools` in `mcp/fork_agents.go` when you register it),
`external.FileReader` for S8's `get_message_file`; (3) previews: `file.preview`, `file.preview.backfill` +
start-up backfill, converter with `ORBIT_MEDIA_*` (production has these jobs queued; Go fails them until then);
(4) wellrox import + CLI `drive` (`forkCommands["drive"]` in `cmd/orbit/fork_drive.go`); (5) Range downloads;
`apitokens.DriveConversationSQL` in Drive reads for an agent. `openapi_pending_s5_drive.txt` must end empty and
`diffh routes` show 0 S5 lines. Rust: see your run-1 notes.

#### S6b support, apps, GitHub — `go-port-s6b-support-apps-github`
Order: (1) OAuth consent "as agent" (`agent_profile_id` grants, `approve_agent`, `oauth.SetAgentHooks`) with S8's
`external.Service.Principal` (S8b ports the card routes; agree the interface by note); (2) GitHub: member token
revocation at disconnect / client replace, audit `github.pull.merged` / `github.pull.branch_deleted`, GitHub-person
check before a stored member token (`user_tokens.rs`), branch name `.`/`..` on delete, diff `github_links.rs`;
(3) invitation HTML with the workspace logo in `mailer` (S4b calls it); (4) DB-level Go tests for support, apps and
label rules; (5) `reconcile_github_attribution` at startup if S2b leaves it to you.

#### S7b Donna — `go-port-s7b-donna`
Likely 3 sessions on this branch, in this order: (1) profiles routes (`/agents` list/create/update/delete, default
card, avatars, channels, access lists) — S8b's card routes wait for them; `chat.PushChatMessage` from every agent
chat writer; one copy of the private-memory drop (with S4's inline delete in `workspaces/fork.go`); `external.Hooks`
for S8 (`StartQueuedTaskRuns`, `ThreadReported`, `RefuseMention`). (2) Integrations + agent MCP OAuth + outbound +
token cache + GraphQL + Shopify + jobs + trash + agent Drive tools; skills + skill packages. (3) Sandbox (broker
tickets, egress check/done, usage, egress requests and rules, typed yes) + CLI `egress-proxy`; routines and
scheduled messages (store, routes, runner service, scripts, runs). Harness: record the sidecar against Rust with a
mock model (never a real Donna run, never from a production copy), replay Rust vs Go; `apps/agent` tests. Every
Rust job kind of `agent/jobs.rs` and `scheduled/` gets a Go handler.

#### S8b external agents — `go-port-s8b-external`
Order: (1) MCP error texts (`ErrPurgeNeedsManage`, workspace views `ForbiddenError`) and the 401 for a token with an
upstream-only scope (d8a-core step 12); (2) `/api/internal/agent/health` (presence, `UsageLimit`, `Announce`);
(3) `get_message_file` for PDF/Docx/sheets once S5b's `FileReader` lands (stub until then); (4) the agent card REST
routes and card view after S7b's profiles land on `go-port` (rebase then); unify `agent_profiles` reads with S7.
Re-run `fork-s8-agents.json` on the merged head: the 11 steps owned by others in run 1 should now be equal or listed.

## Merge round 2 (2026-12-07)

The six round-2 branches are merged in this order, with the round-1 check after each merge (build, `gofmt`,
`go vet ./server/...`, `go test -p 2 ./server/...` on SQLite, `diffh routes` with Rust `orbit:b1933fe` = A on a fresh
DB made by the Rust binary's `seed`). Area notes: the "Round 2" sections of `.ai/go-port/<area>.md`.

| Merge | Commit | Fixed at the merge | Tests (SQLite) | Routes same / differ / not ported |
|---|---|---|---|---|
| before | `8066921c7` | — | 78 ok | 599 / 3 / 7 |
| S2b platform | `125e88e56` | none | 78 ok | 599 / 3 / 7 |
| S8b external | `e2871d68b` | none | 78 ok | 599 / 3 / 7 |
| S4b shared | `ad78b4a0d` | none | 78 ok | 599 / 3 / 7 |
| S6b support, apps, GitHub | `24f6bdda4` | none | 78 ok | 599 / 3 / 7 |
| S5b Drive | `29fc8a9eb` + `8c8069a6d` | job-kind guard: `file.preview`, `file.preview.backfill` out of `jobKindsInProgress` (**16 of 16** Rust kinds handled) | 80 ok | **606 / 3 / 0** |
| S7b Donna | `5762384d8` + `ca65d8aef` + `03a9a3482` | **one copy of the agent profile helpers**: S7b and S8b had both ported them (13 duplicate names). Kept S7b's (`profiles.go`, `handle.go`: the `/agents` routes; `fork-s7b-agent-routes.json` clean); deleted S8b's `fork_s8b_profiles.go`; S8b's card routes use S7b's exported helpers, `externalSaveFailure` keeps the card's own errors; `agent.ExternalCardView` set from `external.View` in `mount_mcp.go` (both `fork-s7b-agent-routes` and `fork-s8b-cards` clean). Cross wiring: `agents.Reader = external.ParserReader{}` (get_message_file reads PDF/Word/sheets), `agents.Hooks = externalAgentHooks()`, `/oauth/authorize` parse error = JSON `invalid_request`, invitation mail with the workspace logo (`mailer.InvitationWithLogo`) | 80 ok | 606 / 3 / 0 |
| harness findings | `cb6a4bb59` | admin users summary and active counts = people only (Rust `person_account!`: production copy 20 → 10, as Rust); admin job limits = the fork's 3 kinds; admin settings = the fork's `InstanceSettingsView` (4 fields); CLI help lists `improvements`, `drive`, `pages` | — | — |

Final run on the merged head: `go test -count=1 -p 2 ./server/...` on `cb6a4bb59`: **SQLite 81 packages ok, 0 failed; Postgres 81 packages ok, 0 failed**; `gofmt -l server` empty; `go vet ./server/...` clean.

S6b's ask "update audit `changes` from the request" was already done by S4b (`tasks/core_write_validate.go`); S2b's
`DetectMediaTypeNamed` is in, and `s5b-files.json` was re-run (below).

**S7c** (egress-proxy CLI, recorded sidecar scenario, integrations scenario; branch `go-port-s7c-donna` off S7b):
not merged: at the end of this session (2026-12-07 ~02:50 UTC) S7c was still working (5 commits up to `5c7ce2be3`: `orbit egress-proxy` in `agent/egress`, recorded sidecar scenario `fork-s7c-sidecar.json`, integrations scenario with stand-ins; its notes uncommitted, a stand-in still running). Merge it when it reports done (it branches off S7b, which is merged: expect no conflict; then `egress-proxy` goes into `clap.go`'s help list and the `d10-cli` diff shrinks by 5). Note: it committed `__pycache__/*.pyc` files under `scenarios/`: drop them at the merge.

### Full harness on the merged head (2026-12-07)

A = Rust `orbit:b1933fe`, B = Go of the merged head (API only; `go-orbit-web` with our web build for the header and
production-mode checks). "Clean" = no difference except the CSP script hash of an API-only build and the S5/S7 job and
schedule rows (filter `/root/ops/go-port/s4b-scripts/filt.py`). Run scripts: `/tmp/fh/*.sh` (deleted after; copies in
`/root/ops/go-port/round2-harness/`).

| Owner | Check | Steps / cases | Result |
|---|---|---|---|
| S2 | `fork-s2-headers.sh` (production mode, main/hooks/app hosts) | 29 | **29 same** |
| S2 | `fork-s2-cli-ops.sh` | 32 | **32 same** |
| S2 | `d10-cli-compare.sh` (help, errors) | 65 | 57 same; 5 × `egress-proxy` missing in the help (**S7c**); 3 × Go-only `attachments forget-bucket` and hidden `version` (kept on purpose, S2) |
| S2 | `diffh routes` (no session) | 609 | **606 same**, 3 differ: Rust's plain-text extractor body, same status (2 page file version routes, page file content PUT; accepted), 0 not ported |
| S3 | `fork-s3-push`, `fork-s3-push-reads` (`unshare -n`) | 38 + 6 | **clean** (badge pushes equal now) |
| S4 + upstream | d2 workspaces, members, roles, invitations, guest-join, audit; `fork-s4-workspaces` | 478 | **clean** |
| S4 + upstream | d3 tasks, comments-notifications, projects, relations, subissues, statuses-labels, views, cycles-milestones, fields, filter, time-entries, recurrence; `fork-s4-tasks` | 1,812 | **clean** |
| S4 + upstream | d4 pages, comments, files, collab-socket, export-errors; d4-collab-recorded (449) | 680 | **clean**; `d4-export-errors`: in 1 of 3 runs Go (B) stopped answering at step 5 (connection refused; no log kept, no OOM); 2 reruns clean → **S4c** loop it with `--keep` |
| S4 + upstream | d6 conversations, messages, state, live, realtime, extras hooks/files/images/safety; `fork-s4-chat`, `fork-s4b-chat-search` | 1,563 | **clean** |
| S4 + upstream | d8a core, content docs/db/files, planning setup/projects/social/fields-views | 1,109 | **clean** except d8a-planning-projects step 82: the harness `<nil>` cursor artifact (S4b note; harness, not server) |
| S5 | `s5-drive-core`, `s5-drive-shares`, `s5-drive-pages` (RustFS) | 249 | **clean** |
| S5 | `s5b-files` (converters off on both) | 95 | **55 differ**: one cascade. Go has one extra id before step 19, so every later id is shifted by one (message ids, attachment ids, page ids, DB rows). Visible causes: step 7 xlsx preview `pending` (Go) vs `skipped` (Rust: no converter, decided at upload); 3 steps Rust's plain-text query errors (accepted); patched xlsx bytes (accepted). → **S5c** |
| S6 | `fork-s6-label-rules`, `fork-s6-support` (SMTP stand-in), `fork-s6-apps` (3 hosts), `fork-s6-github-comments` + `fork-s6b-github` (`unshare -n`, demo GitHub), `fork-s6b-oauth-agent`; upstream `d1b-oauth` | 343 | **clean** |
| S7 | `fork-s7b-agent-routes` | 59 | **clean** |
| S8 | `fork-s8-agents` | 102 | **clean** (1 table: the random preview blob, same Rust vs Rust) |
| S8 | `fork-s8b-cards` | 54 | **clean** |
| S8 | MCP `tools/list` + `initialize`, 12 API tokens (each scope, all, tasks:write+manage) + 5 agent tokens | 34 | **byte-equal** |
| S2/S4/S5/S8 | **Production copy** (`unshare -n`, real app key, S0 schema already applied, no Donna): `diffh routes` + signed-in GET sweep of every route with only `{workspace_id}`, 3 workspaces, as the owner | 609 + 165 | routes 606 / 3 / 0; sweep: equal except `admin/settings` `storage.checking` (Rust `true`, Go `false` while the bucket check cannot reach S3) → **S2c**; artifacts only otherwise (callback URL port of two servers, presign date/signature, no-network error text). Fixed during the run: users summary, job limits, settings fields |

Not run in this round (open): upstream `d2a-*` (its base script calls upstream-only routes), `d8a-import` and
`d6-push*` (upstream-only features, off), `d1-auth`, `w5-*`, `d10-github-*`, the **MCP `tools/call` sweep**
(`d8b-mcp-tools.json` regenerated for our 130 + 5 tools), every scenario on **Postgres** (`--pg-template`), S7c's
sidecar/integrations scenarios on the merged head, previews with real converters (ffmpeg, LibreOffice).

### What blocks a cutover

1. **S7c not merged**: `orbit egress-proxy` (production's agent sandbox runs it) and the recorded sidecar scenario.
2. **No end-to-end run of the real sidecar (`apps/agent`, mock model) against Go**, the Jean bridge on a test
   instance, and the iPhone app (push, sign-in on the app host) on a test instance (S9).
3. **`s5b-files` id cascade** not explained (an extra id in Go before step 19) — could be an extra row Go writes.
4. MCP `tools/call` sweep (d8b) and the Postgres replays not run; previews with real converters not compared.
5. One unexplained exit of Go in `d4-export-errors` (1 of 3 runs).
6. S10 not started: 1 week on nightly production copies. (Image build, smoke test and runbook: done in S2c, see
   "Cutover runbook" below.)
7. The user's yes (memory: cutover needs it; checkpoint 2026-12-20).

### Final round briefs (round 3)

Frame as in round 2 (branch from `go-port` HEAD after merge round 2; notes to `.ai/go-port/<area>.md`, "Round 3").

#### S5c Drive — `go-port-s5c-drive`
Explain and fix the `s5b-files` cascade: replay with `-v --keep`, find the step before 19 where Go writes or
answers one more id (start with step 7: Go queues the xlsx preview `pending` where Rust stores `skipped` at upload when
no converter exists — Rust `previews::queue_in` decides "skipped" without a job; Go may insert a job row and answer
`pending`). Then run `s5b-files` clean (except the accepted plain-text and xlsx-byte steps), and compare previews with
real converters (ffmpeg + LibreOffice installed, both sides) on `s5b-files` and `s5-drive-core`.

#### S2c platform — `go-port-s2c-platform`
(1) `admin/settings` and `workspaces/{id}/storage/bucket`: `storage.checking` as Rust while a bucket check runs or
cannot reach S3 (production copy in `unshare -n` shows Rust `true`, Go `false`). (2) Build `Dockerfile.go` with the
limited builder (`orbit-build docker buildx build --builder=orbit-limited --load -f Dockerfile.go …`), start the image
on a fresh volume and on a production copy (netns), compare with the Rust image. (3) Write the cutover runbook in
`.ai/go-port.md` (env file diff, `ORBIT_MEDIA_*`, healthcheck, rollback to the Rust image tag, backup before).

#### S4c shared — `go-port-s4c-shared`
(1) Loop `d4-export-errors` with `--keep` (20 runs) and find why Go stopped answering once; fix. (2) Run the not-run
upstream scenarios that apply: `d1-auth`, `w5-*` (fork-shaped prep), a fork `d2a-base.sh` for attachments/icons/
storage. (3) Replays on Postgres (`--pg-template`) for d2/d3/d4/d6/d8a.

#### S8c MCP — `go-port-s8c-external`
Regenerate `d8b-mcp-tools.json` for our 130 + 5 tools (every tool called with valid and invalid arguments, each scope,
an agent token), replay Rust vs Go, fix. Re-run the Jean bridge smoke on a test instance with Go.

#### S9 end-to-end — `go-port-s9-e2e`
After S7c is merged: a test instance on Go (web build, `orbit-build`), the real sidecar (`apps/agent`, Node 24, mock
model) against it, `apps/agent` tests, the web e2e (`apps/web/e2e`), the iPhone app (Expo web preview, see memory
"iPhone web preview screenshots") for push registration, app host sign-in and Drive; the Jean bridge live. Report by
owner.

## Merge of S7c and S9 end-to-end (2026-12-07)

S7c merged as `38e1cfb99` (no conflict; check: 82 packages ok, routes 606 / 3 / 0). On the merged head:
`fork-s7c-sidecar.json` **203 steps, 0 differ, 0 tables**; `fork-s7c-integrations.json` **43 steps, 0 differ,
0 tables** (kit `/root/ops/go-port/s7c-scripts/`; stand-in on 4788 with `ORBIT_AGENT_INTEGRATION_TEST_HOSTS=127.0.0.1`
and `ORBIT_AGENT_SKILLS_GITHUB_API/_RAW=http://127.0.0.1:4788/gh-api|gh-raw`).

S9 ran on `38e1cfb99` (Go = this head, Rust = `orbit:b1933fe`). Scripts: `/root/ops/go-port/s9-scripts/` (e2e.sh, live-agent.sh, outcome.sh, ip/ proxy + start + check, bridge dm.py).

| Owner | Check | Result |
|---|---|---|
| S7 | **Real sidecar live** (`apps/agent`, Node 24, `AGENT_MOCK=1`) on a server, driven by `fork-s7c-sidecar-drive.py` (DM task, team and private memory, skill, channel mention, card click + form, task run, routine test run), once with Rust and once with Go, on copies of S7c's base | **same outcome**: 13 agent messages (equal text except new ids and wall times), 1 `ui` card, tasks, the run's page, 13 agent inputs all acknowledged, task run `done` |
| S7 | `apps/agent` checks (`npm run typecheck && npm test`, Node 24) | typecheck clean; 171 tests, 131 pass, 0 fail (the rest skipped). They use a fake Orbit in Node, not Go. At the cutover `test/profiles.test.ts` must read `server/internal/agent/profiles_core.go` instead of `apps/server/src/agent/profiles.rs` |
| web | `apps/web/e2e` (the `just e2e` recipe: fresh DB, setup URL, server on 18080, Vite on 8888), once with Go and once with Rust | Go 14 passed / 26 failed / 8 skipped; Rust 13 / 27 / 8. **Every Go failure also fails on Rust** (1 label test failed only on Rust: flaky). So Go adds no failure; the suite itself is red on our current web code (task rows, sub-issues, dropdown clipping, sidebar profile, danger zone, invitations, …: web owner, not the port). `real-server.config.ts` specs (`file-panel`, `improvements`) not run: they need a prepared page with four sample files / Postgres + CLI (their routes are covered by S4/S5 scenarios) |
| S3/S5/S6 | **iPhone app** (Expo web export, 390×844, through a Bun proxy that strips Origin/Referer/Cookie and sends `Host` = the app host `ORBIT_PUBLIC_APP_URL`), S5's Drive base on RustFS, Go and Rust each | **same on both**: sign-in on the app host, Home, Chat, Drive, Tasks screens; push register 200, badge 200 `{"count":0}`, bad token 422, unregister 204; Drive folder 201 and listed; no console errors, no 5xx. Screenshots `/root/.local/share/com.jean.desktop/pasted-images/go-port-s9/` |
| S8 | **Jean bridge smoke on a Go test instance**: a copy of `/root/jean-bridge-test` (its 2026-12-02 DB; Go migrated it 20261123132531 → 20261206185312), `bridge.ts` unchanged with a test `JEAN_BRIDGE_HOME`, a throwaway Jean session (deleted after); the live bridge was not touched | **passed**: the allowed user's DM delivered (Jean queue), the other user's DM dropped by the filter, the session answered with `orbit-jean-reply`, the reply is the agent's message in the DM, both inputs acknowledged. (S8c ran the same smoke with a file both ways: passed.) |

## Merge round 3 (2026-12-07)

| Merge | Commit | Fixed at the merge | Tests (SQLite) | Routes |
|---|---|---|---|---|
| S5c Drive | `fcc431a04` | harness `scenario.go` conflict (S7c's `NoCookies` + S5c's `Until`, both kept) | 82 ok | 606 / 3 / 0 |
| S2c platform | `3ada6a50b` | none (runbook below came with it) | 82 ok | 606 / 3 / 0 |
| S8c MCP sweep | `cf6f7510a` + `053f36ccf` | S8c's needs: **Drive tools lost their repository errors** (each case shadowed `err`: a name conflict, a move into itself, an unknown node answered `null`; also for Donna's Drive tools) — S8c's patch + regression test `drive/fork_merge_tool_errors_test.go` (fails without the patch); plan manage refusal text = Rust's | 82 ok | 606 / 3 / 0 |
| S4c shared | `22d3ef3b6` + `0d4386c47` | S4c's need for S2: workspace storage "largest files" lists old page file versions, the logo and project icons (Rust `LARGEST_FILE_USES`; `d2a-storage` 58 steps clean after it) | 82 ok | 606 / 3 / 0 |

Final run on `0d4386c47`: SQLite **82 packages ok, 0 failed** (check), Postgres **82 packages ok, 0 failed** (`ORBIT_TEST_POSTGRES_URL`, dev Postgres 15432); `gofmt` empty; `go vet` clean.

Round-3 results (details in the area notes, "Round 3"):
- S5c: the `s5b-files` chain was a **harness** bug (a request id inside a text body took an id number); fixed in
  `normalize.go`. Real converters (ffmpeg, LibreOffice) both sides: previews equal (PDF bytes differ only in date/id,
  as Rust vs Rust); `s5-drive-e2e.py` same.
- S2c: `storage.checking` = timing of an unreachable S3 (same logic); S3 error text now Rust's. `Dockerfile.go` built
  (191 MB, 232 s cold, ≤ 3.3 GiB) and run on a fresh volume and a production copy (`--network none`): same as the Rust
  image. Runbook below.
- S4c: **the unexplained Go stop was the weekly integrity check**: SQLite 3.54.1 (modernc) reports a false
  `fts5: checksum mismatch` on a pooled connection with an old FTS5 cache, and Go stopped the server; it would have
  stopped production on the first weekly check. Fixed (confirmed with FTS5's own check). Postgres replays of
  d2/d3/d4/d6/d8a clean; d1-auth, d2a, w5 suites clean except accepted cases.
- S8c: MCP `tools/call` sweep, 2,871 steps (135 tools × 15 credentials + Drive + agent cards): every `docs:manage`
  tool was refused for every token (fixed in S8c). S8c measured 1 step left with its Drive patch (the plan refusal
  text); both are fixed at the merge (`053f36ccf`). The sweep was not re-run after that (its prep:
  `/root/ops/go-port/s8c-scripts/`).
- Merge session: CLI errors list the hidden `parse-file` / `patch-xlsx` as Rust's clap does; `d10-cli-compare` 62 of
  65 same (the 3 left: Go-only `attachments forget-bucket`, `version`).

### What blocks a cutover (after round 3)

1. **A 1-week soak** on nightly production copies (S10; `unshare -n`), with the image from `main`.
2. Merge `go-port` into `main` and the runbook's step 0 decisions (Dockerfile swap, egress-proxy copy, env file).
3. Not run, low risk: the MCP sweep after the merge fixes (re-run once: S8c's kit); the two real-server web specs; the
   MCP sweep on Postgres; Shopify/GraphQL agent tools against
   stand-ins (unit tests only); a real iPhone build against a Go test instance (the Expo web export was used).
4. Known, accepted differences: Rust's plain-text extractor bodies (3 routes + some parse errors), patched xlsx bytes,
   Go-only CLI `attachments forget-bucket` / `version`, LibreOffice PDF bytes.
5. Web e2e is red on our current code on both servers (26–27 failures): a web task, not a port blocker.
6. The user's yes (checkpoint 2026-12-20).

## Soak (S10, from 2026-12-07)

**Decision (user, 2026-12-07):** start the soak now; switch only when BOTH (a) the soak is clean and (b) upstream has
released Go (a tag after v0.5.1 that holds the Go server) or has shown no Go trouble by 2026-12-20. The switch itself
follows the "Cutover runbook" below and needs the user's yes.

- **Nightly run:** `/root/ops/go-port/soak/nightly.sh` (root), cron `/etc/cron.d/go-port-soak` `30 2 * * *`, log
  `/var/log/go-port-soak.log`. Scripts in `/root/ops/go-port/soak/`: `nightly.sh`, `sweep.py` (signed-in GET sweep
  Rust vs Go), `add_session.py`, `README.md` (what one run does). Results `/root/ops/go-port/soak/results/<date>.md`
  (+ `<date>-logs/`), kept 14 days; one paragraph per night into the Jean inbox, marked CLEAN, PROBLEM or SKIPPED.
- **One run:** skip if a deploy holds `orbit-deploy` or < 12 GB free; build web + Go (web embedded, revision = go-port
  head) from a `git archive` of `go-port`; fresh production copy (mode 600, `/var/tmp/go-soak/<date>/`); Go
  `config check` with `/etc/orbit/orbit.env`; inside `unshare -n`: Go in production mode (ready), Rust (production's
  `/usr/local/bin/orbit`) vs Go: `diffh routes`, the sweep (every GET whose ids can be filled from the copy: workspace,
  project, task, page, database, conversation), the weekly integrity job on Go, 0 migrations; shred the copy.
- No existing fork scenario runs on a production copy (each needs its own seeded base with fixed ids): the sweep is
  the replay part. The scenario suites stay a merge-time check (see "Merge round 2/3").
- **Keep go-port in step with main:** every Rust server commit on `main` must be ported to go-port (rule 3); the
  nightly run reports PROBLEM with the commit list while `scripts/go-port-ledger` shows open commits. After porting
  one: `scripts/go-port-ledger done <sha>` and a row in "Ported twice".

| Date | Result | Notes |
|---|---|---|
| 2026-12-07 (by hand, 09:38) | **CLEAN** | go-port `f35c098d5` vs production Rust (after the `b171c16` deploy); config check OK; Go production mode ready; 0 migrations; routes 606 / 3 accepted / 0; sweep 276 GETs all same (2 × "both 500": backups list and workspace logo need S3); integrity job on Go succeeded; upstream newest tag v0.5.1 (no Go release yet). Set-up runs before it: a deploy held the lock (SKIPPED), then fixes for git's ownership check, `bun` on cron's PATH, the disk guard (11 GB once) |

## Cutover runbook (S10; written by S2c, 2026-12-07)

Do this only after every item of "What blocks a cutover" is closed and the user said yes. Production runs the
**binary** from the image on the host (systemd `orbit.service`, `/usr/local/bin/orbit serve`, `EnvironmentFile=
/etc/orbit/orbit.env`), not a container. `orbit-deploy` and `DEPLOYMENT.local.md` "Deploy steps" stay as they are; this
list adds only what is new for Go. Facts measured in S2c are in `.ai/go-port/s2-platform.md` "Round 3".

**0. Before the deploy day**
- `go-port` merged into `main` (deploy-only-from-main rule). The cutover commit on `main`: `git mv -f Dockerfile.go
  Dockerfile` (the Rust `Dockerfile` goes away in the same commit). Keep the Rust sources (`apps/server/src`,
  `crates/`) until one week after the switch, so a Rust rebuild stays possible; remove them in a later commit.
- `orbit-deploy image <id> main` needs no change: it builds `Dockerfile` of a `git archive` of the commit with
  `--build-arg ORBIT_BUILD_REVISION=<full sha>`, the label and the tag `orbit:<sha>`. `Dockerfile.go` reads the same
  build arg for the web build (`orbit-build.json`) and the binary (`-X main.revision`); Go refuses to start on a
  mismatch. The binary is still `/orbit` in the image. Cold build 232 s (web 146 s, Go 68 s), no 8 GiB BuildKit need
  (the Rust compile needed 8 GiB, 20–90 min); image 191 MB (Rust 298 MB).
- `deploy/smoke.sh orbit:<sha>` (its HTTPS-boundary check uses `/api/v1/setup/status`: Go answers `/health/*` over
  plain HTTP; passes on Go and Rust).
- Hot dry run on a production copy as for a Rust deploy, but **only inside `unshare -n`** (rule 7: the movers): Go must
  apply 0 migrations (`schema_migrations` count and max version the same before and after; S2c: 149 rows,
  `20261206185312`). If a migration was added on `main` since, it must be in both servers (rule 6).
- `orbit egress-proxy`: the sandbox egress proxy runs a copy of the binary (`/usr/local/lib/orbit-sandbox/orbit
  egress-proxy …`, `orbit-sandbox-egress.service`). Go has it only after S7c. Before the switch run
  `/orbit egress-proxy --help` from the new image; if it fails, keep the Rust copy there (it talks to Orbit over HTTP
  only) and say so in the record.

**1. Env file (`/etc/orbit/orbit.env`): no change.** Checked 2026-12-07: Go `config check` passes with the production
file as it is, and `config show` is line for line the same as Rust's (secrets masked). Rules:
- Never add `ORBIT_UPDATE_CHECK` (Go-only; off unless `true`): Rust refuses an unknown key, so the rollback would not
  start. The same for every other Go-only key (`ORBIT_MAIL_*`, `ORBIT_SMTP_*`, `ORBIT_S3_*`, `ORBIT_GOOGLE_*`,
  `ORBIT_GITHUB_*`, `ORBIT_OIDC_*`, `ORBIT_FCM_*`, `ORBIT_FRAME_ORIGINS`, `ORBIT_STRIPE_*`, `ORBIT_TRIAL_*`).
- `ORBIT_MEDIA_*`: production sets none; Go reads the same keys and defaults (`previews/settings.go`), and an unknown
  `ORBIT_MEDIA_*` key stops the server in both. ffmpeg and LibreOffice stay on the host.
- Removed keys: none. `ORBIT_TRUSTED_PROXIES` must stay set: the Go image has no default (the Rust image had
  `0.0.0.0/0,::/0`); production sets it in the env file.
- `/etc/orbit/orbit.toml` (legacy, base unit `--config`) stays unused: the drop-in runs `orbit serve`.

**2. Sidecar and other services: unchanged.** `/opt/orbit-agent` (no copy unless `apps/agent` changed),
`/etc/orbit/agent.env`, `jean-bridge`, nginx, the hooks and OIDC gateways, the Donna media sandbox. Donna reads the
revision from `/orbit-build.json`.

**3. Backup first** (Rust still installed), all through `orbit-deploy run <id> --`: stop `orbit-agent orbit`;
`orbit backup create` with the Rust binary, `backup verify`, `deploy/backup-rehearsal.sh`; plain copy
`/var/backups/orbit/pre-migration/orbit-before-<go sha>.sqlite`; sidecar data tar as usual. Write
`schema_migrations` count + max version down.

**4. Switch**: keep `/usr/local/bin/orbit-<rust sha>`; `install -m 755` the image's `/orbit` as `/usr/local/bin/orbit`
and `orbit-<go sha>`; `systemctl start orbit`; readiness `curl -fsS -H 'X-Forwarded-Proto: https'
http://127.0.0.1:8000/health/ready`; `systemctl start orbit-agent`; egress proxy copy (step 0), restart
`orbit-sandbox-egress`. Healthcheck: `orbit healthcheck` (Go) answers over plain HTTP; nginx and `vm-health` keep their
`X-Forwarded-Proto` checks. `vm-health.conf`: `PROD_TAG=<go sha>`, `ROLLBACK_TAG=<rust sha>`.

**5. Checks right after the switch**
- `/orbit-build.json` revision = `git rev-parse main`; installed binary = the image's `/orbit`; schema unchanged.
- Journal: expected once without network only — with network, no `could not reach S3` and no
  `recording the bucket of the attachment files failed`. Go does not print Rust's `rmcp` warning "allowed origin
  without a port".
- Admin → Storage: `checking` turns false within seconds, `move_error` empty, `files_to_move` 0; the same in the
  workspace with its own bucket (`wellrox-files`).
- **Jean bridge**: no new error lines in `journalctl -u jean-bridge`, and
  `ss -tnp | grep "pid=$(systemctl show -p MainPID --value jean-bridge),"` shows a NEW connection to `:8080`; then one DM
  to the agent "Jean" in Orbit arrives at the coordinator session.
- **iPhone** (owner, TestFlight build of the day): sign in on `orbit-app.easytomanage.com` (password + two-factor),
  open a chat, get a push (journal: no `iPhone push not sent`, `iPhone push (APNs) is on` at start), open Drive.
- Signed-in web check as in "Signed-in check on production" (temporary session row, logout after).

**6. First hour — watch**
- `journalctl -u orbit --since <switch> -o cat | grep -E '"level":"(WARN|ERROR)"'`: count and new messages (Orbit logs
  JSON without a journald priority: `-p warning` shows nothing); `slow write transaction` lines.
- Memory: `systemctl show -p MemoryCurrent orbit` (Rust ~100 MB idle; Go 96 MB RSS on a production copy).
- nginx 5xx (`/var/log/nginx/error.log`), `vm-health`.
- Jobs: `select kind, state, count(*) from jobs where updated_at > <switch ms> group by 1,2` — no new `failed` or `dead`;
  schedules keep the 7 production kinds (no `mail.*`).
- Donna runs (`journalctl -u orbit-agent`), chat sockets and collab editing (live updates in two browsers), the next
  scheduled backup to R2.

**7. Rollback** (any 5xx pattern, a failed check above, or the owner asks): no schema step — Go applies no migration.
Before: `select distinct kind from jobs where state in ('queued','running')` must list only Rust's 16 kinds
(`app/fork_s2_jobs_test.go`); delete other rows. Then: stop `orbit-agent orbit`; `install -m 755
/usr/local/bin/orbit-<rust sha> /usr/local/bin/orbit` (and the egress proxy copy if it changed); start `orbit`,
`orbit-agent`; restart `orbit-sandbox-egress`; `vm-health.conf` back. Data written by Go stays valid (same schema; Go
also keeps the `files_s3_*` bucket record, which Rust ignores). Only for a data problem, the plain copy of step 3.
Keep the Rust binary and `orbit:<rust sha>` for one week (`orbit-deploy cleanup` keeps the rollback copy named in the
first `install -m 755 …` line of `DEPLOYMENT.local.md`).

## Cutover (S10, done 2026-12-07)

User decision 2026-12-07 in Orbit: "switch asap and worst case we roll back if we see it's not working out" (after the first
CLEAN soak; the 1-week soak and the 2026-12-20 checkpoint were dropped). `go-port` (`bb1381404`) merged into `main` as
`34351baba` (no conflicts; `image-viewer-arrow-keys` first as `da21b2697`); cutover commit `6cddef70e` (`Dockerfile.go` →
`Dockerfile`). Image `orbit:6cddef7` 2 min 34 s, 191 MB. Production switched 11:24:34–11:25:38 UTC (64 s down), 0 migrations,
env file unchanged, sandbox egress proxy on the Go binary. Checks, 15-minute watch and rollback: `DEPLOYMENT.local.md`
("Go cutover"), logs and scripts `/root/ops/go-cutover/` (`switch.sh`, `rollback.sh`, `dryrun.sh`, `routes.sh`, `ui-check.ts`).

Rollback = `sudo bash /root/ops/go-cutover/rollback.sh 6cddef7` (Rust `orbit-b171c16`, no schema step). Keep
`/usr/local/bin/orbit-b171c16` and `orbit:b171c16` until 2026-12-14.

Open after the cutover:
- From 2026-12-14 (one week, no rollback needed): remove the Rust server (`apps/server/src`, `crates/`, Cargo files) in one
  commit; keep `apps/server/migrations/` (Go embeds it). Then `apps/agent/test/profiles.test.ts` must read
  `server/internal/agent/profiles_core.go` instead of `apps/server/src/agent/profiles.rs`; CI jobs that build Rust go too.
- The nightly soak (`/etc/cron.d/go-port-soak`) now compares Go (`go-port` head) with production's `/usr/local/bin/orbit`,
  which is Go: it no longer tests anything new. Turn it off (owner: coordinator).
- `go-port` is done: new server work goes on `main` (Go). `scripts/go-port-ledger` and rule 3 ("port every Rust commit")
  end with the Rust removal.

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
