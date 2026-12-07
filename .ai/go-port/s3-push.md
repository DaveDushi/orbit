# S3 push (F8): notes and results

Branch `go-port-s3-push`, base `go-port` `a9aec5c5f`. Rust reference: `apps/server/src/push/{mod,apns,badge}.rs`,
`apps/server/src/auth_routes/push.rs`.

## Ported (Go = Rust fork)

| Item | Go |
|---|---|
| `POST /api/v1/push/devices`, `DELETE /api/v1/push/devices` (token in body), `DELETE /api/v1/push/devices/{token}`, `GET /api/v1/push/badge` | `push/fork_routes.go`; 422 `invalid_device` (instance = route template for `{token}`), token rule 32–200 hex characters, lowercase |
| `push_devices` | `push/fork_devices.go`: a token moves to the user who registers it last (same id, `failures = 0`); newest 20 per user; delivery only for live sessions; Gone → row deleted; 5 failures in a row → deleted |
| APNs | `DeviceClient`: one host for all devices, `api.sandbox.push.apple.com` when `ORBIT_APNS_SANDBOX`, topic from config (default `com.easytomanage.orbit`); payload = Rust bytes (`aps.alert/sound/thread-id/badge`, `url`, `tag`, `body{url,tag}`); badge-only push: priority 5, collapse id `badge`; collapse id left out (not cut) over 64 bytes; payload > 4 KiB = failed; provider token 50 min; `ExpiredProviderToken` → busy + new token |
| Badge | `push/fork_badge.go`: Rust count SQL (chat by notify level + unread inbox, no guest inbox, no `chat_mentioned`, page/chat reach, task visibility, GitHub visibility); sent-badge map; a badge-only push goes when the number changed |
| Notify | iPhones get every push, also when a tab is active (browsers only without one); a held-back notice (pref off, "do not disturb", suspended) sends a badge-only push |
| Inbox push | `LEFT JOIN users`: notices with NULL `actor_user_id`; `actor_github_login`: `login (GitHub)` or a customer address (`New email from …`); kinds `task_commented`, `task_status_changed` → pref `followed_tasks` (sound `message`); GitHub visibility (`github_notice_visible_sql`); URL `/activity?workspace=<ws>[&pr=<repo>/<n>]`; no push of one's own action; icon only for an Orbit actor |
| Chat push URL | `/chat/<id>?[thread=<root>&]workspace=<ws>` |
| Preferences | `followed_tasks` in GET/PUT `/notification-preferences` (missing in a body: on) |
| Upstream routes | `push/apns*`, `push/fcm*` not registered (404 as Rust); FCM sender not wired; `apns_devices`/`fcm_devices` code kept unused for upstream sync |
| Mount | a wrong APNs key logs "iPhone push (APNs) is off" and the server starts (Rust); `hooks.SetPushBadgeChanged(service.BadgeChanged)` |
| OpenAPI lists | `openapi_pending_s3_push.txt` and `openapi_extra_s3_push.txt` empty |

New hook: `hooks.PushBadgeChanged(userID)` (`hooks/zz_s3.go`), a function with a setter, not a settable variable, so
`app/wiring_test.go` (S2) needs no line. S2 may turn it into a listed variable at the merge.

## Harness

Files: `server/tools/diffharness/scenarios/fork-s3-push-prep.sh` (base: Rust `seed` + sessions, VAPID key, GitHub
connection, a member iPhone, two unpushed notices without an Orbit actor), `fork-s3-push-scenarios.py` (writes the
two JSON files), `fork-s3-push.json` (38 steps), `fork-s3-push-reads.json` (6 steps), `fork-s3-push-config.json`
(`config.json` minus the CSP header (S2) and minus tables `jobs`, `job_attempts`, `schedules` (S5/S7),
`task_followers`, `live_events` (S4)).

APNs stand-in: the Rust fork's reqwest uses `rustls-tls` (webpki roots), so it cannot be pointed at a local APNs
with a test CA. The replay runs in `unshare -n` (loopback only): every APNs send fails ("APNs did not answer", tried
twice) on both sides, and `push_devices.failures` counts the pushes each iPhone got (compared at the end). Payload
bytes are checked by unit tests (`TestThePayloadHasTheAlertTheBadgeAndThePageToOpen`; serde_json sorts keys as Go's
map encoding does).

