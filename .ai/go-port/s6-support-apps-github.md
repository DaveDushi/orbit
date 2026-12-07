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

## Round 2 (S6b, branch `go-port-s6b-support-apps-github`, base `go-port` 8066921c7, 2026-12-07)

### Ported

| Item (brief order) | Go | Rust source |
|---|---|---|
| (1) OAuth consent "as agent": `agent_id` in the approval (`Option<Id>`, null = none), `approveAgent` (grant user = bot, `approved_by`, all scopes, all projects, own group, audit `{"agent_profile_id"}`), consent `agents` list, `approvable` check (owner/admin of the agent's workspace, live external agent), presence announce after the commit | `oauth/fork_s6b_agents.go`, `Fork (S6b)` in `oauth/routes.go` (decoder + approve branch), `oauth/fork_s6.go` (hooks) | `oauth.rs` `approve`/`approve_agent`, `agent/external.rs` `consent_agents`/`approvable` |
| Agent hooks: `oauth.SetAgentHooks(oauth.AgentHooks{Principal, Announce})`, each with the request's `*db.Database` (no global DB: tests run several Apps). Principal = S8's `external.Service.Principal`, Announce = `external.AnnounceProfile`. `consent_agents`/`approvable` are plain SQL in `oauth` (no hook) | `app/mount_s6_oauth_agents.go` | — |
| (2) GitHub: member token revocation at disconnect (read before the delete, revoked after) and at client replace (read before the tx, revoked in the background after the commit) with the app's client (Basic auth, 404 = gone) | `github/fork_s6b_tokens.go` (`RevokeUserToken`, `Revocation`, `WorkspaceTokens`, `MemberToken`), `integrations/user.go`, `integrations/routes.go`; demo stand-in answers `DELETE applications/{id}/token` 204 (`github/demo_server.go`) | `github/user_tokens.rs`, `github_user_routes.rs`, `integration_routes.rs` |
| GitHub-person check before a stored member token (guest, suspended, deleted, bot → not connected) | `github/user_tokens.go` `UserToken` (Fork S6b) | `user_tokens.rs` `user_token` |
| Audit `github.pull.merged` (`repository, number, method, head_sha, merge_sha`) and `github.pull.branch_deleted` (`repository, number`), written after GitHub answered, own workspace tx | `integrations/pulls.go` `auditPull` | `github_pull_routes.rs` `audit_pull` |
| Branch name with an empty, `.` or `..` part is never deleted | `github/reviews.go` `DeleteBranch` | `reviews.rs` `delete_branch` |
| `github_links.rs` diff: `repository`, `number`, `project_repositories` were missing (JSON of the web route, public API, token API, MCP: all use `Store.GithubLinks`) | `tasks/records.go` `GithubLink`, `tasks/core_github_links.go` (Fork S6b, S4's files: one struct + one query) | `repositories/tasks/github_links.rs` |
| (3) Invitation with the workspace logo: `mailer.InvitationWithLogo(to, workspace, channels, url, *EmailImage)`; `OutgoingEmail.HTML`/`.Logo`; `Send` builds lettre's `multipart/alternative` (plain + `multipart/related` of HTML and the inline `cid:logo` image). Byte-equal to a mail the Rust binary sent (test `TestInvitationWithLogoIsTheRustMessage`, golden `mailer/testdata/fork_s6b_rust_invitation.eml`, boundaries and Date masked) | `mailer/fork_s6b_invitation.go`, `mailer/mailer.go`, `mailer/templates.go` (`invitedText` shared) | `mail.rs` `message`, `templates::invitation` |
| (4) DB-level tests (both backends): support (reply → Pending + queued + sent with threading headers through a local SMTP fake; customer reply reopens; Solved reopens, Closed makes a new ticket; no-pending setting; forged Message-IDs and foreign subject tags; auto-replies dropped; inbound URL secret + rotate; only hashes stored), apps (code once / wrong secret, client, verifier, redirect; second use ends the first token; PKCE needed; rotate; role change; `RevokeMember`; sign-in off; delete), label rules (only add; unavailable people skipped; GitHub label removal unassigns only the rule's person; hand-set stays; new/enabled rule and owner switch assign open tasks once), OAuth as agent, GitHub items above | `support/fork_s6b_support_test.go`, `apps/fork_s6b_apps_db_test.go`, `tasks/fork_s6b_label_rules_db_test.go`, `oauth/fork_s6b_agents_test.go`, `integrations/fork_s6b_github_test.go`, `mailer/fork_s6b_invitation_test.go` | `tests/{support_api,apps_api,label_rules_api}.rs` |
| Bug found by the label rule tests: a person removed by hand stayed the rule's (`task_rule_assignees`), so a later GitHub label removal took them off again. `replaceAssignees` now deletes the rule rows of people no longer assigned | `tasks/core_write_validate.go` (Fork S6b, S4's file, one statement) | `repositories/tasks.rs` `replace_assignees` |
| (5) `reconcile_github_attribution` at startup | already in Go (upstream D10: `app/mount_integrations.go` `m.Startup`); SQL and steps equal to Rust: nothing to do | `app.rs`, `repositories/tasks.rs` |

### Edits outside owned packages (tell the merge session)
- `tasks/records.go`, `tasks/core_github_links.go`, `tasks/core_write_validate.go` (S4): marked `Fork (S6b)`; small.
- New files: `app/mount_s6_oauth_agents.go`, test files above.
- For S4b: call `mailer.InvitationWithLogo(..., &mailer.EmailImage{MimeType, Bytes})` with the workspace logo (Rust reads
  `workspace_logos` before sending; nil logo = the plain invitation).
- For S8b: the card routes do not need anything from S6b; `oauth.SetAgentHooks` is set in `mount_s6_oauth_agents.go`
  with `external.New(database, nil).Principal` (Principal reads only the database). If S8b moves `PrincipalOf` to a
  package function, change that one line.

### Scenarios (round 2, `unshare -n`, A = Rust `orbit:b1933fe`, config = repo config minus the CSP header, plus `jobs`, `job_attempts`, `schedules` ignored)

New: `fork-s6b-oauth-agent` (16 steps: consent card list, unknown/invalid/null `agent_id`, approve as agent, token,
`tools/call list_projects` on `/mcp` with the agent token, grants list, a member refused) and `fork-s6b-github`
(11 steps: pull detail, `github-links` fields, open branch refused, merged branch deleted (audited), merge (audited),
disconnect with revocation, no token after). Generator `fork-s6b-scenarios.py`. Base: Rust dev seed with
`ORBIT_DEV_DEMO_GITHUB=1`, plus one external agent added by SQL (bot user `claude-agent@agents.orbit.invalid`,
`member` membership, `agent_profiles` kind `external`, scopes `tasks:read tasks:write chat:read`, `allow_dms` 1, card on
the project). The agent and linked-task ids are in the scenario vars: pass `--var agent=… --var linked=…` on another
base. Both servers through wrappers that set `ORBIT_DEV_DEMO_GITHUB=1` (the harness drops `ORBIT_DEV_*`).

| Scenario | Rust vs Rust | Rust vs Go |
|---|---|---|
| `fork-s6b-oauth-agent` | clean (one run had `client_id_issued_at` 1 s apart: a second boundary, not a diff) | **clean** |
| `fork-s6b-github` | clean | **clean** (audit rows equal in the DB diff) |
| `fork-s6-label-rules` (round 1) | clean (round 1) | steps clean; 1 DB row: update audit `changes` also lists the rule-added assignee (S4b row, `tasks/core_write.go` `updatedFields`) |
| `fork-s6-support` + SMTP sink (round 1) | clean (round 1) | **clean** (round 1's status-notice diff is gone) |
| `fork-s6-apps` (round 1, 3 hosts) | clean (round 1) | **clean** (round 1's userinfo Origin diff is gone) |
| `fork-s6-github-comments` (round 1) | clean (round 1) | **clean** (comment GitHub fields are there now) |
| upstream `d1b-oauth` (146) | clean (round 1) | **clean** |

### Tests (round 2)
`gofmt -l server` empty; `go build ./server/...` ok; `go vet` of `oauth github integrations tasks support apps mailer
smtpclient mail/supportmail app publicapi tokenapi mcp agent/...` clean. `go test -count=1 -p 2` of those 14 packages:
**SQLite 14 ok, Postgres 14 ok** (dev Postgres 15432).

### Left in S6
- S4b: invitation call with the logo (`mailer.InvitationWithLogo`), update audit `changes` from the request.
- The outbound `github.comment` job still cannot be compared with the release Rust binary (debug-only GitHub URL).
- Nothing else open in S6's rows.
