# S2 platform — notes and results (branch `go-port-s2-platform`)

Base: `go-port` a9aec5c5f. Rust A side: `orbit:b1933fe` (`/orbit` copied out). Work dirs: `/tmp/s2`, `/tmp/gp/s2-*`
(deleted after), netns script `/root/ops/go-port/s2-scripts/netns-storage.sh` (not committed).

## Ported (Go edits, all marked `Fork:` or in `fork_s2_*.go`)

| Item | Where | Rust source |
|---|---|---|
| Attachment listing skips `blobs/<id>` (wellrox-cloud Worker keys that Drive imports): mover (installation pass) and reconcile list | `platform/files/fork_s2_storage.go` `listAttachments`, `tiered.go` (2 calls) | `files/tiered.rs` `list_attachments` |
| Bucket origins (installation + every workspace bucket) in the CSP, read per response | `files.ObjectStorage.CSPOrigins`, `S3Bucket.Origin`; `httpx.PlatformOptions.CSPBuckets`; `app/app.go` | `CspSources`, `S3Bucket::origin` |
| Fork CSP: bucket origins in `img-src`, `connect-src`, `media-src` (+ `blob: https://video.twimg.com`), `frame-src 'self' https://www.youtube-nocookie.com`; COOP `same-origin-allow-popups`; a handler's own CSP drops `X-Frame-Options`; upstream's extra frame sources (mail view, custom pages) not used | `httpx/security.go` `addSecurityHeaders` | `http/security.rs` |
| Origin policy: `/oauth/userinfo` and `/api/v1/hooks/support/` machine-to-machine; no upstream mail webhooks; native sign-in = login + two-factor only (no provider/app passkey sign-in); native own Origin (bearer, no cookie, Origin host = Host); app host login (`ORBIT_PUBLIC_APP_URL`); cookies stripped on the app host except `/oauth/authorize` | `httpx/security.go`, `httpx/fork_s2_security.go`, `PlatformOptions.AppOrigin` | `OriginPolicy` |
| Log path redaction (`[redacted]` secret segments: support/chat hooks, chat response URLs, Drive shares, push devices, `/s/`) in request, failure and timeout logs | `httpx/fork_s2_security.go` `redactPath`, `platform.go` | `http/log_path.rs` |
| A body over the limit that a handler turned into a 500 answers 413 `request_too_large` (not logged as a failure) | `httpx/platform.go` `tooLargeBody` | `http/mod.rs` |
| Body limits: page file content PUT and support hook POST use the upload limit; no request timeout for `agent-tools/call`, `agent-integrations/…/test`, `agent-skills/install` | `httpx/limits.go` | `http/limits.rs` |
| Rate limit classes: `/mcp/…` token API; `/oauth/jwks`, `/oauth/userinfo`, `/.well-known/openid-configuration` general; public Drive links (unlock = sign-in class, rest general); passkey only `login/`; no provider rule; support hook limited per mailbox | `httpx/ratelimit.go` | `http/rate_limit.rs` |
| `ORBIT_UPDATE_CHECK`: off unless `=true` (Go-only; Rust refuses the variable, so never put it in production's env file) | `platform/config/config.go` `Default` | — |
| 7 admin routes unregistered (`openapi_extra_s2_platform.txt` deleted): update, alerts list/dismiss, sign-in providers PUT/DELETE, OIDC provision, custom pages | `admin/routes.go`, `admin/users_routes.go` | fork has none |
| `config show` = the Rust fork's lines (+ `ORBIT_PUBLIC_HOOKS_URL`, `ORBIT_PUBLIC_MCP_URL`); Go-only settings only when set | `cmd/orbit/devdata.go` | `cli.rs redacted_config` |
| Dev seed without sample mailboxes; `attachments compress` "Orbit is running" text as Rust | `cmd/orbit/seed.go`, `devdata.go` | `cli.rs` |

Kept on purpose (Go differs from Rust, safer or Go-only):
- `/health/live`, `/health/ready` and `/.well-known/acme-challenge/` answer without HTTPS in production (upstream; Rust
  answers 400 `https_required`). Needed by `orbit healthcheck`.
- Go keeps upstream's newer workspace move (installation bucket at the same location = no move) and records the
  attachment files bucket (`files_s3_*`, startup `CheckEnvironmentBucket`, mover `trackFilesBucket`). Rust never
  reads those columns. `orbit attachments forget-bucket` and hidden `orbit version` stay (Go-only CLI).

## Storage tier parity (rule 7)

- Code: `tiers()` (which tier a blob is in, new blobs first) is the same in Go and Rust; the only fork delta was the
  Worker-key filter (now ported). Go's workspace move pass is upstream's newer version (no copy onto itself).
- Production settings (read-only query, 2026-12-06): installation bucket `wellrox-orbit-backups` (R2), attachments
  **off**, backups on, daily; S0 recorded the same bucket in `files_s3_*`; one workspace bucket `wellrox-files`
  (active). Test `objectstorage.TestForkProductionSettingsKeepFilesOnDisk` (SQLite + Postgres, fake S3) builds this
  state: Go starts (startup bucket check passes), keeps attachments on disk, never moves a `blobs/<id>` Worker key,
  keeps the files-bucket record while `blobs/` is not empty and forgets it (backups stay) once it is.
- Production copy in `unshare -n`, production env (no APNs, dummy agent), 28 s each, Rust `b1933fe` vs Go (webdist):
  both ready 200; `attachment_blobs` (156), `drive_blobs` (714), `file_preview_outputs` (97), `workspace_logos`,
  instance and workspace storage rows, schedules and migrations unchanged on both, equal after. Log messages equal
  (S3 unreachable: startup reconcile, mover, workspace mover, reconciliation), plus Go's "recording the bucket of
  the attachment files failed": only the missing network (Go lists `blobs/` of the recorded backups bucket to
  forget the S0 record). With network Go clears the record if the backups bucket has no `blobs/` keys — a write
  Rust ignores. **Never run Go (or Rust) on a production copy with network and the real app key: both movers would
  move objects of the real buckets.**

