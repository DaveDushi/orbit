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

## Round 2 (S5b, branch `go-port-s5b-drive`, 2026-12-07)

Every S5 row of the Round 2 table is ported. `openapi_pending_s5_drive.txt` is empty (8 → 0).

| Part | Go | Rust source |
|---|---|---|
| Chat Drive files: `POST chat/files/drive`, `GET/POST chat/files/{id}/preview`, `GET …/preview/{role}` (Drive output → 307 to the bucket, stored output → ranged download `<stem>.mp4/jpg/pdf`), `chat_drive_files` in every listing (`loadFiles` reads both tables), Drive-backed download (307, `?inline=true` drops the download name, 410 `file_deleted` when the node is trashed or gone), forward copies (`chat_drive_files` rows too), `drive_node_id` + `preview` on every chat file record, preview queued on upload (`previews.QueueIn`) | `chat/files.go`, `chat/routes_files.go`, `chat/fork_s5_drive.go` (`DriveHooks.ObjectURL`), `app/mount_s5_drive.go` | `chat_routes/files.rs`, `repositories/chat/files.rs` |
| Agent session download of a chat file: images only (403 `chat_forbidden`), `agentctx.Of` | `chat/routes_files.go` | `chat_routes/files.rs` (the S4b row "chat file download by an agent session") |
| Ranged downloads (one `Range`, 206, `Accept-Ranges`, `Content-Length`; 410 without ranges) for chat files, preview outputs and page files (`DownloadSized`) | new `attachments/fork_s5_range.go`, `pagefiles/routes.go` | `attachment_routes.rs ranged_download_response` |
| File parser: csv/tsv (own reader = the csv crate's rules, delimiter/CRLF/BOM style, writer with `QuoteStyle::Necessary`), text (characters, `valid_utf8`), xlsx (own streaming reader: shared strings, inline strings, date styles built-in 14–22/45–47 and custom codes, formulas, booleans, `#ERROR`, Rust float text), xls (`github.com/extrame/xls`), docx (`word/document.xml`), PDF (`github.com/ledongthuc/pdf`), zip-bomb limit, cell limit, 8 MiB per read | new `fileparse/parse.go`, `xlsx.go` | `file_parse.rs` |
| Parse in a child process `orbit parse-file` / `orbit patch-xlsx` (empty environment, 20 s, CPU 30 s, no core, 64 MiB answer), 2 parses per server, 10 s queue (`file_busy`) | `fileparse/child.go`, `limit_*.go`, `reader.go`; dispatch in new `cmd/orbit/fork_drive.go` (`init`, before any option is read) | `file_parse.rs run_child`, `file_content.rs` |
| xlsx patch (only the edited `<c>`, `fullCalcOnLoad`, other entries copied raw, formulas/table headers/protection refused, dates as serials, read back) | `fileparse/patch.go` | `xlsx_patch.rs` |
| Content routes: `GET drive/nodes/{id}/content`, `GET chat/files/{id}/content`, `GET/PUT pages/{page}/files/{file}/content` (text / rows / xlsx `edits`, a save = a new version, `page.file_saved`, same bytes = no version) | `drive/fork_read.go`, `chat/routes_files.go`, new `pagefiles/content.go` | `drive_content_routes.rs`, `chat_routes/files.rs`, `page_file_routes.rs`, `repositories/page_files.rs save` |
| MCP `drive_read` (text/rows/PDF/Word, SVG as text, images as image content, larger JPEG/PNG/WebP made smaller with `files.ShrinkImage`); deleted from `pendingTools` | `drive/fork_read.go`, `mcp/fork_s5_drive_tools.go`, `mcp/fork_agents.go` | `mcp_drive.rs read` |
| `external.FileReader` for S8's `get_message_file`: `external.ParserReader{}` | new `agent/external/fork_s5_reader.go` | `file_content.rs` |
| Previews: `file.preview` (ffprobe/ffmpeg remux or H.264 encode + poster, LibreOffice PDF in `unshare --net` + `prlimit --as`, outputs as blobs for chat files or bucket objects for Drive files, last try marks `failed`), `file.preview.backfill` (fix octet-stream chat files by their bytes, queue missing chat video previews) + queued at every start, `ORBIT_MEDIA_*` (unknown key or bad value stops the server, as Rust) | new `previews/settings.go`, `convert.go`, `service.go`; new `app/mount_s5_previews.go` | `previews/mod.rs`, `convert.rs`, `settings.rs`, `app.rs` |
| wellrox-cloud import + `orbit drive import-wellrox-cloud --workspace --d1-export [--dry-run]` (exclusive database; backup first) | new `drive/fork_import.go`, `cmd/orbit/fork_drive.go` (`forkCommands["drive"]`) | `drive_import.rs`, `cli.rs drive` |
| `apitokens.DriveConversationSQL` in Drive reads (one copy; run 1 had a local one) | `drive/repo.go` | `agent_scope.rs` |

### Choices and differences left on purpose

- **Child memory limit:** Rust sets `RLIMIT_AS` 1.5 GiB. The Go runtime reserves address space at start and fails at
  random under that limit (28 of 40 runs: "runtime: cannot allocate memory"). Go sets `RLIMIT_DATA` 1.5 GiB (+
  `debug.SetMemoryLimit`): 0 of 60 failed, and a never-ending input still stops at the limit.
- **PDF text** comes from another library (pdf_extract → ledongthuc/pdf): line breaks and spaces can differ.
  **xls** cell text comes from extrame/xls (calamine formats numbers and dates itself): can differ for dates and
  floats. xlsx, csv, text and docx answers were equal Rust vs Go in the scenario.
- **Patched xlsx bytes:** Go's `archive/zip`/deflate write other bytes than the Rust zip crate (2303 vs 2221 bytes
  for the same edits); the cells read back the same. Size and hash of the new version differ.
