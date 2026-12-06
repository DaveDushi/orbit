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