## Harness results (2026-12-06)

| Check | Rust vs Rust | Rust vs Go |
|---|---|---|
| CLI help/errors (`d10-cli-compare.sh`, `d10-cli-args.txt`, both binaries named `orbit`) | — | 65 cases, 8 differ: `improvements`, `drive`, `pages`, `egress-proxy`, `parse-file`, `patch-xlsx` not ported (S4/S5/S7); Go-only `forget-bucket`, hidden `version` |
| CLI operations (`scenarios/fork-s2-cli-ops.sh`, 32 cases: config, migrate, seed, db-reset, compress, db shell, root, recovery-link, setup-token, backup, healthcheck, lock held) | 32 same | **32 same** (3 differed before the fixes) |
| `diffh routes` (dev mode, Rust-seeded DB, ports 4760/4761) | — | 609 probed, 535 same, 67 not ported (other areas), 7 differ: 3 × auth body-before-auth (`passkeys/register/start`, `two-factor/disable`, `two-factor/totp/setup`: Rust 400, Go 401 → S4), 4 × 405 fork routes on shared paths (chat conversation DELETE, `chat/files/drive`, message `actions`, page `files` GET → S4/S5) |
| Headers (`scenarios/fork-s2-headers.sh`, 29 cases, production mode behind a trusted proxy, main/hooks/app hosts) | 29 same | 25 same; 4 differ, all S6 routes: `/oauth/userinfo` (404), `/oauth/authorize` content type, `/.well-known/openid-configuration` (SPA fallback), support hook (404) |

## Tests

`go test` of `platform/...`, `httpx`, `webapp`, `workspacestorage`, `admin`, `cmd/orbit`, `app`: green on SQLite
and Postgres (`ORBIT_TEST_POSTGRES_URL=postgres://orbit:orbit@127.0.0.1:15432/orbit`). New tests:
`files/fork_s2_storage_test.go`, `objectstorage/fork_s2_test.go`, `httpx/fork_s2_security_test.go`,
`config/fork_test.go` (update check). `gofmt -l server` empty.

## Needs from other areas

- **S5 (Drive)**: Go's S3 client lacks presigned URLs, multipart uploads and CopyObject (`files/s3.rs`
  `presign_*`, `S3Part`, `S3_MIN_PART_BYTES`, `S3_MAX_PARTS`). Ask S2, or add `platform/files/fork_s5_*.go`. Bucket
  origins in the CSP are ready (`ObjectStorage.CSPOrigins`).