- Invalid query strings and JSON bodies: Rust's axum extractors answer plain text (`Failed to deserialize …`), Go a
  problem JSON with the same status (as run 1).
- Lossy UTF-8: Go replaces each invalid byte with one U+FFFD; Rust one per maximal invalid sequence (only for
  truncated multi-byte sequences).

### Harness

- New `scenarios/s5b-files-scenarios.py` → `s5b-files.json` (95 steps): chat uploads (csv, xlsx, docx, txt, mp4),
  preview rows, Range downloads, content in parts with every query error, preview routes, Drive attach refusals,
  forward copies, Drive node content, page file content and saves (text, rows, xlsx edits, conflicts, refusals,
  lock). Base: `s5-drive-prep.sh` (RustFS `s5-rustfs` on 4779). Replay with the converters off on both sides:
  `ORBIT_MEDIA_SOFFICE=/nonexistent ORBIT_MEDIA_FFMPEG=/nonexistent ORBIT_MEDIA_FFPROBE=/nonexistent`.

| Run | Result |
|---|---|
| s5b-files Rust vs Rust | 95 steps, 0 differ, 0 tables differ |
| s5b-files Rust vs Go | every status equal except none; parse bodies (csv, xlsx, docx, text) equal. Differences: `content-security-policy` (S2); upload media type `text/csv`/xlsx/`application/zip`/`video/mp4` vs `application/octet-stream` and download `text/plain` inline vs attachment (S2b row 1: one name-based detection for uploads, `download_metadata`) — this makes Go queue a document preview for the docx (`application/zip` in Rust gets none) and not join the mp4's video preview, so later ids shift by one; plain-text extractor bodies (4 steps); patched xlsx size (above) |
| s5-drive-core / shares / pages Rust vs Go (new build) | only `content-security-policy` (S2) and one page file version download `text/plain` inline (S2b) |

### Tests

`fileparse/fileparse_test.go` (the Rust tests of `file_parse.rs` and `xlsx_patch.rs`), `previews/previews_test.go`
(kinds, extensions, ffmpeg/LibreOffice commands, probe, settings), `drive/fork_import_test.go` (SQL words, names,
keys, a full import: dry run, run, second run), `chat/fork_s5b_files_test.go` (preview row + job, Range, content,
skipped preview job, refusals).

Package tests: `chat`, `drive`, `previews`, `fileparse`, `mcp`, `agent/external`, `attachments`, `app`,
`cmd/orbit` green on SQLite and on Postgres (`ORBIT_TEST_POSTGRES_URL`, dev Postgres 15432); `publicapi`,
`tokenapi`, `notion`, `agent` green on SQLite. `go build ./server/...`, `go vet` of these packages, `gofmt -l
server` clean. `diffh routes` (Rust `orbit:b1933fe` vs Go, seeded base): 609 probed, 606 same, **0 not ported** (was
7), 3 differ: only Rust's plain-text extractor bodies (same status): the 2 page file version routes (run 1) and
`PUT …/files/{file_id}/content` (axum `Json`, 422).

### Left

Nothing of the S5 rows. Open only through other areas: S8's one line for `get_message_file` and S2b's upload media
types (below). Not checked with real converters in the harness (the scenario turns them off on both sides, so
both answer `skipped`); the preview job is covered by the Go test and a manual run.

### Needs from other areas

- **S8** (`app/mount_mcp.go`): `agents.Reader = external.ParserReader{}` after `external.New(…)`, so
  `get_message_file` reads PDF, Word, workbooks and CSV (today only plain text).
