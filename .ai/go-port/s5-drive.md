# S5 drive — notes (branch `go-port-s5-drive`)

## Done

| Part | Go | Rust source |
|---|---|---|
| Drive core: tree, names, move, trash/restore/purge, search, folder files, uploads (single PUT + multipart), downloads, media thumbnails, preview request/redirect, chat folders, hourly `drive.maintenance` (+ schedule) | new `server/internal/drive` (`model.go`, `repo.go`, `service.go`, `routes.go`) | `drive.rs`, `repositories/drive.rs`, `drive_routes.rs` |
| Public links: create/list/revoke, public open/unlock/folder/download, passes (HKDF of the app key), throttle scope `drive_share` | `drive/shares.go` | `repositories/drive_shares.rs`, `drive_share_routes.rs` |
| Preview rows (kind, status, URLs, queue in a transaction, outputs) | new `server/internal/previews` | `previews/mod.rs` (first part) |
| S3 calls Drive needs: presign GET/PUT/part, multipart create/list/complete/abort, HEAD size, copy, upload part | new file `platform/files/fork_s5_drive_s3.go` (S2's package, new file only) | `crates/platform/src/files/s3.rs` |
| Mount | `app/mount_s5_drive.go` | `app.rs` |

## Harness (fork scenarios)

- `scenarios/s5-drive-prep.sh` (Rust seed + instance bucket on RustFS `127.0.0.1:4779`, known session tokens),
  `s5-drive-scenarios.py` → `s5-drive-core.json` (125 steps), `s5-drive-shares.json` (59 steps).
- `zz_s5.go` + one hook line in `normalize.go`: masks `X-Amz-Date`, the credential date and `X-Amz-Signature` of
  presigned URLs. `config.json`: `drive_shares.token_hash` ignored (random, Rust vs Rust shows it).
- Rust vs Rust: clean. Rust vs Go: every status and body equal; differences left: `content-security-policy`
  header on every response (S2), Rust's startup `file.preview.backfill` job (S5 phase 3).

## Needs from other areas

- S2: `platform/files/fork_s5_drive_s3.go` is a new file in your package (presign + multipart on `S3Bucket`); fold it
  in or keep it. CSP header differs from Rust on every API response.