```bash
server/tools/diffharness/scenarios/fork-s3-push-prep.sh base /tmp/s3push/rust-orbit   # writes /tmp/s3push/vars
cd server/tools/diffharness
unshare -n bash -c 'ip link set lo up; eval "$(scenarios/fork-s3-push-prep.sh env)"; /tmp/s3push/diffh replay \
  --env-port 0 --snapshot /tmp/s3push/base.sqlite $(cat /tmp/s3push/vars) --a-bin /tmp/s3push/rust-orbit \
  --b-bin /tmp/s3push/go-orbit --config scenarios/fork-s3-push-config.json scenarios/fork-s3-push.json'
```

| Scenario | Rust vs Rust | Rust vs Go |
|---|---|---|
| `fork-s3-push.json` | clean (member iPhone 4 pushes: email, GitHub, mention, assignment; owner timer iPhone 4) | push clean (same failures 4/4, all route answers equal); 1 step differs outside push: chat send response `events/1/state/hidden` missing in Go (S4, F10) |
| `fork-s3-push-reads.json` | clean (read-all → badge-only push: member iPhone 3) | `push_devices.failures` A=3 B=2: Go does not call the badge hook yet (S4). With the 2-line call below (tested, not committed): clean |

Upstream `d6-push.json` / `d6-push-off.json` test upstream's `push/apns` and `push/fcm` routes; they do not apply to
the fork contract any more.

## Tests

`go test ./server/internal/push/ ./server/internal/app/` green on SQLite and on Postgres
(`ORBIT_TEST_POSTGRES_URL=postgres://orbit:orbit@127.0.0.1:15432/orbit`); `go build ./server/...`, `go vet` of push,
hooks, app, `gofmt -l server` clean. New tests (`push/fork_devices_test.go`): token rule, APNs outcomes, payload
bytes, sandbox host + headers + expired token + 4 KiB limit (local HTTP server), register/move/delete/limit 20,
iPhones at an active tab + badge-only pushes + held-back notices + revoked session, dead device + 5 failures, badge
count (chat levels, archived, inbox, private task, read, guest), upstream routes 404; `inbox_test.go`: notices
without an actor (email, GitHub), followed-task kinds and pref, own action, GitHub visibility. Upstream tests of
`push/apns`/`push/fcm` routes removed (routes not served).

## Needs from other areas

- **S4 (chat, tasks):** call `hooks.PushBadgeChanged(actorID)` after a successful write in
  `tasks/routes_social.go` `readNotification` and `readAllNotifications` (Rust `task_routes.rs` 3044, 3063), and
  in `chat/routes.go` `publish` after the write (Rust `chat_routes/mod.rs` 150: every chat write of the actor). Proven
  by `fork-s3-push-reads.json`. Also the `state.hidden` field of chat state events (seen in the scenario).
- **S6 (GitHub, support):** Go `github/notify.go` writes `actor_user_id` = recipient for a GitHub actor without an
  Orbit account and never writes `actor_github_login`. Rust (`github/notify.rs` 134) writes exactly one of
  `actor_user_id` / `actor_github_login` (+ `github_actor_login`) and checks `github_person_sql`. Until then such a
  notice is read as the recipient's own action and not pushed. Support mail must write `task_commented` with
  `actor_user_id` NULL and the customer's address in `actor_github_login` (push shows "New email from …").
- **S7/S8:** every chat writer outside `chat` (agent routes, sandbox, task runs, scheduled runner, external agents)
  must call `chat.PushChatMessage(database, &written)` as Rust calls `PushService::chat_message`.
- **S2 (config):** an unreadable `ORBIT_APNS_KEY_FILE` stops Go at config time; Rust logs the error and starts with
  APNs off. A bad key format is already handled in the push mount. CSP header differs on every response.

## Left

- Rust's info logs `push sent` / `push skipped` (with reasons) are not copied (logs only).
- No live APNs check (no key in this env, by rule); the sandbox host is tested against a local server only.