- **S2b** (row 1): with the fork's name-based upload detection, chat files get Rust's media types and previews; then
  re-run `s5b-files.json` (the shifted ids go away).
- **S4b**: nothing left from S5 (the chat file agent rule is done in `chat/routes_files.go`).

## Round 3 (S5c, branch `go-port-s5c-drive`, 2026-12-07)

### The `s5b-files` id cascade: a harness artifact, not a server row

- Step 16 (`GET chat/files/{id}?inline=maybe`): Rust's axum extractor answers plain text, Go a problem JSON with
  `"request_id": "<uuid v7>"`. When the two bodies have other types, `comparePayloads` normalizes the whole JSON as
  one text (`payloadText` → `String`), and there the in-text UUID regex gave the request id the next `<id:N>` before
  the request-id replacement at the end. So Go's side used one id number more, and every later id (message,
  attachments, pages, DB rows) was shifted by one. Fix: `normalize.go` gives a known request id `<request-id>` in
  text too (test `TestRequestIDInTextTakesNoIDNumber`). Go writes no extra row.
- The brief's guess (Rust stores `skipped` at upload) is wrong: both servers queue a `pending` row + `file.preview`
  job in the upload transaction (`queue_in` = `QueueIn`), and both mark `skipped` in the job when the tool is missing
  (`Outcome::of(ToolError::Missing)`). The `pending` (Rust) vs `skipped` (Go) in steps 6/7/19/20 was a race: Go's
  runner starts the job sooner than Rust's 100 ms poll; the scenario read the status right after the uploads.
  Fix: new optional `until` on an `http` step (`{"pointer": "/status", "not": "pending", "timeout_ms": …}`, default
  120 s): the step is sent again until the value changes, only the last answer is compared (`zz_s5.go`; one field in
  `scenario.go`, one call in `side.go`). The preview steps of `s5b-files` wait so (and the docx preview is read too).
- Converter noise masked in the harness (`zz_s5.go`, hooks in `normalize.go` and `yjs.go` `Binary`): a LibreOffice
  PDF's `/CreationDate`, `/ID` and `/DocChecksum` (new on every run; test `TestPDFVolatilePartsAreMasked`), and
  ffmpeg's `@ 0x…]` pointers in a failed preview's `detail`.
- Shared harness files edited (merge note): `normalize.go` (request id in text; `presignedQuery` → `s5Text`),
  `scenario.go` (`Until` field), `side.go` (`do` → `doHTTPUntil`), `yjs.go` (`pdfVolatile` line), `harness_test.go`.

### Real converters (ffmpeg 6.1.1, LibreOffice 24.2.7.2 on both sides)

- `s5b-files` now has 104 steps: 8 new steps at the end (old step numbers kept) upload a real H.264 mp4 (remux path)
  and an MPEG-4 Part 2 avi (H.264 encode path), wait for the preview, and fetch `play` and `poster`. The generator
  needs ffmpeg (bit-exact flags).
- `s5-drive-e2e.py`: after the old flow, a real mp4 and a real docx go to Drive; it waits for the job and notes each
  output object (status, size, sha256; PDF date/id/checksum masked).

| Run (A = Rust `orbit:b1933fe`) | Result |
|---|---|
| s5b-files, converters off, Rust vs Rust | 104 steps, 0 differ, 0 tables |
| s5b-files, converters off, Rust vs Go | only the accepted ones: steps 17, 33, 34, 59, 77 (Rust's plain-text extractor bodies, same status), 82, 83, 87–89 + 4 tables (patched xlsx bytes) |
| s5b-files, converters on, Rust vs Rust | 0 steps differ; 2 tables: the preview PDF blob's sha256 (`attachment_blobs`, `pending_uploads`; LibreOffice's date/id are in the stored bytes) |
| s5b-files, converters on, Rust vs Go | same accepted steps; csv/xlsx previews `ready`, PDF (step 45) equal after the mask, broken mp4 `failed` with the same detail, real mp4/avi `play` + `poster` byte-equal; tables: the xlsx bytes + the PDF blob sha256 (as Rust vs Rust) |
| s5-drive-core, converters on | Rust vs Rust 0; Rust vs Go only `content-security-policy` (S2), 0 tables |
| s5-drive-shares, s5-drive-pages, converters on, Rust vs Go | only `content-security-policy`, 0 tables |
| s5-drive-e2e.py, converters on | Rust vs Rust same; Rust vs Go **same** (993 lines: Drive mp4 play/poster and docx PDF in the bucket equal) |

No Go server change was needed. Left (accepted, unchanged): Rust's plain-text extractor bodies, patched xlsx bytes;
LibreOffice PDF bytes differ in date/id between any two runs (also Rust vs Rust).
