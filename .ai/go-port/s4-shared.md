# S4 shared (`go-port-s4-shared`)

Notes of the S4 area (brief: `.ai/go-port.md`, "#### S4 shared"). The merge session folds them into `.ai/go-port.md`.

## Ported (Go, fork files marked `Fork:`)

| Feature | Go |
|---|---|
| Task followers (`GET/PUT/DELETE …/tasks/{id}/followers[/me]`), auto-follow (creator, assignees, comment author, @mentions, description mentions, recurrence copies followers), `task_commented` / `task_status_changed` notices (dedupe key with time for status changes) | `tasks/fork_followers.go`; hooks in `core_write.go`, `social_comments.go`, `shared.go`, `core_recurrence.go` |
| Task↔doc links (`…/tasks/{id}/linked-docs`, `…/pages/{id}/linked-tasks`), activity `page_title` | `tasks/fork_doc_links.go`, `core_read.go` |
| Workspace logo (`PUT/GET/DELETE …/logo`, `logo_url` in every workspace record, invitation preview `workspace_logo` data URL), Home layout, member suspension (+ `membership.removed` lifts this workspace's suspension, drops private agent memory and app sign-ins) | `workspaces/fork.go`, `store.go`, `members.go`, `invitations.go`, `routes.go`; `app/mount_workspaces.go` passes `Uploads` |
| Member record: `can_hold_custom_role`, `agent_unavailable`, `can_suspend`, guests see no custom role, `can_change_role` as Rust; profile without `pronouns` | `workspaces/members.go`, `policy/actor.go` (`SuspendMember`), `access/fork.go` (`MayHoldGrantsSQL`) |
| Roles: list only with `roles.manage`; custom role / project grant need an active ordinary non-agent member; audit metadata (`user_id`, `role_name`, `project_grants` names); grant rows carry `workspace_id`; resource type `project_grant` | `workspaces/roles.go` |
| Workspace create: no trial (`trial_started_at` 0 / users NULL, as Rust) | `workspaces/store.go` |
| Projects: creator's `projects.manage` grant only for an active ordinary member (none for service accounts, `created_by` NULL for them); a member may leave a project | `tasks/meta_projects.go`, `meta_members.go` |
| Chat: DM delete for good + `…/deletion` counts, webhook "Can read this channel" (`PUT …/webhooks/{id}/read`, `can_read`, `messages_url` on the hooks origin, hook read allowed with `can_read`), `GET …/messages/{id}/actions`, hidden DMs (`hidden` in state, `PATCH state {hidden}`, open/send shows again) | `chat/fork.go`, `webhooks.go`, `routes_events.go`, `state.go`, `store.go`, `conversations.go`, `messages.go`; `app/mount_chat.go` uses `HTTP.HooksOrigin()` |
| Records: notification (no `import_*`, `github_actor_login`, `task_status_*`), comment (`github_author_login`, `github_author_avatar_url`), token API task (no `completed_at`, `creator_*`, `external_id`), public comment (no `external_id`), token notifications (no `import_*`, `github_*`) | `tasks/records.go`, `social_comments.go`, `tokenapi/zz_d8b.go`, `tokenapi/notifications.go`, `publicapi/routes_views.go` |
| Public API: upstream-only routes off (docs descendants/permanent/trash empty/templates/formula/rows move, teamspace writes, task trash empty, project permanent/members, exports, all public mail); `tasks:manage` / `docs:manage` on the fork's routes (path ids checked first); no `tasks:import` body fields, no `duplicate_of_id` (unknown field → 400); project key taken → 400; `permanent=true` needs `tasks:manage` (`insufficient_scope`); workspace views need an all-projects token | `publicapi/fork.go`, `routes.go`, `idempotency.go`, `core.go`, `projects.go`, `problems.go`; `tokenapi/*` (manage scopes as Rust's token_api) |
| Auth: provider sign-in, connected accounts, passkey app handoff off; password required in 2FA setup/disable/recovery codes and passkey register start (400 before 401, as Rust) | `identity/fork.go`, `providers.go`, `passkeys.go`, `twofactor_routes.go` |
| Billing: `GET /api/v1/billing/trial` off | `billing/routes.go` |
| "Suggest a change": `/api/v1/admin/improvements[/settings|/{id}/withdraw]` (undocumented, as Rust), CLI `orbit improvements list|update` | `improvements/`, `app/mount_s4_improvements.go`, `cmd/orbit/fork_commands.go` |
| Page markdown repair: CLI `orbit pages repair-markdown [--dry-run]` (exclusive database) | `pages/fork_markdown_repair.go`, `cmd/orbit/fork_commands.go` |
| `openapi_pending_s4_shared.txt`, `openapi_extra_s4_shared.txt` | both empty |

