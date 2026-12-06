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