- **S5**: `drive.maintenance` schedule and the start job `file.preview.backfill` (Rust enqueues it on start).
- **S7**: `agent.sign_in_notices` schedule. Until S5/S7 land, Go on a shared DB fails those jobs permanently.
- **S6**: `/oauth/userinfo`, `/oauth/jwks`, `/.well-known/openid-configuration`, the app host `/oauth/authorize`
  page (its own CSP with `frame-ancestors 'self'`; the platform keeps a handler's CSP and drops `X-Frame-Options`),
  support hook. The origin/rate-limit/body rules for them are in place. Also `reconcile_github_attribution` runs at
  Rust startup (`TaskRepository`), not in Go.
- **S4**: auth routes that read the body before the session (3 routes above); identity provider routes are being
  unmounted by S4 (matches `isNativeSignIn`).
- **S3**: push device paths are redacted in logs already.

## Left

- A Go-side `cluster` message for storage changes on several servers (Rust `cluster::Message::StorageChanged`):
  Go uses `hooks.StorageChanged`; one server in production, not checked with two servers.
- The full `app` routes test still lists the other areas' pending routes (their files).

## Round 2 (S2b, branch `go-port-s2b-platform`, base `go-port` 8066921c7, 2026-12-07)

Work dir `/tmp/s2b` (deleted after), ports 4760–4764 (the S5/S8 preps were run as private copies on these ports and
an own RustFS `s2b-rustfs` on 4763, so they did not touch the S5b/S8b sessions).

| # | Item | Result | Where |
|---|---|---|---|
| 1 | Downloads as Rust `download_metadata`; one name-based detection | **ported**: the stored media type is served as is; only `InlineImageTypes` (jpeg, png, gif, webp, avif) are inline, everything else `attachment` (upstream's player/text type from the extension and inline video/audio/text are gone). `DetectMediaTypeNamed(bytes, name)` (S6's file, renamed `fork_s2_media.go`) is now the only detection: stage, shrink, prepared bytes (`name = ""`, as Rust) and the local store's content check (`local.rs`). Tests: `fork_s2_media_test.go` (Rust's download and detection tests) | `platform/files/upload.go`, `local.go`, `fork_s2_media.go` |
| 2 | Unreadable `ORBIT_APNS_KEY_FILE` | **ported**: wrong `ORBIT_APNS_*` settings (unreadable key file, missing key id/team id, bad `ORBIT_APNS_SANDBOX`) are no config error; `Config.APNSError` holds the reason, the push mount logs "iPhone push (APNs) is off" and the server starts (Rust `ApnsSender::from_env`). Checked live: both binaries start, ready 200, same log message. Test `TestForkWrongAPNSSettingsTurnPushOff` | `platform/config/config.go`, `app/mount_push.go` |
| 3 | Headers, S5 shares, S6 apps on the merged head | **re-run**, see table below. Nothing left in S2's packages. One diff left in S6's `oauth` (note below) | — |
| 4 | Guard: every Rust job kind has a Go handler | **added** `app/fork_s2_jobs_test.go`: 16 Rust kinds (production `jobs`/`schedules` kinds read-only on 2026-12-06 + every `register_job(s)` of `app.rs`); Go handles 14; `jobKindsInProgress` = `file.preview`, `file.preview.backfill` (S5b; delete the lines when the handlers land, the test then fails until you do). Agent jobs (`agent/jobs.rs`, `scheduled/`) use their own tables, not `jobs` | `app/fork_s2_jobs_test.go` |
| 5 | `reconcile_github_attribution` at startup | **already in Go** (upstream): `mount_integrations.go` startup step `reconcile_github_attribution` → `tasks.ReconcileGithubAttribution`, same SQL, same per-workspace `immediate` transaction, same skip without an owner. The run-1 note "not in Go" was wrong; S6b need not take it | — |
| 6 | Cluster `StorageChanged` | **already in Go** and now proven: channel `orbit_cluster`, JSON `{"server":…,"kind":"storage_changed"}` as Rust; senders = admin S3 save, workspace storage save, mover forgetting a bucket; receivers reload on the message, after a lost listener and every 5 s tick. Live check on one Postgres DB (two servers, B with another app key so its reload logs "storage settings saved by another server"): B reacted 53 ms (Go→Go), 78 ms (Rust→Go), 183 ms (Go→Rust), 110 ms (Rust→Rust) after A's save, so the message (not the tick) did it, also across Rust and Go | — |

### Scenario results (merged head + S2b, Rust `orbit:b1933fe` = A)

| Scenario | Rust vs Rust | Rust vs Go | Left (owner) |
|---|---|---|---|
| `fork-s2-headers.sh` (29, production mode, main/hooks/app hosts) | 29 same | **28 same** (was 25) | app host `/oauth/authorize?client_id=x`: Rust `400 application/json {"error":"invalid_request"}` (fork `try_from_uri` → `OAuthError::invalid`), Go `400 text/plain "Failed to deserialize query string: missing field …"` (upstream extractor text) — same on the main host (**S6b**, `oauth/routes.go` `authorize`: answer `invalid("invalid_request")` when `stringFields` fails) |
| `fork-s2-cli-ops.sh` (32) | — | **32 same** | — |
| `s5-drive-shares` (59) / `s5-drive-pages` (65) / `s5-drive-core` (125) | 0 differ | **0 step diffs** each (was: page `.txt` download, share `rate_limit_windows` row, CSP) | table `jobs`/`job_attempts`: Rust's start-up `file.preview.backfill` (S5b) |
| `fork-s6-apps` (67, full config incl. CSP) | 0 differ | **0 step diffs** (was: `/oauth/userinfo` with `Origin`) | same `file.preview.backfill` row (S5b) |
| `d8a-content-files` (48) | 0 differ | **0 step diffs** (was: `note.txt` type/disposition) | same (S5b) |
| `fork-s8-agents` (102, S8 config) | 0 differ (1 table: random preview blob) | 2 step diffs (88, 91: chat attachment `preview` `{"kind":"document","status":"pending"}` vs `null`), `live_events` (same field), `attachment_blobs` (preview output) — all **S5b** previews. The S2-owned rows of run 1 (`/mcp/files` text headers, CSV `mime_type`, CSP) are equal now | S5b |