`cmd/orbit/main.go` has one fork line: `run()` asks `runForkCommand` (`fork_commands.go`) first. **S5: add `drive` to
`forkCommands` in an `init()` of your own file** (`forkCommands["drive"] = forkSpec{run: …}`).

## Needs from other areas

- **S2**: the CSP header differs on every response (Rust: `script-src 'self' 'sha256-…'`, `style-src-attr 'unsafe-inline'`,
  `img-src … https:`, `frame-src … youtube-nocookie`, `media-src …`, `form-action 'self' https://github.com`); it is
  the only remaining difference of the d2/d3/d4/d6 scenarios. Also `x-frame-options`/`referrer-policy` on some
  public API answers.
- **S5**: `chat.SetChatDrivePurge` (call it from your mount with `drive`'s purge): DM delete for good must purge the DM's Drive folders in
  its transaction (Rust `drive::purge_chat_folders`; its count goes to the audit `drive_nodes`). Without it a DM with
  Drive nodes cannot be deleted (FK). Jobs `drive.maintenance`, `file.preview.backfill` and their schedules (only
  in A in every scenario).
- **S7**: job/schedule `agent.sign_in_notices` (only in A in every scenario).
- **S8**: `tasks:manage` / `docs:manage` must parse and be granted for S4's scope checks to pass for real tokens;
  MCP must map `tokenapi.ErrPurgeNeedsManage` (Rust text: "Deleting a task forever needs a connection with the Manage
  level for tasks (tasks:manage). Reconnect and choose Manage, or leave out permanent to move the task to the trash.")
  and the new `ForbiddenError` of workspace views. A token whose scopes include an upstream-only scope
  (`workspace:export`) must be refused (Rust 401), d8a-core step 12.
- **S3**: S3 tried `hooks.PushBadgeChanged` in `tasks/routes_social.go` (mark read): send the exact edit as a note and
  S4 adds it.
- **S2**: `platform/files.DownloadMetadataFor` serves text and other types inline with a sniffed type; the Rust fork
  keeps the stored media type and serves only `INLINE_IMAGE_TYPES` inline (d8a-content-files: `note.txt` is
  `application/octet-stream`, `attachment` in Rust; `text/plain`, `inline` in Go). The stored `media_type` of an
  upload differs too (Rust `application/octet-stream` for `.txt`).

## Results (2026-12-06)

Harness base: `rust-orbit seed` (Rust `orbit:b1933fe`, development) copied to `data/orbit.sqlite`, then the
upstream `dX-prep.sh sqlite` scripts. A = Rust, B = Go. "Clean" = only the CSP header (S2) and the S5/S7 job and
schedule rows differ.

| Scenario | Rust vs Rust | Rust vs Go |
|---|---|---|
| `fork-s4-workspaces.json` (49 steps: Home layout, logo, suspension, improvements; base `d2-prep.sh`) | clean | clean |
| `fork-s4-tasks.json` (38: followers, notices, linked docs/tasks, activity; base `d3-prep.sh`) | clean | clean |
| `fork-s4-chat.json` (35: hidden DMs, webhook read, hook post, DM delete; base `d6-prep.sh`, `--config scenarios/fork-s4-chat-config.json`: webhook `url` volatile) | clean | clean |
| d2 workspaces, members, roles, invitations, audit, guest-join | clean | clean |
| d3 tasks, comments-notifications, projects, relations, subissues, statuses-labels, views, cycles-milestones, fields, filter, time-entries, recurrence | clean | clean |
| d4 pages, comments | clean | clean |
| d6 chat conversations, messages, state, extras-hooks | clean | clean |
| d1-auth | 1 table (random registration token) | same + CSP |
| d8a core, planning ×4, content docs/files | clean | 5 steps left: 3 file downloads (S2 `DownloadMetadataFor`), `GET /me` with an upstream-only scope (S8), 1 invalid-cursor 400 body; 1 audit row without `api_token_id` (d8a-planning-projects, not found yet) |
| `diffh routes` | — | 535 same, 2 differ (S5 Drive routes), 72 not ported (S5/S6/S7); the 4 auth-order cases are the same now |

Tests: `go test` of tasks, workspaces, chat, publicapi, tokenapi, identity, policy, pages, views, billing on SQLite
and Postgres green; app, cmd/orbit green; `go build ./server/...`, `go vet` of the touched packages, `gofmt -l` clean.
Skipped with a `Fork:` reason: public mail tests (mail off), provider sign-in tests and the passkey app handoff part
(off); 4 public API tests skip until S8's manage scopes parse (`requireManageScopes`, they run again after the merge).
CLI: `orbit improvements list|update`, `orbit pages repair-markdown --dry-run` print what Rust prints.

## Left

- Personal export (brief: "match Rust"): Rust allows one export per workspace and lists the workspace's exports; Go
  (package `workspaceexport`, not in the ownership map) limits and lists per caller. Not checked by a scenario yet.
- d8a: the audit row without `api_token_id` (one plan/project write in d8a-planning-projects), and the invalid-cursor
  body of `GET /projects/trash?cursor=` (Rust: empty 400 body).
- Upstream scenarios not run: d6 live/realtime/files/images/safety, d4 files/collab/export, d2a, d8b (S8), w5 (its
  prep needs upstream mail data), MCP docs/setup/time tools (`mcp/fork_s4_*.go`, S8 does `tools.json`).
- Rust tests of business rules not ported as Go tests yet (followers, linked docs, suspension, logo are covered by the
  fork scenarios only).

## Round 2 (S4b, branch `go-port-s4b-shared`, 2026-12-07)

### Ported

| Item | Go | Rust source |
|---|---|---|
| **Security**: agent card rules on database rows: relation writes only to databases on the card (`relation_targets_allowed`, create + update row), related pages outside the card hidden on every row read (query, created/updated row, doc `values`): relation emptied + `hidden_links`, its rollups and all formulas `null`, other `{id, title}` pages dropped | `tokenapi/fork_agent_databases.go`, `databases.go`, `docs.go` (`rowValues`); helper `databases/fork_s4b_related.go` (`RelatedPageID`) | `token_api/databases.rs` |
| **Security**: Drive files in doc Markdown: names only for a reader with Drive access; an agent without `drive:read` sees every file locked (`*Locked Drive file*`); trashed/deleted `*File not available*`; the Markdown merge of a doc update keeps a `driveFile` block whose line is unchanged and replaces it when the line changes | `collab/doc` (`DriveFileResolver`, `DriveFileLink`, `driveFile` in export + merge), `tokenapi/fork_drive_links.go`, `docs.go` (read and update) | `token_api.rs` `doc_links`, `export/markdown.rs`, `collab/markdown_merge.rs` |
| Drive file names in page and workspace exports (Markdown) | `export/fork_s4b_drive.go`, `export/plan.go` (`Source.DriveFiles`), `pageexport/fork_s4b_drive.go`, `load.go` | `repositories/page_export.rs` `load_drive_files`, `export/mod.rs` |
| S7's agent hooks: `AgentTaskAssigned` (create + assignee change; `automated` = agent session or service account), `AgentTaskCommented`, `AgentTaskDeleted` (task + sub-issues), `AgentProjectDeleted`, `AgentMayUse` (assign: like an unknown assignee; DM open: 404), `require_dm_agents_usable` on DM sends (403 "Only the people on this agent's list can use it.") | `tasks/fork_s4b_agents.go`, `core_write.go`, `social_comments.go`, `core_trash.go`, `meta_projects.go`; `chat/conversations.go`, `messages.go`, `safety.go` | `repositories/tasks.rs` 2293, 4422, 3742, 3190, 1161, 4990; `conversations.rs` 500; `safety.rs` 386 |
| Chat search filters of the web app: `mentions_me`, `has_link`, `threads_only`, `sort=newest|oldest` (other value: 400 invalid query); web route only (public API and MCP do not take them in Rust either) | `chat/search.go`, `routes_messages.go` | `repositories/chat/search.rs`, `chat_routes/messages.rs` |
| Task update audit `changes.assignees` from the request (a label rule's assignees are not listed) | `tasks/core_write_validate.go` | `tasks.rs` `updated_fields` |
| Bulk task update audit row through `recordWrite` (`api_token_id` of a token write) | `tasks/core_write.go` | `tasks.rs` `update_many_tasks` |
| Workspace export as Rust: one active export per workspace (whoever started it), Rust's 409 text, no `mode` in the record JSON, audit metadata `{}` | `workspaceexport/export.go`, `routes.go` | `workspace_export/mod.rs`, `workspace_export_routes.rs` |
| Chat button click body: `values` optional again (merge round 1 made it required: every click without `values` was 400) | `chat/routes_interactions.go` | `chat_routes/interactions.rs` |

Not changed, on purpose:
- `task_status_changed` on the support reply path (S6's note): Go's `updateTaskInTx` already writes it with Rust's rule
  since the S4 merge (S6 wrote the note before it).
- Member list `agent_unavailable` and the private-memory drop at member removal: `workspaces` keeps its own SQL (same
  text as `agent.UnusableAgentSQL` / `agent.DropPrivateMemory`), so it works without the agent mount.
  **S7b**: `hooks.AgentDropPrivateMemory` has no caller; delete it or keep it unused.

### Needs from other areas (Round 2)

- **S6b** (`mailer`): the invitation email with the workspace logo (Rust `mail.rs` `templates::invitation(…, logo)`:
  `multipart/alternative` = plain text + `multipart/related` (HTML with `<img src="cid:logo" width="48" height="48"
  style="border-radius:10px">` + the inline logo part `Content-ID: <logo>`), only when the workspace has a logo). Give
  `mailer.Invitation` an optional `*EmailImage{MimeType, Bytes}` (or a `InvitationWithLogo`); S4 then passes the logo
  that `workspaces/fork.go invitationLogo` already reads for the preview.
- **S5b** (`chat/files.go`): a chat file download by an agent session (`agentctx.Of(ctx) != nil`) serves only
  `image/*`; others 403 "The agent downloads only images from chat; it reads other files with their content." (Rust
  `chat_routes/files.rs` download, `SessionAgent`).
- **S7b**: `hooks.AgentDropPrivateMemory` has no caller (S4 deletes `agent_memory_scopes` in `workspaces/fork.go`).
- **S2b** (`httpx`): a problem's `instance` is the raw path in Go; Rust task routes format it from decoded path
  parameters (`GET …/tasks/%20rd-2%20` → Rust `…/tasks/ rd-2 `, d3-tasks-read step 5). Only paths with escaped
  characters differ.
- **Harness**: a capture of a JSON `null` becomes the text `<nil>` in the next path (`fmt.Sprint(nil)`); hyper
  refuses the raw `<`/`>` with an empty 400 before any Rust code, Go answers `invalid_cursor`. It shows on every
  "next page" step when the base has no next page (d3-tasks-read 54–129, d8a-planning-projects 82). Not a server
  difference; a base with more rows, or `capture` that skips null, avoids it.

### Results (2026-12-07)

Harness: A = Rust `orbit:b1933fe` (`/orbit` from the image), B = Go of this branch (API only), base = `rust-orbit seed`
(development) + the upstream `dX-prep.sh sqlite` scripts, run with `--env-port 0` and an own `ORBIT_APP_KEY`.
"Clean" = only the CSP script hash (no web build in B) and the S5/S7 job and schedule rows differ. Scratch scripts
(not committed): `/root/ops/go-port/s4b-scripts/` (`prep.sh` runs a prep script with its own `/tmp` paths, `pair.sh`
one replay, `filt.py` the filter).

| Scenario | Rust vs Go |
|---|---|
| `fork-s4b-chat-search.json` (new, 35 steps, base `d6-prep.sh`; Rust vs Rust clean) | clean |
| `fork-s4-workspaces`, `fork-s4-tasks`, `fork-s4-chat` | clean |
| d2 workspaces, members, roles, invitations, audit, guest-join | clean |
| d3 tasks, comments-notifications, projects, relations, subissues, statuses-labels, views, cycles-milestones, fields, filter, time-entries, recurrence | clean |
| d3 tasks-read | 1 step: `instance` of an escaped path (S2b note); 18 steps: harness `<nil>` cursor (note above) |
| d6 chat conversations, messages, state, live, realtime; extras hooks (was 12 steps: click `values`), images, safety (was 4: reports text) | clean |
| d6 extras files; d4 files; d8a content files | only the download headers of `.txt` files (S2b `download_metadata`) |
| d4 pages, comments, export-errors, collab-socket, collab-recorded (449) | clean |
| d8a core, content docs, content db, planning setup / social / fields-views | clean |
| d8a planning projects | clean except the harness `<nil>` cursor step 82 (was: bulk audit row without `api_token_id`) |
| S6's `fork-s6-label-rules` | clean (was: audit `changes`, members fields, creator follows) |
| S6's `fork-s6-support` (SMTP stand-in on 4772) | clean (`task_status_changed` on the reply path equal) |
| d2a attachments, icons, storage | not run: `d2a-base.sh` calls the upstream project API (and its exit trap `kill 0`s the caller when the server did not start); attachments/icons/storage are mostly S2's |

Tests: `go test -count=1 -p 2` of tasks, chat, workspaces, workspaceexport, tokenapi, publicapi, collab/..., databases,
export, pageexport, app, cmd/orbit: **SQLite ok, Postgres ok**; `go build ./server/...`, `go vet` of those packages,
`gofmt -l server` clean. New Go tests: `publicapi/fork_agent_card_test.go`
(`TestAnAgentCardHidesRelatedRowsAndDriveNames`), `collab/doc/fork_drive_file_test.go`,
`tasks/fork_s4b_agents_test.go`, `tasks/fork_s4b_followers_test.go` (the 5 Rust follower tests),
`tasks/fork_s4b_doc_links_test.go`, `workspaces/fork_s4b_test.go` (suspension rules, logo rules),
`chat/fork_s4b_test.go` (search filters, agent DMs), `workspaceexport` (one export per workspace).

### Left (S4)

- Invitation email with the logo: waits for S6b's `mailer` part (needs above).
- Workspace export archive: Go writes upstream's archive layout (`manifest.json` with `mode`, …); the Rust fork's
  archive differs (`workspace_export/archive.rs`). Not compared entry by entry yet (`d4-export-compare.py` covers
  page exports only).
- The agent rules (card, hooks) have Go tests only; a harness scenario needs agent profiles and cards (S7b/S8b).
- d2a scenarios (see table); a fork-shaped `d2a-base.sh`.

## Round 3 (S4c, branch `go-port-s4c-shared`, 2026-12-07)

Harness: A = Rust `orbit:b1933fe`, B = Go of this branch (API only), base = `rust-orbit seed` (development) + the
prep scripts, `--env-port 0`, own `ORBIT_APP_KEY`. "Clean" = only the CSP script hash (no web build in B) and the
S5/S7 job and schedule rows differ (filter `/root/ops/go-port/s4b-scripts/filt.py`). Scratch scripts (not
committed): `/root/ops/go-port/s4c-scripts/` (`prep.sh` converts every prep script to S4c's paths, key, Rust binary
and `s4c_*` template names; `pair.sh` one replay, `pg:<template>` for Postgres; `loop-export.sh`, `run-d2a.sh`,
`run-w5.sh`, `prep-pg.sh`, `run-pg.sh`). No `psql` on the VM: a wrapper runs it in the `orbit-dev-pg` container.

### Fixed

| Item | Cause | Go |
|---|---|---|
| **Go stopped answering in `d4-export-errors`** (1 of 3 runs in merge round 2; here 2 of 20 before, **0 of 20 after**) | Not the export: the weekly integrity job (`integrity.weekly`, due at start) ran `PRAGMA integrity_check`, and modernc's SQLite **3.54.1** returns the row `fts5: checksum mismatch for table "page_search"` on a pooled connection whose FTS5 cache is older than another connection's write (a fresh connection says `ok`; FTS5's own `integrity-check` passes; the file is fine). Rust's bundled 3.46 does not report this. Go took it as damage and stopped the server (`background service failed: weekly full database integrity check failed`), as it should on real damage. On production (many page writes) this would have stopped Go on the first weekly check. | `platform/integrity/integrity.go` `fts5Table` also takes this line, so it is confirmed with FTS5's own `integrity-check` command under the write lock, as the "malformed inverted index" lines already were. Regression test `fork_s4c_fts5_test.go` (reader with an old FTS5 cache + writer, then `Full` on the reader: failed before with the exact production error). **Edit in S2's package** (brief gave it to S4c; S2c: do not touch this function). |
| d2a-attachments 52, d2a-storage 3: comment record of `POST …/comments/attachments` | no `github_author_login`, `github_author_avatar_url` | `attachments/store.go` `CommentRecord` has both (null) |
| d2a-icons 13: empty `file` field on `PUT …/projects/{id}/icon` | Go 400 `invalid_multipart`; Rust 422 `invalid_icon` (only a missing field is `invalid_multipart`, `read_image_upload`) | `attachments/icons.go` |
| w5-w5c-auth step 21: deleted account | Go wrote upstream's `!` into `password_hash`; Rust writes its `NO_PASSWORD` (an argon2id hash no password matches) | `identity/account.go` |

New committed prep scripts: `scenarios/fork-s4c-d2a-base.sh` (the d2a base for the fork: runs a given Rust binary
with the shell's env, takes the seed as an argument, its exit trap stops only its own server; the upstream one read
the dev server's env and `kill 0`ed the caller), `scenarios/fork-s4c-w5c-prep.sh` (w5c without the upstream mail and
importer rows; the authenticator secret sealed with the shell's `ORBIT_APP_KEY`).

### Results

SQLite (Rust vs Rust clean for every scenario below first):

| Scenario | Steps | Rust vs Go |
|---|---|---|
| `d4-export-errors` ×20 (`--keep -v`) | 15 | **20 of 20 clean** (before the fix: 2 of 20 B gone at step 14, integrity job `dead`) |
| `d1-auth` | 52 | clean (1 table: the random registration token, as Rust vs Rust) |
| `d2a-attachments`, `d2a-icons`, `d2a-limits` (fork base; limits with `ORBIT_UPLOAD_MAX_*` and 2000 bytes headroom) | 79, 33, 9 | **clean** (after the fixes) |
| `d2a-storage` | 58 | 3 steps: `largest_files[].uses` of the project icon → **S2** (below) |
| `w5-w5a-account` | 74 | 1 step accepted: TOTP setup for a user with no usable password (planted `!` hash): Rust **500** (its argon2 parser fails on `!`; the fork cannot make such a user except by hand), Go 401 `reauthentication_required` |
| `w5-w5a-pubhooks`, `w5-w5a-teamspaces` | 105, 90 | clean |
| `w5-w5c-auth`, `-chat`, `-docs`, `-export` (fork prep, with their configs) | 22, 12, 5, 9 | clean (auth after the fix) |
| `w5-w5c-admin` | 3 | `admin/settings` `storage.checking` (Rust `true`, Go `false`) → **S2c** (known) |
| `w5-w5c-mail`, `w5-w5c-imports` | — | not run: mail and importers are off in the fork |
| `w5-w5d-ws` (websockets, dev seed) | 331 | clean |
| `w5-w5e-oauth` | 155 | clean; 5 "not ported" are non-API paths (`/oauth/`, `/oauth/authorize/`, `/.well-known/…/mcp`, `…/oauth-protected-resource/`, `…/other`) where Rust answers the SPA `index.html` (200) and the API-only Go 404: build artifact |
| `w5-w5e-oauth-limits`, `w5-w5e-scopes` | 31, 2,791 | clean |
| `w5-w5e-mcp` | 192 | 1 step: `create_comment` result has `external_id: null` in Go → **S8** (below) |

Postgres (`--pg-template`, templates `s4c_*` made by the preps' `pg` mode with Rust `migrate run` + `seed`), Rust vs Go:

| Scenarios | Steps | Result |
|---|---|---|
| d2 workspaces, members, roles, guest-join, audit, invitations; `fork-s4-workspaces` | 478 | **clean** |
| d3 tasks, comments-notifications, projects, relations, subissues, statuses-labels, views, cycles-milestones, fields, filter, time-entries, recurrence, tasks-read; `fork-s4-tasks` | 2,045 | **clean** |
| d4 pages, comments, files, export-errors, collab-socket, collab-recorded | 680 | **clean** |
| d6 conversations, messages, state, live, realtime, extras hooks/files/images/safety; `fork-s4-chat`, `fork-s4b-chat-search` | 1,533 | **clean** |
| d8a core, content docs/db/files, planning setup/projects/social/fields-views | 1,109 | **clean** except d8a-planning-projects step 82 (harness `<nil>` cursor, as on SQLite) |

Tests: `go test -count=1` of `identity`, `attachments`, `platform/integrity`: SQLite ok, Postgres ok; `go vet` of
those packages and `gofmt -l server` clean.

### Needs from other areas (Round 3)

- **S2** (`workspacestorage/store.go` `largestFileUses`): Rust's `LARGEST_FILE_USES`
  (`apps/server/src/repositories/workspaces.rs` 329) also lists `page_file_versions` (`UNION`, kind `page`/`private`
  as `page_files`), `workspace_logos` (kind `logo`, no names) and `project_icons` (kind `project_icon`, title = the
  project's name); Go has none of the three, nor the `logo` / `project_icon` kinds (d2a-storage 10, 13, 28).
- **S2**: the integrity fix above is in your package (`platform/integrity`); keep it at the merge.
- **S8** (`mcp/tools_tasks.go` `commentOut`): no `external_id` (Rust's MCP comment output has none; w5-w5e-mcp 129).

### Left (S4)

- Invitation email with the logo and the workspace export archive layout (Round 2 "Left") unchanged.
- `w5-w5c-mail`, `w5-w5c-imports`, `d8a-import`, `d6-push*`: upstream-only features, off.
