# S6 support, apps, GitHub — notes (branch `go-port-s6-support-apps-github`)

Session 2026-12-06, base `go-port` a9aec5c5f. The merge session folds this file into `.ai/go-port.md`.

## Ported (Go)

| Feature | Go | Rust source |
|---|---|---|
| Label rules: 5 routes, rules on every task label path (create, update = only added labels, GitHub sync, Discord), owner switch `owner:<name>`, unassign on GitHub label removal, assign notice + audit `task.assigned_by_rule` | `tasks/fork_s6_label_rules.go`, `tasks/fork_s6_label_rule_routes.go`, `app/mount_s6_label_rules.go` | `label_rule_routes.rs`, `repositories/label_rules.rs` |
| GitHub task labels (one way, `github_task_labels`), webhook label extraction | `tasks/fork_s6_github_labels.go`, `integrations/fork_s6_comments.go` (`githubTaskLabels`) | `repositories/tasks.rs` `sync_github_labels_in_tx`, `integration_routes.rs` |
| Support desk: 10 routes (mailbox CRUD/rotate/test, ticket, reply, retry, inbound hook), threading (signed Message-ID, earlier email, subject tag from the customer), forward rules (Cloudflare proof), HTML clean, attachments (prepare before the tx), NULL-actor notices (`actor_github_login` = sender), `support.send` job with the mailbox's SMTP (assigned Message-ID from the 250 answer, Cloudflare/M365 explanations, 500/day quota) | `tasks/fork_s6_support.go` (SQL), `support/` (routes, job), `mail/supportmail/` (parse = ported mail-parser `mimeparse`, clean = ported ammonia `sanitize`, thread ids), `mailer/fork_s6_support.go` (lettre-identical reply + `SendRaw` + `TestServer`), `smtpclient.DataReply`, `platform/files/fork_s6_media.go` (fork `detect_media_type(bytes, name)`), `app/mount_s6_support.go` | `support_routes.rs`, `support/*`, `repositories/support.rs` |
| Workspace apps (`/apps`, `/apps/{slug}/frame`, `/workspace-apps` CRUD, rotate secret; undocumented), Sign in with Orbit (discovery, JWKS, userinfo, authorize, token; RS256 key sealed in `oidc_signing_keys`), app host sign-in (`ORBIT_PUBLIC_APP_URL`) | `apps/` (`apps.go`, `url.go` = WHATWG URL normal form as Rust's `url`, `oidc.go`) | `apps/mod.rs`, `apps/oidc.rs` |
| OAuth: fork scopes (tasks/docs manage, drive; no mail), MCP host face (`ORBIT_PUBLIC_MCP_URL`: own issuer/resource for metadata, token, iss), app clients handed to `apps`, consent `logo_url` + `agents`, grants `mcp_url`, manage-without-write refused | `oauth/fork_s6.go` + `Fork (S6)` edits in `oauth/oauth.go`, `oauth/routes.go`, `app/mount_workspaces_oauth.go` | `oauth.rs` |
| GitHub comment sync: `issue_comment` webhook → task notes (own copies skipped, mentions, followers `task_commented`, NULL actor); member notes queued as `github.comment` (create/edit/delete) and sent with an App installation token | `tasks/fork_s6_github_comments.go`, `integrations/fork_s6_comments.go` (`CommentSyncer`, app JWT), queue calls in `tasks/social_comments.go`, job in `app/mount_integrations.go` | `github_comments.rs`, `repositories/github_comments.rs` |
| GitHub deltas: PR notices with NULL `actor_user_id` + `actor_github_login` (+ `github_actor_login` always), GitHub-person rule (no guest/suspended/bot), no rows for CI events, settings `callback_urls` + `can_manage_client`, manifest (`issues: write`, `issue_comment`, both callback URLs, never re-create), client save/replace (owners/admins, replace disconnects members), callback origin from config (mobile → app origin), only `orbit://auth/callback` | `github/notify.go`, `github/fork_s6_person.go`, `integrations/{routes,user,webhook}.go` | `integration_routes.rs`, `github_user_routes.rs`, `github/notify.rs` |

`openapi_pending_s6_support_apps_github.txt` is empty. Job kinds with Go handlers now: `support.send`, `github.comment`.

## Edits outside the owned packages (all marked `Fork (S6)`)

Tell S4 at merge (small, one call each):
- `tasks/core_write.go`: create and update call `replaceLabelsForkS6` (label rules; update adds only new labels and drops
  hand-removed GitHub labels from `github_task_labels`). The old `replaceLabels` stays unused.
- `tasks/core_write_integrations.go`: `GithubWorkItem.Labels`; GitHub/Discord task labels go through `insertTaskLabel`;
  `syncGithubLabelsInTx` on create and `githubLabelChangeInTx` on linked-task sync.
- `tasks/social_comments.go`: `QueueGithubCommentInTx` on comment create, update, delete.
- New files in other packages: `tasks/fork_s6_*.go`, `platform/files/fork_s6_media.go` (S2), `mail/supportmail/` (new
  package under mail, to use the internal mail-parser/ammonia ports).
- Harness (shared): `side.go` — a step header `host` sets the request's Host (MCP/app host checks); `config.json` —
  `volatile_keys` + `inbound_url`, `ignore_columns` + `oidc_signing_keys.sealed_key` (both random, proven Rust vs Rust).
- Upstream tests adapted with `Fork (S6)`: `integrations/github_connect_test.go` (no `callback_origin`; re-create test
  skipped), `github_notifications_test.go` (check_suite writes no row), `integrations_api_test.go` (`issue_comment`).

## Scenarios (server/tools/diffharness/scenarios, generator `fork-s6-scenarios.py`)

Base: Rust `b1933fe` dev seed (`orbit seed`, development); GitHub: seed with `ORBIT_DEV_DEMO_GITHUB=1` (wrappers set it;
the harness drops `ORBIT_DEV_*`). Config: the repo config minus the CSP header and minus `jobs`, `job_attempts`,
`schedules` (S2/S5/S7 start-up differences), so S6 differences stand out.

| Scenario | Rust vs Rust | Rust vs Go | Differences left (owner) |
|---|---|---|---|
| `fork-s6-label-rules` (33 steps) | clean | all label-rule steps equal | members fields, `logo_url` (S4); creator follows own task (S4 followers); update audit `changes` lists rule-added assignees (S4 `updatedFields` must use the request, as Rust) |
| `fork-s6-support` (48) + SMTP stand-in `fork-s6-smtp-sink.py` on 4781 | clean, both mails equal | all support steps equal; the sent reply is byte-equal to Rust's (except random Message-ID part, Date); stored Message-ID = the stand-in's 250 answer | Rust writes `task_status_changed` to assignees when the reply moves the ticket to Pending (S4: fork status-change notices in `updateTaskInTx`) |
| `fork-s6-apps` (67; env `ORBIT_PUBLIC_MCP_URL/APP_URL/HOOKS_URL`) | clean | all apps/OIDC/issuer steps equal | `POST /oauth/userinfo` with `Origin` → Go 403 `origin_forbidden` (S2) |
| `fork-s6-github-comments` (22; `unshare -n`) | clean | notes, notices, DB equal | comment JSON lacks `github_author_login`, `github_author_avatar_url` (S4 `CommentRecord`) |
| upstream `d1b-oauth` (146) | clean | **0 differences** | — |

Outbound `github.comment` cannot be compared with the release Rust binary (it reads `ORBIT_DEV_GITHUB_API_URL` only in
debug builds and would call api.github.com): covered by Go unit tests; replay inside `unshare -n`.

## Tests

`go build ./server/...` and `go vet` of the S6 packages clean; `gofmt -l server` empty. `go test` of `tasks`, `support`,
`apps`, `oauth`, `integrations`, `github`, `mailer`, `smtpclient`, `mail/supportmail`, `platform/files`, `app`: green on
SQLite and on Postgres (`ORBIT_TEST_POSTGRES_URL=postgres://orbit:orbit@127.0.0.1:15432/orbit`). New unit tests: the Rust
tests of `support/{inbound,html,thread,outbound}.rs`, `apps/mod.rs`, `label_rules.rs` (owner names), OIDC key/JWT
signing and expiry, callback URLs, comment-sync mapping and GitHub labels.

## Needs from other areas

- **S2** (`httpx`): origin-check exemptions as Rust `security.rs`: `/oauth/userinfo` and prefix `/api/v1/hooks/support/`;
  body limit: `POST /api/v1/hooks/support/*` may use `MaxBodyBytes` (Rust `limits.rs`; the route caps at 36 MB), else
  emails over 2 MB get 413; rate-limit classes for `/oauth/jwks`, `/oauth/userinfo`, `/.well-known/openid-configuration`
  (Rust `rate_limit.rs` 417); log path redaction of `/api/v1/hooks/support/{id}/{secret}`; app-host origin policy
  (`OriginPolicy::app_origin`) for sign-in on `ORBIT_PUBLIC_APP_URL`. `platform/files/fork_s6_media.go` is the fork's
  name-based media type: one copy for uploads too.
- **S4**: the four diffs in the table above (`updatedFields`, `task_status_changed`, `CommentRecord` GitHub fields,
  followers/creator); call `apps.RevokeMember(ctx, tx, workspaceID, userID)` where a member leaves a workspace (Rust
  `revoke_member`); mailer: invitation with workspace logo (fork `mail.rs` HTML part) — `mailer` is S6's, the call is
  S4's: ask S6 for a template variant when the invitation is ported.
- **S8**: MCP must use `oauth.State.AuthenticateRequest(ctx, token, r)` and `ChallengeFor(r)` (one `oauth.State` with
  `WithMCPOrigin`; today `mount_mcp.go` builds its own `oauth.New` without it); set `oauth.SetAgentHooks` for grants
  "as agent" (`agent_profile_id`) and the consent agents list (approve as agent not ported: `approve_agent`).

## Left in S6

- GitHub: revoke member tokens on GitHub at disconnect / client replace (`Revocation`), audit of PR merge and branch
  delete (`github.pull.merged`, `github.pull.branch_deleted`), GitHub-person check before using a stored member token
  (`user_tokens.rs`), branch name check `.`/`..` on delete; `github_links.rs` (53 lines) not diffed yet.
- Mailer: invitation HTML with logo (fork `mail.rs`).
- DB-level Go tests for support/apps/label rules beyond the scenarios (only unit tests now).