### Needs from other areas (round 2)
- **S6b**: `oauth/routes.go` `authorize`: a query that does not parse answers `invalid("invalid_request")` (JSON), not
  the `Failed to deserialize query string` text (Rust `oauth.rs:594`). Seen on main and app host.
- **S5b**: delete `file.preview` and `file.preview.backfill` from `jobKindsInProgress` in `app/fork_s2_jobs_test.go`
  when their handlers land.

### Tests (round 2)
`go vet ./server/...` clean; `gofmt -l server` empty; `go test -count=1 -p 2 ./server/...`: **SQLite 78 packages ok,
0 failed; Postgres (`ORBIT_TEST_POSTGRES_URL`, dev Postgres 15432) 78 packages ok, 0 failed** (the full run, because
the download rule is used by chat, pages, Drive, attachments, token API and agent files).

### Left
- S2 has no open row. Two items wait on others: the `/oauth/authorize` error body (S6b) and the preview job kinds in
  the guard test (S5b).

## Round 3 (S2c, branch `go-port-s2c-platform`, base `go-port` c7806f7ec, 2026-12-07)

Work dirs `/tmp/s2c`, `/tmp/gp/s2c` (deleted after); scripts `/root/ops/go-port/s2c-scripts/` (`checking.sh`: a
binary on a production copy in `unshare -n`, polls `storage.checking`; `image-prodcopy.sh`: an image on a production
copy with `--network none`, bearer session, probes from inside the container). Rust A = `orbit:b1933fe`.

| # | Item | Result |
|---|---|---|
| 1 | `storage.checking` (`admin/settings`, `workspaces/{id}/storage/bucket`) | **Same logic, no code gap.** Go's `Status`/`WorkspaceStatus` and the two views are line for line Rust's (`installation_counted_for`, a failed pass also counts). The round-2 diff is timing: without network Rust's resolver waits ~5 s per S3 request, so `checking` stays `true` ~8–10 s after start, then `false` with `move_error`; Go fails the lookup at once ("network unreachable") and is `false` after <1 s. With network both wait for the same first pass. Fixed on the way: `move_error` text: Go printed `Get "<url>": dial tcp: lookup … on 169.254.169.254:53 …`, now Rust's (reqwest's) `object storage request failed: error sending request for url (<url>)` (`files/s3.go` `S3Error.Error`, as `mailsend.reqwestText`). Test `TestForkMoveStatusWhileS3HangsThenFails` (status unknown while S3 hangs, known with Rust's text after). Production copy (both images, `--network none`): same text in both now |
| 2 | `Dockerfile.go` image | **built** `orbit-go:test-5195573b5` (limited builder, `git archive` of `5195573b5`, `ORBIT_BUILD_REVISION` = full sha; no clean label). Cold build **232 s** (web 146 s, `go build` 68 s, `go mod download` 5 s); BuildKit scope memory 2.8 → **3.3 GiB** at most during the build (Rust image: 8 GiB budget, 20–90 min). Image **191 MB** (Rust 298 MB). `deploy/smoke.sh`: **PASS** on Go and on Rust after one change (the HTTPS-boundary check now uses `/api/v1/setup/status`; the old `/health/ready` check gave 200 on Go: Go answers health over plain HTTP on purpose). `Dockerfile.go`: no `EXPOSE 2525` (no mail). Fresh volume (`--network none`): Go ready 2.8 s, Rust 6.7 s; 149 migrations both; RSS 20 s later Go 93 MB, Rust 94 MB; setup incomplete both; Go 0 warnings, Rust 1 (`rmcp`: "allowed origin without a port", library). Production copy (`--network none`, production env without APNs/agent, real app key, temp session): ready Go 1.3 s, Rust 5.9 s; healthy; `/orbit-build.json` revision = the build sha; 3 workspaces; RSS ~25 s: Go 95 MB, Rust 95 MB; schema 149 rows `20261206185312` before = after (0 migrations); schedules = the 7 production kinds on both; warnings the same set (S3 unreachable: startup reconcile, mover, workspace mover, reconciliation) + Go's known `recording the bucket of the attachment files failed` + Rust's `rmcp` line. Go config: `config check` passes with `/etc/orbit/orbit.env` as is; `config show` = Rust's line for line |
| 3 | Cutover runbook | `.ai/go-port.md` "Cutover runbook (S10; written by S2c)" |

Left: `orbit egress-proxy` in Go (S7c); the one-week soak; the runbook's step 0 decisions at cutover time.
