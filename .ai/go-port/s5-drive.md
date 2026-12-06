# S5 drive — notes (branch `go-port-s5-drive`)

Run 1 (2026-12-06): Drive core + shares done and clean; page Drive files, page file versions, chat upload limit and
chat Drive folder done and clean; MCP `drive_*` written (8 of 9) but waiting on S8; phase 3 (file parse, xlsx patch,
previews job, wellrox import, CLI `drive`) not started.

## Done

| Part | Go | Rust source |
|---|---|---|
| Drive core: tree, names, move, trash/restore/purge, search, folder files, uploads (single PUT + multipart), downloads, media thumbnails, preview request/redirect, chat folders, hourly `drive.maintenance` (+ schedule) | new `server/internal/drive` (`model.go`, `repo.go`, `service.go`, `routes.go`) | `drive.rs`, `repositories/drive.rs`, `drive_routes.rs` |
| Public links: create/list/revoke, public open/unlock/folder/download, passes (HKDF of the app key), throttle scope `drive_share` | `drive/shares.go` | `repositories/drive_shares.rs`, `drive_share_routes.rs` |
| Page Drive files (`driveFile` blocks): list, resolve, insert, replace, remove, pages using a file | `drive/pagerefs.go` | `repositories/drive_refs.rs`, `page_drive_routes.rs` |
| Page files: fork fields `version`, `kind`, `can_edit`; list; versions; download a version; restore | `pagefiles/pagefiles.go`, `pagefiles/routes.go`, new `pagefiles/versions.go` | `repositories/page_files.rs`, `page_file_routes.rs` |
| Chat: `GET chat/upload-limit`, `POST chat/conversations/{id}/drive-folder` | new `chat/fork_s5_drive.go` (interface hook `chat.Drive`, set in the mount) | `chat_routes/files.rs` |
| MCP `drive_list`, `drive_search`, `drive_info`, `drive_create_folder`, `drive_upload_text`, `drive_move`, `drive_rename`, `drive_trash` | `drive/mcptools.go` (logic), new `mcp/fork_s5_drive_tools.go` (handlers) | `mcp_drive.rs` |
| Preview rows (kind, status, URLs, queue in a transaction, outputs) | new `server/internal/previews` | `previews/mod.rs` (first part) |
| File kinds (`classify`, editable, edit limits) | new `server/internal/fileparse/kind.go` | `file_parse.rs` (first part) |
| S3 calls Drive needs: presign GET/PUT/part, multipart create/list/complete/abort, HEAD size, copy, upload part | new file `platform/files/fork_s5_drive_s3.go` (S2's package, new file only) | `crates/platform/src/files/s3.rs` |
| Mount | `app/mount_s5_drive.go` | `app.rs` |

`openapi_pending_s5_drive.txt`: 51 → 8 lines (see "Left").

## Harness (fork scenarios)

- `scenarios/s5-drive-prep.sh`: Rust seed + the instance bucket on RustFS `127.0.0.1:4779` (bucket `s5drive`, prefix
  `s5`, path style) + known session tokens (owner, member, guest, outsider) + one Drive file row; prints the replay
  vars (workspace, conversations, tokens). App key in `/tmp/s5/appkey`; replay env:
  `ORBIT_APP_KEY=$(cat /tmp/s5/appkey) ORBIT_ENV=development … --env-port 0`.
- RustFS container `s5-rustfs` removed after run 1: recreate it with the two commands in the prep header.
- `s5-drive-scenarios.py` writes `s5-drive-core.json` (125 steps), `s5-drive-shares.json` (59), `s5-drive-pages.json` (65).
- `s5-drive-e2e.py`: bytes through presigned URLs (single PUT, 3-part multipart of 32 MiB, downloads, thumbnail,
  video/sheet previews queued, share download, purge deletes the object), A and B on copies of the base.
- `zz_s5.go` + one hook line in `normalize.go`: masks `X-Amz-Date`, the credential date and `X-Amz-Signature`.
  `config.json`: `drive_shares.token_hash` ignored (random; Rust vs Rust shows it).

| Run | Result |
|---|---|
| Rust vs Rust | core, shares, pages: 0 differ (shares: the random unlock `pass` is captured) |
| Rust vs Go | every status equal; bodies equal. Left: `content-security-policy` on every response (S2); Rust's startup `file.preview.backfill` job (S5 phase 3); `rate_limit_windows` row of the public share routes (S2 rate limits); page file download of `.txt` `text/plain` inline in Go vs `application/octet-stream` attachment in Rust (S2: `platform/files` download rule); page Drive file inserts need S4's schema fix (below; with it applied locally: equal) |
| e2e bytes | Rust vs Rust same; Rust vs Go same (782 lines) |

## Tests

`drive/drive_test.go`: names, part sizes/counts, multipart completion, share passes and tokens, `<orbit-data>`
escaping, tree rules (unique names any case, free names, move cycle, guests/outsiders, trash hides a tree, restore
to the top level under a free name, purge needs trashed + `drive.purge`, deletions), replace + expiry (30-day trash,
6-day uploads, someone else's upload), chat folder visibility and rescope on move. SQLite and Postgres.

## Left (next S5 session, in order)

1. Chat Drive files: `POST chat/files/drive`, `GET|POST chat/files/{id}/preview`, `GET chat/files/{id}/preview/{role}`,
   chat messages listing `chat_drive_files`, download of a Drive-backed chat file (redirect), forward copies,
   `drive_node_id`/`preview` on every chat file record. Blocked on S4 (ChatFileRecord, below).
2. File parse (`file_parse.rs`, `file_content.rs`): `GET drive/nodes/{id}/content`, `GET chat/files/{id}/content`,
   `GET|PUT pages/{page}/files/{file}/content`, MCP `drive_read`; then xlsx patch (`xlsx_patch.rs`) for sheet saves.
3. Previews job: `file.preview`, `file.preview.backfill` handlers (+ startup `queue_backfill`), converter
   (`previews/convert.rs`, ffmpeg/LibreOffice, `ORBIT_MEDIA_*` settings). Until then Go fails these job kinds
   permanently (production has them queued).
4. wellrox import (`drive_import.rs`) and CLI `drive` (`cmd/orbit/fork_drive.go`).
5. Page file download with `Range` (Rust `ranged_download_response`), chat file Range: check with S2's download.

## Needs from other areas

- **S4** (collab): `server/internal/collab/doc/blocknote-schema.json` must be the fork's
  (`apps/server/src/collab/blocknote-schema.json`): it adds the `driveFile` block. Without it every page write drops
  `driveFile` blocks (the Drive file insert answers 500 "stored page data is invalid"; existing Drive blocks vanish on
  any page save). Tested: with the fork schema, `s5-drive-pages.json` is equal Rust vs Go.
- **S4** (chat): `ChatFileRecord` (`chat/types.go`) needs the fork fields `DriveNodeID *id.ID json:"drive_node_id"`
  and `Preview *previews.FilePreview json:"preview"` (both always present, null when empty). S5 then fills them in
  `chat/files.go` and adds `chat_drive_files`.
- **S4** (chat): deleting a DM for good must purge its Drive folders in the same transaction:
  `drive.PurgeChatFolders(ctx, tx, workspaceID, conversationID, now)` (Rust `purge_chat_folders`), then
  `DeleteObjectsLater` after the commit.
- **S8** (MCP): (1) list the fork tools (`tools_fork.json`) with the `drive:read`/`drive:write` scopes
  (`drive.ToolScopes`); (2) in `calls.go` `result()`, pass a `driveToolResult` (`mcp/fork_s5_drive_tools.go`)
  through unchanged: Drive tools answer one text block in `<orbit-data>`, no `structuredContent`, as Rust.
- **S2**: `platform/files/fork_s5_drive_s3.go` is a new file in your package (presign + multipart on `S3Bucket`); keep
  or fold in. Public Drive share routes need the fork's rate limit class and log path redaction
  (`crates/platform/src/http/rate_limit.rs:430`, `log_path.rs:20`). Download headers: the fork serves only images
  inline (`INLINE_IMAGE_TYPES`), upstream Go also text/plain, video, audio.
- Small differences left on purpose (edge cases): a non-numeric `{version}` path and a bad restore body give Go
  problem JSON; Rust's axum `Path`/`Json` extractors answer plain text.
