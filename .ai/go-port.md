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
| S0 | Schema bridge in the Rust fork (branch `go-schema-bridge`): upstream's missing tables/columns, `users.pronouns`, `member_project_grants.workspace_id` fill rule, `notifications.github_actor_login` | 2 | in progress (other session); merge its notes here when they land |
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

- S0 notes (tables, final migration version) — merge here when `go-schema-bridge` lands (`git show go-schema-bridge:.ai/go-port.md`).
- After S0: rerun the S1 starts without the scratch bridge; run `go test ./server/...` once for a baseline.
- Storage tier parity on our settings (rule 7) before any networked Go run on production data (S2).
- `ORBIT_UPDATE_CHECK`: upstream's release check would compare our 0.1.0 with upstream releases; default off for the fork? (S2)
- `Dockerfile.go` not built; build it at S9/S10 with the limited builder.
