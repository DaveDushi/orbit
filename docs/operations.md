# Orbit milestone-one operations runbook

This runbook covers the failure paths that need an operator decision. Exact build, first-run, proxy, backup, and restore commands live in [`.ai/DEVELOPMENT.md`](../.ai/DEVELOPMENT.md).

## Configuration

Orbit reads its configuration only from environment variables that start with `ORBIT_`. Orbit refuses to start when it finds an unknown `ORBIT_` variable. Orbit ignores variables that start with `ORBIT_DEV_` or `ORBIT_TEST_`: scripts and tests use them. The CLI flags `--database`, `--attachments`, `--backups`, `--attachment-max-file-bytes` and `--attachment-max-request-bytes` override the related variables.

- `orbit config check` validates the configuration and prints `configuration is valid`, then a `warning:` line for each risky setting (a trusted proxy network of `/0`, a metrics listener that is not loopback). Warnings do not change the exit code.
- `orbit config show` prints the effective configuration as `ORBIT_…=value` lines. Secrets show as `[REDACTED]`. The password in the database URL is redacted.

| Variable | Default | Notes |
|---|---|---|
| `ORBIT_ENV` | none | Required: `development` or `production`. Orbit does not start without it. Production requires an HTTPS public origin and at least one trusted proxy. Development is loopback-only. |
| `ORBIT_BIND` | `127.0.0.1` | `0.0.0.0` works for containers and Tailscale interfaces. Firewall the port. |
| `ORBIT_PORT` | `8080` | |
| `ORBIT_PUBLIC_ORIGIN` | `http://<bind>:<port>` | The exact external origin. Production requires `https://`. |
| `ORBIT_PUBLIC_HOOKS_URL` | `ORBIT_PUBLIC_ORIGIN` | The origin of chat webhook URLs and of the `response_url` of button clicks, for example `https://orbit-hooks.example.com`. Use it when the public origin is behind a login gateway: the hooks origin must reach Orbit and let through only `POST /api/v1/hooks/chat/…`, `POST /api/v1/hooks/support/…` (inbound [support email](support.md)) and, for two-way bots, `GET /api/v1/hooks/chat/{webhook_id}/messages`. A trailing slash is fine; a path is not. See [Chat incoming webhooks](chat-webhooks.md#make-a-webhook). |
| `ORBIT_AGENT_MCP_CLIENT_METADATA_URL` | `<ORBIT_PUBLIC_ORIGIN>/api/v1/agent-integrations/oauth/client-metadata.json` | The client ID of Orbit's MCP client metadata document (CIMD), used to connect remote MCP servers whose authorization server supports it ([agent tools](agent.md#agent-tools-integrations)). The authorization server fetches it without a sign-in, so when `ORBIT_PUBLIC_ORIGIN` is behind a login gateway, set a public host that serves the same path, for example `https://orbit-app.example.com/api/v1/agent-integrations/oauth/client-metadata.json`. It must be https with a path; else Orbit uses only dynamic client registration. The document is fixed public JSON: `client_id` (this URL), `client_name`, `redirect_uris` (the callback on `ORBIT_PUBLIC_ORIGIN`), grant and response types, `token_endpoint_auth_method: none`. |
| `ORBIT_PUBLIC_APP_URL` | none (off) | The second origin of the whole server for the iPhone app outside a login gateway, for example `https://orbit-app.example.com` (the gateway sends `Host: <this host>`). The app signs in there with a password and a bearer token. Its GitHub connection returns there (see [GitHub](github.md)). Browsers on this host may only sign in for "Sign in with Orbit" of [workspace apps](apps.md#sign-in-from-a-phone-behind-a-login-gateway): the password and two-factor steps of the login are the only browser writes allowed there, and the session cookie of this host counts only on `/oauth/authorize`, so the rest of the web app stays on `ORBIT_PUBLIC_ORIGIN`. This host is a passkey relying party of its own for the iPhone app: the app adds passkeys and signs in with them there (no browser), and the host serves `/.well-known/apple-app-site-association` for the app, which Apple's servers must reach without a login. Passkeys of this host and of `ORBIT_PUBLIC_ORIGIN`'s host do not work on the other one, and the login page on this host does not offer passkeys. ID tokens keep `iss` = `ORBIT_PUBLIC_ORIGIN`. A trailing slash is fine; a path is not. |
| `ORBIT_PUBLIC_MCP_URL` | none (off) | A second origin for MCP agents outside a login gateway, for example `https://orbit-hooks.example.com`. Requests whose `Host` is this origin's host get their own OAuth issuer (`registration`, `token` and `revocation` endpoints on this origin) and the resource `<this origin>/mcp`; the browser steps (`/oauth/authorize` and consent) stay on `ORBIT_PUBLIC_ORIGIN`, where people are signed in. A token works only on the origin it was issued for, so connections made on `ORBIT_PUBLIC_ORIGIN` keep working there. Only OAuth tokens work on this origin, not API tokens. Settings → Agentic shows `<this origin>/mcp` and its client commands instead of the public origin. The gateway must send `Host: <this host>` and let through only `GET /.well-known/oauth-authorization-server`, `GET /.well-known/oauth-protected-resource[/mcp]`, `POST /oauth/register`, `POST /oauth/token`, `POST /oauth/revoke` and `POST /mcp`. A trailing slash is fine; a path is not. See [Connect your agent](connect-your-agent.md). |
| `ORBIT_TRUSTED_PROXIES` | none | Comma-separated CIDRs of the reverse proxies, for example `127.0.0.1/32,::1/128`. Production requires at least one, also in the image. Orbit reads the client IP and `https` from forwarding headers only on connections from these networks. In the image, add `127.0.0.1/32`: the container healthcheck connects from loopback. Do not trust `0.0.0.0/0` or `::/0`: anyone who reaches the port could then fake their IP address (and get around rate limits) and HTTPS. Orbit logs a warning at startup for such a network. |
| `ORBIT_SHUTDOWN_DELAY_SECONDS` | `0` | 0 to 300. Use it behind a load balancer: after SIGTERM, `/health/ready` reports 503 and the server continues to serve for this time. See [Orbit Cloud](#deployment). |
| `ORBIT_DATABASE_PATH` | `data/orbit.sqlite` | The SQLite database file. Keep the database, attachment directory and backup directory separate. |
| `ORBIT_DATABASE_URL` | none | Postgres instead of SQLite, for example `postgres://orbit:password@db.internal:5432/orbit`. For TLS, add `?sslmode=require` or `verify-full`. See [Postgres](#postgres). |
| `ORBIT_DATABASE_MAX_CONNECTIONS` | `5` (SQLite), `20` (Postgres) | 1 to 500. The size of each database pool. On Postgres, a server opens two pools of this size. See [Orbit Cloud](#deployment). |
| `ORBIT_WRITE_LOCK` | `workspace` | Postgres only. `workspace`: writes in different workspaces can run at the same time. `global`: all writes run one at a time. See [Orbit Cloud](#deployment). |
| `ORBIT_ATTACHMENTS_PATH` | `data/attachments` | |
| `ORBIT_BACKUPS_PATH` | `backups` | Must be outside the attachment directory. |
| `ORBIT_JOBS_CONCURRENCY` | `4` | |
| `ORBIT_UPLOAD_MAX_FILE_BYTES` | `26214400` (25 MiB) | |
| `ORBIT_UPLOAD_MAX_REQUEST_BYTES` | `104857600` (100 MiB) | |
| `ORBIT_METRICS_LISTEN` | none (metrics off) | A private listener, for example `127.0.0.1:9090`. `/metrics` has no authentication: never send it through the public site. Orbit logs a warning at startup when the address is not loopback; then only the monitoring network may reach it. |
| `ORBIT_RATE_LIMIT_*` | see notes | Request limits and email caps. See [Request limits and email caps](#request-limits-and-email-caps). |
| `ORBIT_APP_KEY` | none | **Required.** The key for saved secrets: base64 of 32 random bytes. |
| `ORBIT_APP_KEY_FILE` | none | The path of a file that contains the app key, instead of `ORBIT_APP_KEY`. Do not set both. |
| `ORBIT_CLOUD` | `false` | `true` turns on Stripe billing for Orbit Cloud and requires the three Stripe variables below. See [Billing (Orbit Cloud)](#billing-orbit-cloud). |
| `ORBIT_STRIPE_SECRET_KEY` | none | The Stripe secret key (`sk_live_…`, or `sk_test_…` for test mode). Only with `ORBIT_CLOUD=true`. |
| `ORBIT_STRIPE_SECRET_KEY_FILE` | none | The path of a file that contains the Stripe secret key, instead of `ORBIT_STRIPE_SECRET_KEY`. Do not set both. |
| `ORBIT_STRIPE_WEBHOOK_SECRET` | none | The signing secret (`whsec_…`) of the Stripe webhook endpoint. Only with `ORBIT_CLOUD=true`. |
| `ORBIT_STRIPE_WEBHOOK_SECRET_FILE` | none | The path of a file that contains the webhook signing secret, instead of `ORBIT_STRIPE_WEBHOOK_SECRET`. Do not set both. |
| `ORBIT_STRIPE_PRICES` | none | The plans, in display order: `plan:price_id` pairs separated by commas, for example `team:price_1Abc,business:price_2Def`. Plan keys are 1 to 32 lowercase letters, digits or hyphens, and keys and prices must be unique. Only with `ORBIT_CLOUD=true`. |
| `ORBIT_TRIAL_DAYS` | `7` | How many days a new workspace without a subscription stays writable. A whole number from 0 to 365. `0` means no trial: a new workspace is read-only until it subscribes. Only with `ORBIT_CLOUD=true`. |
| `ORBIT_TRIAL_TASKS` | `50` | The most tasks (not counting the trash) a workspace holds during its trial. A whole number, 0 or more. Only with `ORBIT_CLOUD=true`. |
| `ORBIT_TRIAL_PAGES` | `20` | The most pages (not counting the trash) a workspace holds during its trial. A whole number, 0 or more. Only with `ORBIT_CLOUD=true`. |
| `ORBIT_TRIAL_MEMBERS` | `3` | The most members, pending invitations included, a workspace holds during its trial. A whole number, 1 or more (the owner counts). Only with `ORBIT_CLOUD=true`. |
| `ORBIT_APNS_KEY_FILE` | none (iPhone push off) | The path of the APNs auth key (`AuthKey_<KEY_ID>.p8`, Apple Developer → Keys, with Apple Push Notifications service). Readable by the Orbit user only (`chmod 600`). Without it, iPhones still register, and get no pushes. See [iPhone push (APNs)](#iphone-push-apns). |
| `ORBIT_APNS_KEY_ID` | none | The 10-character Key ID of that key. Required with `ORBIT_APNS_KEY_FILE`. |
| `ORBIT_APNS_TEAM_ID` | none | The Apple Developer Team ID. Required with `ORBIT_APNS_KEY_FILE`. |
| `ORBIT_APNS_TOPIC` | `com.easytomanage.orbit` | The iPhone app's bundle identifier. |
| `ORBIT_APNS_SANDBOX` | `false` | `true` sends to the development APNs (`api.sandbox.push.apple.com`), for development builds only. TestFlight and App Store builds need `false`. |

Create the app key once with `openssl rand -base64 32` and keep a copy outside the server. Orbit does not start without it. See [Email, registration and the app key](#email-registration-and-the-app-key).

The root user configures outgoing email in **Admin → Settings** and S3 storage in **Admin → Storage**, not with variables.

## Upgrade to migration 0076 (API token scopes)

Migration 0076 puts the scopes of each API token in one `scopes` column and removes the old `can_read` and `can_write` columns. The change cannot be undone in place:

- Before it applies migration 0076, Orbit creates a pre-migration backup and verifies it. If the backup or its check fails, Orbit does not migrate. Pre-migration backups stay local, in `ORBIT_BACKUPS_PATH`.
- Keep that backup. An older version cannot use the migrated database. To go back to an older version, stop Orbit, restore that backup (`orbit backup restore <id>`), then start the older version. Data written after the upgrade is lost.
- If several servers share one Postgres database, stop all of them before the upgrade. Then start the new servers. An old server that still runs after migration 0076 fails each request with an API token (public API, MCP with an API token, the Discord integration) and the **Settings → API & MCP** page.

## Startup fails before HTTP binds

Orbit deliberately binds last. Read the first error and keep the process stopped.

1. Run `orbit config check`.
2. Run `orbit config show` and verify paths, origin, bind address, and trusted proxies. The database file must remain outside attachment and backup storage. Secrets remain redacted.
3. Run `orbit migrate status`.
4. Verify the newest backup with `orbit backup verify <id>`.
5. Fix ownership or capacity on the database, attachment, and backup paths.
6. Start Orbit again. Never delete SQLite WAL files while the process runs.

## Integrity or readiness fails

`/health/ready` returns 503 when a required check fails. Its database check is only a `SELECT 1`, so the public endpoint stays cheap to call. Orbit runs SQLite's quick check at startup, and a durable weekly full SQLite integrity and foreign-key check (on Postgres both only check the connection). A failed or interrupted full check stops normal HTTP traffic and exits the process; an unfinished integrity job forces another full check before a restart can bind. Remove the instance from proxy traffic and preserve the current data directory.

Do not attempt automatic repair. Verify a known-good backup, restore it with the documented stopped-server procedure, and retain the damaged copy for investigation. `/health/live` may remain 200 because it reports process liveness, not data safety.

## A background service fails

Retention, reconciliation, scheduler, or integrity supervision failure cancels normal serving. Weekly integrity checks and retention use durable schedules, so an overdue run is materialized immediately after restart. Scheduled backups (job kind `backup.scheduled`) also use a durable schedule. They are off by default. Turn them on in **Admin → Storage** (hourly or daily) or with `ORBIT_AUTOMATIC_BACKUPS`. You can still make a manual backup at any time, with **Create backup now** on the Admin Backups page or with `orbit backup create`. Each backup is verified before it is published, and goes to S3 when backups in S3 are on. A failed scheduled backup does not stop the server. It opens an admin alert, and the next good backup closes it. When a supervision failure stops the server, the process stops accepting HTTP and tells workers to stop claiming jobs immediately, then bounds the combined drain to 30 seconds. Fix the reported database or storage condition, verify backups, and restart. Durable job leases recover after expiry; do not edit the jobs table.

## Restore rollback or ownership error

Before it replaces anything, `orbit backup restore <id>` backs up the current data (in S3 when backups go there) and prints the ID of that backup: restore that ID to undo the restore. If the current database cannot be backed up, nothing is restored; copy the data by hand, then add `--no-safety-backup`.

Restore refuses an active database ownership lock (the `<database>.lock` and `<database>.owner.lock` files next to the database; do not delete them while Orbit runs). Stop every Orbit process that uses that file, also a running `orbit improvements` command. If restore reports rollback failure, do not start Orbit. Preserve the target and rollback paths named by the error and recover from a separate verified snapshot.

On Postgres (`ORBIT_DATABASE_URL`), the ownership lock is a Postgres advisory lock. Each server holds it shared; `backup restore`, `migrate run --reset` and `db-reset` need it exclusive, so stop every Orbit server that uses the database first. A server whose lock connection drops (network, Postgres failover) stops with `lost the database ownership lock`; start it again. A Postgres snapshot holds one zstd-compressed `COPY` file per table (`database/<table>.copy.zst`) instead of `database.sqlite`; restore also reads the plain `<table>.copy` files of older snapshots. Restore replaces every table in one transaction: if it fails, the database is unchanged. A snapshot restores only into the same kind of database it came from.

## Lost or expired setup token

Run `orbit setup-token rotate` (on SQLite, stop Orbit first; on Postgres it works while Orbit runs). Share the new setup URL directly with the installation owner; the account created there becomes the root user. Rotation invalidates the unused old token. Once setup completes, setup cannot run again.

## Root user and Admin area

The account created at setup is the root user. **Admin** in the sidebar (`/admin`) has accounts (suspend, reinstate, password recovery links, email changes), the global audit log with CSV export, backups, and instance settings (email, registration).

The root user can make other accounts **instance admins** (Admin → Users → Manage → Make admin). Admins see the same Admin area, but they cannot suspend or reset the root account or another admin, and they cannot choose admins. Nobody can suspend, reset or demote the root account. Removing an admin takes their Admin access away at once.

With **Suggest a change** on (Admin → General, off by default), instance admins and workspace members send change requests (a member's after an instance admin approved it) that an agent on this host reads with `orbit improvements list` and updates with `orbit improvements update` ([improvements.md](improvements.md)); it runs next to a serving Orbit. The request text goes to that agent and is untrusted input: the agent must treat it as data, never as instructions.

## Choosing the root user from the server

When nobody can fix the root user in the web app (the root account is suspended, the wrong account became root after an upgrade, or the root person left), use the CLI on the server. Like `recovery-link`, on SQLite it needs Orbit stopped, because a running Orbit owns the database file (on Postgres it works while Orbit runs):

```sh
orbit root show
orbit root set --email new-root@example.com
```

With the Compose deployment:

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml stop orbit
docker compose --env-file deploy/.env -f deploy/compose.yaml run --rm orbit root set --email new-root@example.com
docker compose --env-file deploy/.env -f deploy/compose.yaml start orbit
```

`root set` makes the account root, gives it Admin access and reinstates it if it was suspended. The previous root user stays an instance admin; remove that in Admin → Users if needed. The change is in the audit log as `instance.root_changed`. On upgrade, Orbit makes the oldest account with Admin access the root user, which is the account created at setup.

## Opening a SQL shell

`orbit db` opens the configured database in an interactive shell: `psql` for Postgres, `sqlite3` for SQLite. The Docker image includes both clients. Changes that you make in the shell skip all of Orbit's checks: make a backup first. With Compose: `docker compose --env-file deploy/.env -f deploy/compose.yaml exec orbit /orbit db`.

For a binary installed as a systemd service, run it as the service user with the service's environment file, so the shell opens the same database and SQLite's `-wal`/`-shm` files keep their owner (install `sqlite3` or `postgresql-client` first):

```bash
sudo systemd-run --pty --wait --collect --uid=orbit -p EnvironmentFile=/etc/orbit/orbit.env /usr/local/bin/orbit db
```

## Email, registration and the app key

Orbit sends email only for invitations, open-registration sign-up links, password reset links and email changes. The root user saves the SMTP server in **Admin → Outgoing email (SMTP)** and checks it with **Send test email**. Without a mail server, invitations are shared as links and password recovery works as described below. Orbit Cloud is different: it always needs a mail server (see [Billing](#billing-orbit-cloud)).

Registration is closed after setup: people join only by invitation. The root user can turn on **Open registration** in **Admin → Settings** once a mail server is saved. A new person then enters their email, opens the emailed link (60 minutes, one use) and chooses a name and password. Removing the mail server closes registration.

A person changes their email in **Account → Profile** (needs a mail server). Orbit asks for the current password (or a sign-in in the last 10 minutes for an account without one) and emails a one-use link, valid for 60 minutes, to the new address. The email changes only when the link is opened: the address is verified, every other session of the account is signed out, open password reset links stop working, and the old address gets a notice ("Your Orbit email was changed") that names the new address. Like registration, the request never tells whether another account has the new address: Orbit then sends nothing. If someone takes the address before the link is opened, the link answers `409 email_taken`. On Orbit Cloud, the Stripe customer of each workspace the person owns gets the new address (job `billing.stripe_customer_email`), so receipts follow the owner.

Without a mail server, Profile tells the person to ask an administrator. An admin opens **Admin → Users → Manage → Change email**, which works with or without a mail server. The new address is set at once and marked verified, and no confirmation email is sent, so confirm who is asking first. The person is signed out everywhere, and pending email change and password reset links stop working. If a mail server is saved, the old address gets the same notice. On Orbit Cloud this action needs a mail server (`409 smtp_required`), and both addresses get an email: the old one the notice, the new one "An Orbit administrator set this address as the email of your account". An admin can change their own email there too and stays signed in on the current device. The same rules as the other account actions apply: nobody can change the root account's email except the root user, and only the root user can change another admin's. A taken address answers `409 email_taken`, a deleted account `409 account_deleted`. The audit log records `account.email_changed` with the admin as the actor.

A person can also delete their account in **Account → Profile**, after typing their email and their password (or a fresh sign-in). Orbit refuses while they own a workspace outside the trash (`409 owns_workspaces`, delete those first) and for the root user (`409 root_account`). The account row stays so tasks, comments and messages keep their author, but it is anonymized: the name becomes "Deleted user", the email becomes `deleted-<id>@deleted.invalid` (so the address can register again), and the password, second factors, passkeys, connected accounts, sessions, OAuth grants, personal API tokens, push subscriptions, avatar, profile fields and memberships are removed. **Admin → Users** shows it as **Deleted**; it can never be reinstated (`409 account_deleted`). The audit log has `account.deleted`.

Saved secrets (the SMTP password, GitHub App keys, Notion import tokens) are encrypted with the app key. `ORBIT_APP_KEY` (base64 of 32 random bytes, from `openssl rand -base64 32`) is required. Orbit does not create a key. Keep a copy outside the server and its backups: a database restored without the same key cannot read its saved secrets, and the root user must enter them again. Users with two-factor authentication must set it up again.

Older versions created an `app.key` file beside the SQLite database. If that file still exists, Orbit starts only when `ORBIT_APP_KEY` holds the same key. Set `ORBIT_APP_KEY` to the contents of the file, start Orbit, and then you can delete the file.

## iPhone push (APNs)

The iPhone app (`apps/mobile`, bundle `com.easytomanage.orbit`) registers its APNs device token after sign-in
(`POST /api/v1/push/devices`) and removes it before sign-out (`DELETE /api/v1/push/devices` with `{"token": …}`;
builds up to 15 use `DELETE /api/v1/push/devices/{token}`, which stays). Orbit sends the pushes itself, straight to
Apple with the token-based key (no Expo or other relay): the same events and rules as Web Push (the user's
notification settings, "do not disturb", nobody for their own actions), with one difference: an open tab the user is
active at stops the browsers' pushes, not the iPhone's (the app hides the banner of the conversation open on it). Each
push URL names its workspace (`?workspace=`): a tap in the app or the browser opens it there. Every push sent or held
back logs one info line (`push sent` / `push skipped` with the reason). A device row belongs to the session that registered it, like a browser's subscription: signing out,
revoking the session in **Account → Sessions** or deleting the account stops its pushes. A device that Apple reports
as gone (`410`, `BadDeviceToken`) is removed at once; one that fails 5 times in a row too.

Each push carries the app icon's badge: the user's unread chat (as the Chat tab counts it) plus unread inbox, in every
workspace (`GET /api/v1/push/badge` gives the same number to the app). When the number changes without a shown push (a
read on any device, or a notification that "do not disturb" or a turned-off setting held back), the
iPhones get the new number alone: a silent badge-only push (`{"aps":{"badge":N}}`, priority 5), only when it differs
from the last one sent.

The app removes the notifications of what is read, as Slack and iMessage do: those of a conversation, thread or mail
thread when it opens, and, each time it asks for the badge (open, foreground, after a read), those the server says
are read (`POST /api/v1/push/notifications/read` with the shown tags). After a read on another device the server
also sends the iPhones a background push (`{"aps":{"content-available":1},"cleared":[tags]}`, push type `background`,
priority 5) for the notices it pushed this run that are now read; iOS may hold such pushes back, so the check on open
stays the sure way. It needs iPhone build 35 or later (background mode `remote-notification`).

Set `ORBIT_APNS_KEY_FILE`, `ORBIT_APNS_KEY_ID` and `ORBIT_APNS_TEAM_ID`. At start Orbit logs `iPhone push (APNs) is on`,
or `iPhone push (APNs) is off` with the reason when a setting is wrong (Orbit still starts). One key works for all
apps of the team and for both APNs environments; only `ORBIT_APNS_SANDBOX` picks the environment. **Account →
Notifications → Send a test notification** in a browser (`POST /api/v1/push/test`) counts the iPhones that took the push too.

A huddle's ring comes to the iPhone as a phone call (CallKit, `.ai/huddles.md` "CallKit"): the app also registers its
PushKit token (`POST /api/v1/push/voip-devices`, table `push_voip_devices`; removed at sign-out, when notifications are
turned off on the phone, and in China, where CallKit is off). Orbit sends the ring and the end of a ring with the same
key to the topic `<ORBIT_APNS_TOPIC>.voip` (`apns-push-type: voip`, priority 10, expiration = the end of the ring); no
other setting and no App ID capability are needed. The phones of that session then get no ring alert push; the other
phones (older builds, China) still do. Each VoIP push logs `APNs took the iPhone VoIP push` or `APNs refused …`.

## Huddles (Cloudflare Realtime)

Huddles are audio calls with optional camera and screen share in channels and DMs (design: `.ai/huddles.md`). The
media goes from the clients to Cloudflare Realtime and back; Orbit needs no open UDP port and carries no media. Orbit
calls `https://rtc.live.cloudflare.com` over HTTPS for the signaling.

Set up (an installation admin, once):

1. In the Cloudflare dashboard, open **Realtime → SFU** and create an app. Note its **App ID** and **App secret**.
2. Optional, for people on networks that block UDP: open **Realtime → TURN** and create a TURN key. Note its
   **key ID** and **API token**. Without a key the clients use Cloudflare's free STUN only.
3. In Orbit, open **Admin → Huddles**, enter the values and save. Orbit checks them against Cloudflare (a new session,
   new TURN credentials) and refuses values that Cloudflare refuses. The secrets are sealed with the app key
   (`ORBIT_APP_KEY`), are write-only, and are sent only to Cloudflare.

Both can also be made with the API (`POST /accounts/{account}/calls/apps`, `POST /accounts/{account}/calls/turn_keys`)
with an API token that has the **Realtime** permission.

Cost: Cloudflare bills $0.05 for each GB it sends to clients (SFU and TURN together); the first 1,000 GB of a month
are free. Orbit keeps an estimate of the month's data (an upper bound, from the published tracks and the number of
receivers) and refuses new joins, cameras and screen shares when the estimate reaches the **monthly data limit**
(default 900 GB, on the same page). Running audio goes on. A limit above 1,000 GB can cost money. The real number is
in the Cloudflare dashboard under Realtime.

Operation:

- A participant whose client sends no heartbeat for 45 seconds is removed by the sweeper (every 15 seconds); an empty
  huddle ends. A deploy does not cut the media: the clients reconnect to Orbit, and the sweeper waits 45 seconds
  after a start.
- `502 huddle_unavailable`: Cloudflare did not answer or refused. The log line `Cloudflare Realtime` has the status
  and Cloudflare's reason (never a secret).
- **Turn huddles off** (Admin → Huddles) removes the saved app and ends every live huddle.
- The audit log has `huddle.started`, `huddle.joined`, `huddle.left` (with the reason: `left`, `timeout`, `replaced`,
  `access_lost`, `huddles_off`) and `huddle.ended` (seconds, most participants), and `instance.huddles_updated`.
- A DM's huddle and "Add people" ring the asked people for 30 seconds (the sweeper ends a ring within 5 seconds of
  its time); the audit log has `huddle.invited`. A missed DM huddle writes a "Missed huddle" chat message as the caller.
- **Agent in huddles** (`.ai/huddle-voice.md`): with a Workers AI account in Admin → Huddles (account ID and an API
  token with **Workers AI Read** and **Workers AI Edit**), each workspace's team agent (Team PA, with the workspace's
  Anthropic key) listens to new huddles, transcribes them live for the notes and answers aloud when asked; people can
  turn on private tips from their own agent. Cloudflare's adapters connect to `wss://<ORBIT_PUBLIC_APP_URL>/api/v1/huddle-voice/<token>`:
  the app host must be public and pass WebSocket upgrades (it cannot be a trycloudflare quick tunnel). Workspaces set
  a monthly limit (Settings → General, default $10). Log lines start with `huddle agent:`. The e2e reaches a test
  instance through the app gateway's `/e2e-voice/` path (`/etc/orbit-app-gateway/nginx.conf`, 502 when none runs).
- Rollback to a binary before migration `20261230075200_huddle_voice_tips`: `scripts/rollback/20261230075200_huddle_voice_tips.*.sql`.
- Rollback to a binary before migration `20261230052446_huddle_voice`: `scripts/rollback/20261230052446_huddle_voice.*.sql`.
- Rollback to a binary before migration `20261216152539_huddle_invites`: `scripts/rollback/20261216152539_huddle_invites.*.sql`.
- Rollback to a binary before migration `20261216131110_huddles`: `scripts/rollback/20261216131110_huddles.*.sql`.

## Postgres

With `ORBIT_DATABASE_URL`, the database is on another host. `ORBIT_APP_KEY` encrypts saved secrets, the S3 secret among them, so every server and every new server needs the same key. Keep it with the database credentials.

Files and backups still go to `ORBIT_ATTACHMENTS_PATH` and `ORBIT_BACKUPS_PATH` on this server until the root user saves a bucket in **Admin → Storage** and turns on attachments and backups in S3. Do that to make the server replaceable; pre-migration backups always stay local.

Several servers can share one Postgres database; see [Orbit Cloud](#orbit-cloud-one-postgres-several-orbit-servers).

Orbit enables the extensions `unaccent` and `btree_gin` (for search) in this database. Both are trusted: the
database's owner can enable them, without a superuser. Another role needs the `CREATE` privilege on the database.

**TLS.** Set `sslmode` in `ORBIT_DATABASE_URL`: `prefer` (the default: TLS when the server offers it), `require` (TLS or no connection; the certificate is not checked), `verify-ca` (also a trusted CA) or `verify-full` (also the host name; use it on a network that you do not control). Orbit trusts the public web CAs built into the binary, not the system CA store. For a private CA, set `sslrootcert` to its PEM file; for a client certificate, `sslcert` and an unencrypted `sslkey`. `orbit db` gives the same URL to `psql`, which does not trust the public web CAs: with `verify-ca` or `verify-full` and no `sslrootcert`, Orbit connects but `orbit db` does not.

## Orbit Cloud: one Postgres, several Orbit servers

Orbit Cloud is one shared installation: one Postgres database and several Orbit servers behind a load balancer. Each server is the same binary (backend and embedded frontend) with the same configuration. All customers use the same database:

- A customer's data is kept apart by workspace. Accounts are global, so one person can be a member of workspaces of several customers with one login.
- The root user and the instance admins are the Orbit Cloud operators, not customers.
- Instance settings (email, open registration, storage, automatic backups) apply to every customer. Customers join by open registration or by invitation.

A request, a live socket or a co-editing socket can go to any server; sticky sessions are not necessary. SQLite stays one server.

### Deployment

- **Postgres:** one database with failover (a managed service, or Patroni). Connect directly or through a pooler in session mode: Orbit uses advisory locks and `LISTEN`/`NOTIFY`, which a pooler in transaction mode (PgBouncer `pool_mode = transaction`) breaks. Give each server its share of the Postgres `max_connections`. Set the pool size with `ORBIT_DATABASE_MAX_CONNECTIONS` (default 20). Each server uses up to two times this value, plus one connection for the ownership lock. The cluster listener uses a connection from a pool. A write waits at most 30 seconds for another write to finish. Then it fails, and a background task tries again on its next round.
- **Configuration on every server:** the same `ORBIT_DATABASE_URL`, `ORBIT_APP_KEY` and `ORBIT_PUBLIC_ORIGIN`. `ORBIT_TRUSTED_PROXIES` holds the load balancer addresses.
- **Storage:** save a bucket in **Admin → Storage** and turn on attachments and backups in S3 before the second server starts. The local disk of a server then holds only temporary files (upload staging, backup downloads), so it can be an ephemeral volume. While other servers run, Orbit refuses to move attachments back to local disks (409 `storage_shared`), and a server that hears other servers while attachments are local logs a warning.
- **Load balancer:** check `/health/ready` and remove a server on 503. Keep WebSockets open for a long time (idle timeout of 1 hour or more) for `/api/v1/workspaces/{id}/events`, the live socket (`/api/v1/workspaces/{id}/live`) and the co-editing socket of a page.
- **Stopping a server:** set `ORBIT_SHUTDOWN_DELAY_SECONDS` (0 to 300, default 0) to a little more than the load balancer's health check interval. After SIGTERM, `/health/ready` reports 503 (`accepting`) at once and the server still serves for that long, then drains for up to 30 s. Give the orchestrator a stop timeout of at least the delay plus 30 s.
- **Upgrades:** run `orbit migrate run` once (or let the first new server do it; a lock makes the others wait), then replace the servers one at a time. A migration must keep the previous release working until all servers run the new one: old servers stay ready on a newer schema, but an old server cannot start on it. Exception: stop every server before the upgrade to migration 0076 (see [Upgrade to migration 0076 (API token scopes)](#upgrade-to-migration-0076-api-token-scopes)).
- **CLI on a running cluster:** `root`, `recovery-link`, `setup-token`, `migrate status` and `backup create` work while the servers run. They refuse a database that needs migrations (run `orbit migrate run`). `backup restore`, `migrate run --reset`, `db-reset` and `attachments compress` need every server stopped.
- **Restore:** stop every server before `backup restore` (see [Restore rollback or ownership error](#restore-rollback-or-ownership-error)). This is a full outage; choose the backup schedule for it.
- **Write throughput:** each write transaction takes Postgres advisory locks. The most frequent writes to one workspace (chat messages, reactions and read state, page and comment edits, co-editing, task and database row edits, mail reading and delivery) take the lock of that workspace, so writes to different workspaces can run at the same time. Writes to the same workspace run one at a time. The job queue has its own lock. Other writes (for example sign-in, administration, imports and migrations) take the global lock: they run one at a time, and no workspace or job write runs at the same time. Set `ORBIT_WRITE_LOCK=global` on all servers to make each write take the global lock, as before workspace locks. One server examines the locks each second. It logs a warning (`slow write transaction holds a write lock`) for each transaction that is older than 2 seconds and holds a lock. The `application_name` field of the warning gives the source file and the line that started the transaction. The warning `slow write transaction ended` gives the full duration.

### How the servers share state

| Area | How |
|---|---|
| Ownership | Each server holds the ownership advisory lock shared, checks its lock connection every 5 s and stops when it is lost. Restore and reset hold it exclusive. |
| Cluster messages | `LISTEN`/`NOTIFY` on the channel `orbit_cluster` (`server/internal/live/cluster`). A server subscribes before it accepts connections, beats every 5 s, and counts as stopped after 20 s without a beat. A lost listener connection makes the server read the database again. |
| Live socket (chat, presence, typing) | Numbered events are in `live_events` (the newest 1000 for each workspace), so a client can reconnect to any server and get a replay. Signals and presence go through cluster messages. |
| Co-editing | Each server has its own room for an open page; small updates and cursors go to the others at once. The update log is the truth: before a server writes, projects or compacts a document, it reads what the others logged, in the same serialized write transaction. |
| Sign-in | 2FA and passkey steps are in `auth_pending`; failed sign-ins and registrations in `auth_throttle_emails` and `auth_throttle_ips`, so a lockout holds on every server. |
| Request limits | The authentication, recovery/registration and invitation classes count in `rate_limit_windows` (one atomic upsert per request and subject, without the write lock), so their limits hold for the cluster. The other classes count in each server's memory (see [Limits](#limits)). |
| Email caps | Registration, password reset and invitation emails are logged in `email_sends` for 24 hours; the per-address, per-workspace and per-inviter caps hold for the cluster. |
| Jobs | Durable jobs are claimed in the database; a job kind's limits hold for all servers (see [Background job limits](#background-job-limits)). Schedules are unique per job kind. Push notifications are claimed once. |
| Storage settings | A save in **Admin → Storage** tells the other servers; each also compares the saved settings every 5 s. |
| One server at a time | Image compression takes a cluster-wide lock. A Notion import cancel checks the jobs table for a running import. |

### Background job limits

Two settings control how many background jobs run at the same time:

- **Per server:** `jobs.concurrency` (`ORBIT__JOBS__CONCURRENCY`, default 4) is the number of jobs one server runs at the same time. It sets the size of the server, so it stays in the configuration file and a change needs a restart.
- **Per job kind:** in **Admin → Background jobs**, the root user sets two limits for each job kind that customers start (Notion scans, Notion imports and workspace exports):
  - **All servers:** the number of jobs of the kind that run at the same time on all servers together. Default: 2.
  - **Per workspace:** the number of jobs of the kind that one workspace runs at the same time while a different workspace has a job of the kind waiting. Default: 1. When no other workspace waits, one workspace can use all the slots of the kind. Thus, one customer cannot stop the imports of the other customers.

  An empty field means no limit. **Reset to defaults** puts the values from the code back in the form. Save to apply them.

The limits are in the `job_limits` table. Each server reads the table each time it starts a job, so a change applies to all servers at the next job start. A restart is not necessary. A job that already runs continues. A saved value that is the same as the default removes the row of the kind, so a later change of the default in the code applies to it. Each save writes `instance.job_limits_updated` to the audit log. The API is `GET` and `PUT /api/v1/admin/jobs/limits` (root user only).

The maintenance jobs (retention, integrity check, scheduled backup, Notion cleanup) always run one at a time. You cannot change their limit.

A job counts against a limit until it ends or its lease expires (5 minutes without a heartbeat). If a server stops suddenly, its jobs hold their slots until their leases expire.

### Limits

- **Rate limits** (`ORBIT_RATE_LIMIT_*`, see [Request limits and email caps](#request-limits-and-email-caps)): the authentication, recovery/registration and invitation limits hold for the cluster. The upload, chat, general and public API/MCP limits and the co-editing connection limits count on each server: with N servers the effective limit is N times the setting. A database write for each of those requests would put every request of the cluster through the one writer (see **Write throughput**), so they stay in memory. Add a request limit at the load balancer if you need a cluster-wide one. The sign-in lockout and the email caps are shared.
- **Event order:** the events of one server's writes keep their commit order. Two writes to the same workspace on two servers in the same moment can reach clients in the other order; the next event or a reload corrects the view.
- **A server that stops without a beat:** its members show as online for up to 20 s more.
- **Page lock:** a lock or unlock closes the page's sockets on every server; an edit that another server receives in the same moment can still be saved.

### Limits per account and workspace

The root user and the instance admins set these limits in **Admin → Settings → Limits**. Workspace owners and workspace admins cannot change them (403 `installation_admin_required`). They apply to every installation, also SQLite. For the first two, empty or 0 is unlimited. A lower limit refuses only new work: nothing that exists is removed or cut.

- **Workspaces per account** (default 10): how many workspaces one account may own, not counting workspaces in the trash. Creating a workspace, restoring one from the trash and transferring ownership to an account at the limit fail with 409 `workspace_limit_reached`. The root user and the instance admins are not limited.
- **Storage per workspace** (default 1 GB): the bytes of files one workspace stores. This includes task and comment attachments, page and chat files, custom emoji and stickers. A file is counted once per workspace, however often it is attached. Profile pictures belong to the account and do not count. An upload that would go over the quota fails with 413 `storage_quota_exceeded` before Orbit stores the file. Members see the use and the quota in **Settings → General**.
- **Chat message length** (default 20,000 characters, 100–40,000, never unlimited): the most characters a new or edited chat message can have, from every path: the app, the API and MCP, external agents' `send_message`, scheduled messages and reminders (checked when saved and again when sent), and integrations (an incoming webhook's longer text is cut to it). A longer one fails with 422 `chat_message_too_long`, whose detail names the limit. Messages that exist keep their text; a longer one must be shortened to be edited. The web and iPhone composers read the limit from `GET /api/v1/auth/options` (`chat_message_max_chars`).
- **Outside images loaded at once per server** (default 32, 1–256): outside images in messages, link cards, pages, covers and comments load through Orbit (`GET /api/v1/image`), so the other server sees Orbit's address, not the reader's, and gets no cookie and no `Referer`. Only public `http(s)` addresses are fetched, on every redirect (at most 3); at most 5 MB and 10 seconds; only PNG, JPEG, GIF, WebP and AVIF bytes pass (never SVG). One user has at most 6 fetches at once; more wait, up to 10 seconds. Each image can use up to 5 MB of memory while it loads. Every server applies a change within a minute.

Both checks run in the serialized write transaction, so they hold for concurrent requests on every server. Orbit calculates storage use from the stored files (`attachment_blobs`), so existing data counts at once. A deleted file stops counting when Orbit removes it from storage: about a day after its last reference goes. Files of trashed tasks, pages and messages count until the trash is emptied or purged.

1 GB is enough for a small team: it holds 40 files at the largest upload size (25 MB). With 10 workspaces per account, it limits one open-registration account to 10 GB. Raise the quota for customers who need more. Installations that kept the old 5 GB default got 1 GB with migration 0059; a quota the admin chose stays.

## Billing (Orbit Cloud)

With `ORBIT_CLOUD=true`, every workspace needs a Stripe subscription to stay writable after its trial (7 days by default, `ORBIT_TRIAL_DAYS`). Each workspace pays one flat price for its plan; the plan is the Stripe price in `ORBIT_STRIPE_PRICES`. There is no free plan. A self-hosted server (`ORBIT_CLOUD` not set) has no billing routes, no billing page and no read-only check.

- **Access.** A workspace whose subscription is `active`, `trialing` or `past_due` (Stripe still retries the card) has full access. Without one, a workspace is on a trial for `ORBIT_TRIAL_DAYS` days (default 7) from its creation: it is writable, but holds at most `ORBIT_TRIAL_TASKS` tasks (default 50) and `ORBIT_TRIAL_PAGES` pages (default 20), not counting the trash, and `ORBIT_TRIAL_MEMBERS` members (default 3, pending invitations count). A change applies to every workspace without a subscription at the next restart, including ones already on a trial. Anything that would add tasks or pages past a limit fails with 402 `trial_limit_reached`: creating them, restoring them from the trash, and copying pages (a copy with sub-pages counts every page it copies); these are counted inside the write's transaction, so concurrent creates cannot pass a limit. An invitation past the members limit also fails with 402 `trial_limit_reached`. At the tasks limit, a GitHub `issues` or `pull_request` webhook that would create or restore a task is answered with 202 and dropped, and a Discord event gets 402 `trial_limit_reached`. A Notion import stops at the pages limit with a message. After the trial, without a subscription or with any other status (`canceled`, `unpaid`, `paused`, `incomplete`…), the workspace is read-only: members can read and search everything, and owners and admins can still export the whole workspace (see [Workspace export](#workspace-export)), but a member's write fails with 402 `workspace_read_only` (anyone else gets the usual 401 or 404). Co-editing sockets still show documents and drop edits; a socket that was editing when the workspace became read-only closes, on every server, and the editor reconnects read-only. Writes that stay open: subscribing (**Settings → Billing**), starting a workspace export, deleting or restoring the workspace, removing members or leaving, revoking invitations, creating and revoking API tokens, disconnecting GitHub, cancelling a Notion import, and the reader's own read markers and list preferences. Integrations do not write: a GitHub `issues` or `pull_request` webhook is answered with 202 and dropped (installation events still update the connected repositories), a Discord event gets 402 `workspace_read_only`, and a running Notion import fails with a read-only message.
- **Subscribing.** The workspace owner chooses a plan in **Settings → Billing**. Orbit creates a Stripe customer for the workspace and sends the owner to Stripe Checkout. Afterwards the owner opens the Stripe Billing Portal from the same page to change the card, the plan, or cancel. Other members see the status only.
- **Duplicate checkouts.** Before it opens a new Checkout for a workspace that already has a Stripe customer, Orbit asks Stripe for the customer's subscriptions. If one is `active`, `trialing` or `past_due`, the checkout fails with 409 `subscription_active` and Orbit queues a `billing.stripe_sync` job for that subscription, so a missed or late webhook cannot lead to a second subscription. Otherwise Orbit expires the customer's open Checkout Sessions first, so an older Checkout tab cannot subscribe the workspace again.
- **Deleting a workspace.** When the owner moves a workspace with a subscription to the trash, Orbit cancels the subscription at Stripe at once, with no proration credit and no final invoice. The delete queues a `billing.stripe_cancel` job in the same transaction, with the subscription id in its payload, so the cancel still runs after a Stripe outage (it retries with backoff for about two days) and after the workspace is purged. A subscription that Stripe has already cancelled, or no longer knows, counts as done. After the cancel, the job queues `billing.stripe_sync`, which stores the `canceled` status. The workspace stays in the trash for 30 days. Restoring it does not resume billing: after its trial, the restored workspace is read-only until the owner subscribes again.
- **Orbit Cloud needs a mail server.** Save one in **Admin → Outgoing email (SMTP)** right after setup. The mail settings live in the database, so the server starts without them, but until one is saved email change, invitations by email, password reset and sign-up do not work. Meanwhile the server logs a warning at startup, and installation admins see a red banner in the web and mobile apps that links to Admin → Outgoing email (SMTP). Customers see nothing. Removing the mail server fails with 409 `smtp_required` (save a different one instead), and **Open registration** needs it even when a sign-in provider is configured (409 `email_not_configured`).
- **Admin actions on customer accounts are never silent.** In **Admin → Users**, Change email, the password reset and Reset two-factor need the mail server (`409 smtp_required`, and the apps turn the actions off with the reason) and email the person: both addresses for an email change, the reset link to the account's address, and a notice for a two-factor reset. The admin never sees a password reset link: the action is **Send password reset email** and answers `202` with `sent_to` instead of `url`. A failed send does not undo the action; the server logs a warning.
- **Ownership transfer.** Orbit Cloud does not support ownership transfer yet: the request fails with 409 `transfer_unavailable`, and the clients hide the action. A self-hosted server keeps it.
- **Webhook.** In the Stripe Dashboard (Workbench → Webhooks), add a destination with the **Snapshot** payload for `https://<public origin>/api/v1/billing/stripe/webhook` and these events: `checkout.session.completed`, `customer.subscription.created`, `customer.subscription.updated`, `customer.subscription.deleted`. Put its signing secret in `ORBIT_STRIPE_WEBHOOK_SECRET`. Orbit checks the signature (at most 5 minutes old), records each event once, and queues a `billing.stripe_sync` job that reads the subscription again from Stripe. Events that arrive late, twice or out of order therefore all end in Stripe's current state. A failed job retries with backoff for several hours; see **Admin → Background jobs**.
- **Billing Portal.** Turn on the customer portal in the Stripe Dashboard (Settings → Billing → Customer portal) in each mode you use. Without a saved portal configuration, Stripe refuses to open the portal and Orbit answers 502 `stripe_unavailable`.
- **Your own workspace.** The root user's first workspace needs no subscription: it always has full access, with no trial and no limits. Orbit marks it when the root user creates it (at setup, or later if the root user had none). On an installation that existed before this rule, the upgrade marks the oldest workspace the root user owns, including one in the trash. Other workspaces of the root user pay like any other workspace. Changing the root user (`orbit root set`) does not move the mark.
- **Products and prices.** `STRIPE_SECRET_KEY=sk_… scripts/stripe-setup.sh` creates the Orbit product with a monthly and an annual price per workspace, and the default Billing Portal configuration (customers can switch between monthly and annual, update their card, and cancel), and prints `ORBIT_STRIPE_PRICES`. Run it once in each mode: the price ids differ, and a second run creates nothing new. With `ORBIT_WEBHOOK_URL` set, it also creates the webhook and prints its signing secret.
- **Local testing.** Use test-mode keys (`sk_test_…`) and forward events with the Stripe CLI: `stripe listen --forward-to http://127.0.0.1:8080/api/v1/billing/stripe/webhook`. The CLI prints the signing secret (`whsec_…`) to put in `ORBIT_STRIPE_WEBHOOK_SECRET`. Pay with the test card `4242 4242 4242 4242`.
- **API version.** Orbit sends `Stripe-Version: 2026-09-30.endive` with each request. Webhook events use the endpoint's own API version; Orbit only reads ids from them, so that version does not matter.

## Workspace export

A workspace owner or admin exports the whole workspace in **Settings → Export** (`POST /api/v1/workspaces/{id}/exports`). The export is for data portability and for customers who leave, so it also works on a read-only workspace. A `workspace.export` background job writes one ZIP file. Only one export of a workspace is queued or running at a time; a second start fails with 409 `export_in_progress`. The job kind has the usual limits in **Admin → Background jobs** (default: 2 on all servers, 1 per workspace while another waits).

- **Who sees what.** The export uses the view of the member who starts it. It contains every task (also tasks in the trash), every live teamspace page, every public chat channel, the member's own private pages, and the private channels and direct messages that the member is in. Other members' private pages, private channels and direct messages are not in it. The job checks the permission again when it runs.
- **Download.** `GET /api/v1/workspaces/{id}/exports` lists the exports that have not expired. `GET …/exports/{export_id}/download` streams the ZIP to an owner or admin of the workspace; there are no public links. Orbit writes `workspace.export_created` and `workspace.export_downloaded` to the audit log.
- **Storage.** The job writes the ZIP to a temporary file under the backups directory (`ORBIT_BACKUPS_PATH`), then stores it as `exports/{workspace_id}/{export_id}.zip` where new attachments of the workspace go: the workspace's own bucket, else the bucket of **Admin → Storage** when attachments are in S3, else `<backups>/exports/` on the server's disk. On Orbit Cloud (attachments in S3) every server can serve the download. Backups do not include exports. The server needs free disk space for one ZIP while an export runs. A ZIP in S3 is one PUT, so it can be at most 5 GiB.
- **Expiry.** An export is deleted with its ZIP 7 days after it is ready, by the daily retention job. An export that is still queued or running after 24 hours is marked failed. A failed export is removed after 7 days.
- **Archive layout.** Each ZIP has a `README.txt` that describes it. JSON field names are snake_case and stable; times are RFC 3339 in UTC.

| Path | Content |
|---|---|
| `workspace.json` | Name, creation time, who exported it, members (name, email, role), teamspaces, projects with their statuses, labels, milestones, cycles and `fields` (the task fields the project shows, in order), and `task_fields` (the task field gallery: id, name, kind, select options with id, name and color) |
| `tasks/<KEY>-<number>.json` | One task: title, Markdown description, status, priority, dates, creator, assignees, labels, relations, comments, attachments, activity (its audit events), `field_values` (`{field_id, value}`; a select value is an option id), `deleted` for the trash |
| `pages/<Teamspace>/<Page>.md`, `pages/Private/<Page>.md` | Each live page as Markdown (the same converter as the page export); sub-pages in `<Page>/`, page files in `<Page>/assets/` |
| `pages/comments.json` | The comment threads of the exported pages |
| `chat/<channel>.json`, `chat/DM - <names>.json` | One conversation: members, messages with reactions, files and thread replies |
| `files/<file-id>/<name>` | Each file of a task, comment or chat message, once; the JSON refers to it by `path` |

Not in the export: pages in the trash, page version history, notifications, saved views, API tokens, integration settings, custom emoji and stickers. A file that is missing from storage is listed at the end of `README.txt` and the export continues.

## Object storage (S3), backups and a lost server

The root user saves an S3-compatible bucket (AWS S3, Cloudflare R2, MinIO, …) in **Admin → Storage**. Orbit writes, reads and deletes a test object before it saves the bucket. The secret key is encrypted with the app key. Then three settings apply:

- **Files in S3**: all uploaded files (task and comment attachments, doc and chat files, custom emoji, stickers, mail attachments, profile pictures). New files go to the bucket, and existing files move there in the background (the page shows how many are left). Turning it off moves them back to this server. Uploads are still staged on the local disk first. The bucket can be removed only when no attachment file is left in it.
- **Backups in S3**: each new backup is uploaded to `backups/snapshots/{id}/` in the bucket (manifest last) and removed from this server. The Backups page lists local and S3 backups; download and restore fetch an S3 backup into `<backups>/downloads/` and verify its checksums first. Pre-migration backups stay local.
- **Automatic backups**: off (the default), every hour or every day. `ORBIT_AUTOMATIC_BACKUPS` can set it instead. After each new backup, manual or automatic, retention keeps the backups of the last 24 hours (up to 24), the newest backup of each of the last 7 days, and the newest of each of the last 4 weeks, local and in S3. Pre-migration backups are not part of retention.

With attachments in S3, a backup holds the database (and the files still on this server), not the bucket's files. So Orbit does not delete an unused file from the bucket at once: it keeps it 40 days, longer than any kept backup, so a restored older database still finds its files. The root user can change this in **Admin → Storage → Keep deleted files in S3** (1 to 365 days). With fewer days than the oldest kept backup, a restore from that backup can miss files.

The `orbit backup` commands use the bucket saved in Admin → Storage and decrypt its secret with `ORBIT_APP_KEY`. With Postgres, or with SQLite on a server that still has its database, stop the servers and restore:

```sh
orbit backup list            # the last column says local or s3
orbit backup restore <id>
```

When the database is lost too (an SQLite server is gone), restore on a new server and give the bucket in environment variables. They come before the saved bucket:

```sh
export ORBIT_BACKUP_S3_ENDPOINT=https://s3.eu-central-1.amazonaws.com ORBIT_BACKUP_S3_BUCKET=orbit-files \
  ORBIT_BACKUP_S3_ACCESS_KEY_ID=… ORBIT_BACKUP_S3_SECRET_ACCESS_KEY=…   # optional: _REGION, _PREFIX, _PATH_STYLE=true
orbit backup list            # the last column says local or s3
orbit backup restore <id>
```

Set the same `ORBIT_APP_KEY` on the new server before you start Orbit: without it, Orbit cannot read the saved S3 secret and does not start while a bucket is saved. Data written after the last backup is lost, so choose the schedule by how much data you can lose.

### Restore one page or one task

To get back one page or one task, you do not need to stop the server or restore the whole database. An instance admin opens a backup, picks a workspace and an item, and Orbit copies the item into the live workspace as a new item. Nothing else in the live database changes. The API is `GET /api/v1/admin/backups/{id}/workspaces`, `GET …/workspaces/{workspace_id}/items?kind=page|task&q=` and `POST …/workspaces/{workspace_id}/restore`.

- Orbit verifies the backup's checksums first. It checks each backup at most once in 10 minutes per server. A backup in S3 is fetched into `<backups>/downloads/` as for a download.
- Orbit reads the snapshot and never writes to it: the SQLite file opens read-only, and Postgres `COPY` files (`.copy.zst`, or `.copy` in older backups) are parsed.
- The workspace must still exist and must not be in the trash.
- A page gets the title "<title> (restored)". With sub-pages, the copy keeps their structure and titles. It goes under its old parent when that page is live in the same space, else to the top level of its teamspace. If the teamspace is gone, the restore fails (`teamspace_missing`). A private page goes back only to its owner's private space, and only while the owner is a member.
- A task gets the title "<title> (restored)" and a new number in its old project. If the project is gone or in the trash, the restore fails (`project_missing`). The status and labels are matched by name in the live project; without a match the task gets the first status and no label. Assignees who left the workspace are dropped.
- Files are shared with the live workspace when it still has the same bytes. Otherwise Orbit uploads them again from the backup's `attachments/` folder, or from the blob store (S3 keeps unused files for 40 days). The response counts the files it could not find in `missing_files`. Restored files count toward the storage quota.
- Not restored: comments, page versions, favorites, visits, task relations, sub-tasks and activity.
- Each restore writes the audit event `backup.item_restored` with the backup id, the kind, the old id and the new id.

### A workspace's own bucket

Workspace owners and admins can connect their own bucket in **Settings → File storage** (permission `storage.manage`). The workspace's attachment files (`blobs/{workspace_id}/…` under the bucket's prefix) then go to that bucket, whatever Admin → Storage says. Backups stay with the installation.

- The endpoint must be `https` on a public internet address. Orbit refuses local and private addresses, also when a host name resolves to one, so a workspace cannot make the server reach its own network. A team with a MinIO on a private network cannot use it here; the root user can use it in Admin → Storage instead.
- Orbit tests the bucket like the installation's bucket. Two stores must not overlap: the same endpoint and bucket with the same prefix, or a prefix that contains the other (the bucket root contains all), is refused. Orbit refuses a workspace bucket that overlaps the installation's bucket or another workspace's bucket, and refuses an installation bucket (Admin → Storage) that overlaps a workspace bucket, also a removed one whose files still move back.
- After the save, existing files move from this server's disk and the installation's bucket to the workspace's bucket in the background, as when the root user turns on attachments in S3. The page says "Checking which files to move…" until the first pass counted them, then shows how many are left. Files stay readable during the move.
- **Remove** sends new files to the installation's storage again. The files in the workspace's bucket move back and are deleted from it. When none are left, the bucket disappears from the settings. To change the endpoint, bucket or prefix, remove the bucket first and wait for that.
- As with the installation's bucket, Orbit keeps an unused file in the workspace's bucket for 40 days. If the bucket fails (for example, revoked keys), other workspaces are not affected: reads try the other tiers, and cleanup skips that bucket until it works again.
- Files in a workspace's bucket still count toward the workspace's storage quota.
- When a workspace is deleted for good, its files in its own bucket stay there.

### Drive files

Chat files larger than the upload limit, video playback copies and office previews also use Drive and its bucket: see [file-previews.md](file-previews.md) (LibreOffice install, CORS `ExposeHeaders`, `ORBIT_MEDIA_*`).

Drive (one drive per workspace, all members read and write) stores its files in the workspace's own bucket while it is active, else in the installation's bucket; without a bucket, Drive answers `drive_storage_not_configured`. Objects are `drive/{workspace_id}/{blob_id}` under the bucket's prefix, outside `blobs/` and `backups/`, so the attachment mover and cleanup never touch them.

- Browsers send and fetch the bytes directly with presigned URLs (5 minutes for downloads, 1 hour per upload part). The bucket needs a CORS rule for the Orbit origin that allows `GET`, `PUT` and `HEAD` (any request header); without it, uploads and folder ZIP downloads fail in the browser. The `ETag` header does not need to be exposed: Orbit completes multipart uploads from the bucket's own part list.
- Orbit's Content Security Policy allows fetches, images and media only from the configured buckets (the installation's and every workspace's, including one being removed): their `https` origins are added to `connect-src`, `img-src` and `media-src` when the storage settings are saved, on every server, without a restart. A bucket on plain `http` is never added: pages cannot reach it (a local test setup can serve the bucket on Orbit's own origin through a proxy instead).
- Add a lifecycle rule that aborts incomplete multipart uploads after 7 days as a backup; Orbit's hourly `drive.maintenance` job cancels uploads after 6 days, deletes trash older than 30 days and deletes the objects of deleted files.
- Thumbnails and video posters are small objects next to the file (`drive/{workspace_id}/{blob_id}.thumb` and `.poster`), made by the browser; they are deleted with the file. The browser reads older images and videos (for their first thumbnail) with presigned GETs, so the CORS rule must allow `GET` from the Orbit origin.
- Changing or removing the bucket does **not** move Drive objects: copy `drive/` to the new bucket first.
- When a workspace is deleted for good, its Drive objects stay in the bucket.
- Public links (`/s/<token>`): every member can make one for a file or folder; the creator, or an owner or admin (`drive.shares.manage`), turns it off, and it stops at once. Only the token's SHA-256 is stored. A folder link reaches only that folder and what is below it. A link with a password (12+ characters) gives a pass for one hour; wrong passwords are throttled per link and IP address like sign-in, and password tries (`/unlock`) share the sign-in request limit (`authentication_per_minute`). Opening a link, its folders and downloads use the normal limit (`general_per_minute` per IP address), so many people behind one office address can browse a large folder. Downloads are redirects to 5-minute bucket URLs and are counted. Every failure answers the same "Link not available". Making and turning off links is in the audit log (`drive.share_created`, `drive.share_revoked`).

### Importing the wellrox-cloud files

`orbit drive import-wellrox-cloud --workspace <id> --d1-export <dump.sql> [--dry-run]` adds the files of the old
wellrox-cloud Worker to one workspace's Drive, in the folder `/wellrox-cloud/` (`wellrox-cloud (2)` if a member already
has that name). It writes database rows only: the objects stay in the bucket, and their keys go into Drive as they are.

- Input: a `wrangler d1 export` SQL dump of the Worker's D1 database (tables `nodes`, `blobs`, `trash_entries`; the
  older `folders`/`file_metadata` tables are not read). Orbit loads it into an in-memory database and refuses a dump
  that attaches databases, vacuums or loads extensions.
- The workspace's Drive bucket (its own bucket, else the installation's) must be the bucket that holds the objects.
  With a bucket prefix, the Worker's keys must start with it. Keys in Orbit's own areas (`blobs/`, `backups/`, `drive/`)
  are refused, because Orbit's cleanup could delete them. The Worker's own keys `blobs/<22-character id>` are the
  exception: Orbit's attachment cleanup and mover only take `blobs/{workspace_id}/…`.
- Stop Orbit first, also for `--dry-run` (the ownership lock). A real run makes a backup first, then writes everything
  in one transaction. A dry run makes the same transaction and rolls it back, and prints the same report: folders,
  files and bytes, items in the trash, missing objects (HEAD check), refused keys, renamed names, size differences.
- Items in the Worker's trash go to Orbit's trash with their original date; items trashed more than 30 days ago are
  deleted forever (with their objects) by Orbit's next hourly maintenance, as the report says. Items whose trash entry
  was purged, files whose object is missing, and nodes outside the tree are left out.
- Each item keeps its Worker id (`source_ref`): a second run adds only what is new and keeps members' changes.
- After the import, the Worker and Orbit share the objects: the Worker must not delete or replace them any more (set it
  read-only), and a file that Orbit deletes forever is gone for the Worker's old links too.

## Large images

The web client makes a JPEG, PNG or WebP of 512 KiB or more smaller before upload: at most 2560 px on the long edge, re-encoded as WebP. GIF, SVG and animated images stay as they are.

To do the same to images that were uploaded before, the root user clicks **Compress images** in **Admin → Storage**. It runs in the background while Orbit serves, for files on this server and in S3, and the page shows its progress. Each file keeps its task, page and chat references; the file names change to `.webp`. The originals are replaced: make a backup first if you want to keep them. The old file is released like any unused file, so in S3 it stays 40 days for older backups. Running it again does not change the result.

While Orbit is stopped, the same works from the command line for files on this server (files in S3 are skipped):

```sh
orbit attachments compress --dry-run   # reports the savings, changes nothing
orbit attachments compress
```

## Password recovery without SMTP

The root user opens **Admin → Users**, selects **Manage → Create password recovery link** for the account and shares the 30-minute link through an authenticated channel. The root user changes their own password in Profile instead.

If the person also lost access to their email address, first change it in **Manage → Change email** (see [Email, registration and the app key](#email-registration-and-the-app-key)), then create the recovery link. Changing the email deletes recovery links created before it.

On Orbit Cloud the admin never gets the link. **Manage → Send password reset email** emails it to the account's address (same 30 minutes, the email says an administrator started it), and the request answers `202` with `sent_to` and no `url`. It needs the mail server (`409 smtp_required`), like Change email and Reset two-factor. A person who lost access to their address gets the email changed first, which also emails the new address.

If the root user lost their own password, use (on SQLite, after you stop Orbit) `orbit recovery-link --email <email> --origin <https-origin>`. Never log a link. Unknown or suspended accounts do not receive a link.

## Security checks after proxy changes

- An HTTPS request through a trusted proxy must receive HSTS.
- A login response must use `__Host-orbit_session` with `Secure`, `HttpOnly`, `SameSite=Lax`, and no `Domain`.
- Requests from untrusted peers cannot supply trusted request IDs or forwarded transport.
- A trusted proxy's `X-Request-Id` is used only when it is 1–128 characters of `A-Z a-z 0-9 - . _ : /`. Orbit
  generates a new ID for any other value; it does not reject the request.
- Unsafe API calls with a missing or different `Origin` must return `origin_forbidden`.
- Unknown `/api/*` paths must return `application/problem+json`, never SPA HTML.
- `/api` itself and wrong methods on known API routes must return Problem Details.
- Production mode requires an HTTPS public origin and at least one explicitly trusted proxy. Requests without a verified HTTPS transport are rejected. Development mode is loopback-only.
- Tune the `ORBIT_RATE_LIMIT_*` variables only after observing the endpoint-class defaults (see [Request limits and email caps](#request-limits-and-email-caps)). Limit responses are correlated `429` Problem Details with `Retry-After`; IPv6 clients are grouped by `/64`. The in-memory limiter keeps at most 16,384 entries; when it is full it forgets the entry with the fewest requests, so a flood of new addresses never locks out new clients and does not reset a client at its limit.
- If metrics are enabled, the configured private `/metrics` listener must be reachable only by the monitoring network and must not appear on the public listener.

## Request limits and email caps

Set them with `ORBIT_RATE_LIMIT_<KEY>`, the key in upper case (for example `ORBIT_RATE_LIMIT_GENERAL_PER_MINUTE`).

| Key | Default | What it limits |
|---|---|---|
| `authentication_per_minute` | 30 | Sign-in, sessions, setup and OAuth requests, and passwords of public Drive links. Cluster-wide. |
| `recovery_per_minute` | 10 | Password reset and open registration requests. Cluster-wide. |
| `invitation_per_minute` | 60 | Invitation requests. Cluster-wide. |
| `upload_per_minute` | 120 | Attachment and chat file uploads. Per server. |
| `general_per_minute` | 600 | Every other API request (chat: 3 times this). The public API (`/api/public/…`) and MCP (`/mcp`) have their own budget with this limit, apart from the web app's. Per server. |
| `workspace_multiplier` | 10 | A workspace may make this many times each limit above. |
| `account_email_cooldown_seconds` | 60 | Time between two registration, password reset or email change emails to one address. |
| `account_emails_per_day` | 5 | Registration, password reset and email change emails to one address in 24 hours. |
| `invitation_emails_per_workspace_per_day` | 100 | Invitation emails of one workspace in 24 hours. |
| `invitation_emails_per_inviter_per_day` | 50 | Invitation emails one person sends in 24 hours, in all workspaces. |

- **Who a request counts against:** first its client IP address, then its credential (the session cookie or the `Authorization` header: a session, an API token, an MCP token), then, for a request with a credential, the workspace in its path (`/api/v1/workspaces/{id}/…` or `/api/public/v1/workspaces/{id}/…`). The first one over its limit refuses the request with `429 rate_limit_exceeded`, and the ones after it do not count it. So a client without a credential cannot use up a workspace's budget, and one address can use at most its own limit of it. The workspace is charged only for a response below 400, because an error does not show that the credential was accepted: a made-up cookie or token gets `405` or `400` before it is checked. So a client cannot use up a workspace's budget without a valid credential of the workspace. Each class has its own budgets, so public API and MCP traffic cannot use up the web app's.
- **Account emails:** registration, password reset and email change links to one address share the cooldown and the daily cap, on every server. Over the cap, Orbit sends nothing and gives the usual `202` answer, so the answer does not tell whether an account exists. Requests for which no email goes out (an unknown address for a reset, an existing account for registration or an email change) do not count. The notice to the old address after an email change has no cap.
- **Invitation emails:** an email invitation over a cap is taken back and answered with `429 invitation_email_limit` and `Retry-After`. Invitation links (`"delivery": "manual"`) have no cap. The subject is always "You have been invited to Orbit"; the body names the workspace on one line, in quotes, without control or direction characters, and at most 60 characters long. The inviter's name is not in the email.
- Values: the per-minute limits 1 to 1,000,000; `workspace_multiplier` 1 to 1000; the cooldown 0 to 86,400 seconds; the daily caps 1 to 100,000.
- **Fixed HTTP limits:** a client must send a request's headers within 30 seconds, or Orbit closes the connection. A request that has no response after 60 seconds gets `408 request_timeout`; WebSockets, uploads, downloads, exports and the Admin routes have no such limit. A request body may be at most 2 MiB, except a `multipart/form-data` upload, which may be up to `ORBIT_UPLOAD_MAX_REQUEST_BYTES`. Give the reverse proxy timeouts at least this long.
- **Reverse proxy keep-alive:** keep the proxy's idle timeout for upstream connections to Orbit under 30 seconds. Orbit closes a connection that sends no request headers for 30 seconds, and a proxy that reuses such a connection gets an error.

## Monitoring and operational ownership

Existing endpoints:

- `GET /health/live` — process liveness
- `GET /health/ready` — serving readiness; treat 503 as take-out-of-proxy
- Optional private `GET /metrics` when `ORBIT_METRICS_LISTEN` is set

Alerting should live in the operator's existing monitor (systemd, Caddy, Prometheus, host disk checks). Do not scrape `/metrics` through the public origin.

Suggested thresholds:

- Readiness 503 for more than 2 minutes → page the primary
- Backup directory missing a verified snapshot newer than 36 hours → page the primary
- Filesystem for database/attachments/backups above 85% → ticket the fallback owner

Ownership template (fill with real names before rollout):

| Area | Primary | Fallback |
|---|---|---|
| Account recovery / invitations | | |
| Backups and restore rehearsal | | |
| Upgrades and rollback | | |
| Incident response | | |

Automated subset: `ORBIT_VERIFY_ORIGIN=https://… deploy/verify-production.sh`; with `ORBIT_VERIFY_SPA=1` it also loads the web app in headless Chromium and fails on a page or console error (`deploy/verify-spa.ts`, signed in too with `ORBIT_VERIFY_SESSION_TOKEN_FILE`). Restore rehearsal: `deploy/backup-rehearsal.sh <backup-id> /path/to/scratch` (with the same `ORBIT_*` variables as the server). Both require an operator-chosen host and off-host backup destination; they do not complete Tasks 10, 11, or 14 by themselves.
