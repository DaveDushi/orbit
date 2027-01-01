# This VM's Orbit deployment

Private team trial; upstream explicitly labels Orbit alpha, not production-ready.

- Canonical URL: https://orbit.wellrox.com/
  Since November 12, 2026 (12:15 UTC, outside a deploy) nginx, `ORBIT_PUBLIC_ORIGIN` and the sidecar's
  `ORBIT_PUBLIC_URL` use `https://orbit.easytomanage.com`; `orbit.wellrox.com` answers a 301 to it. Local checks need
  `-H 'Host: orbit.easytomanage.com'` (with `Host: orbit.wellrox.com` they get the 301).
- The exe.dev hostname `wellrox-orbit.exe.xyz` still reaches nginx, but browser writes must originate from the canonical URL.
- Source: DaveDushi/orbit, commit 46101ff0b41cc201460cf577b681246d9b47d191 on `main`
  (merge of `mobile-task-links` and `upstream-1125`: view_id on GET /tasks and MCP, iPhone link cards and Appearance;
  schema 20261123132531, 130 rows; November 25, 2026).
- Agent sandbox: installed for the Arthur pilot (Part A, 2026-11-19): broker + egress proxy, `ORBIT_AGENT_SANDBOX_KEY_FILE`
  in `/etc/orbit/orbit.env`, `AGENT_SANDBOX_BROKER_SOCKET` for the sidecar. Host guards live since 2026-11-16
  (`deploy/host-guards/README.md`). No agent has `sandbox_shell` ticked and no host is allowed: nothing runs until the
  owner does Part B (`deploy/agent-sandbox/PILOT.md` step 7).
- Support email (`docs/support.md`): inbound email is `POST /api/v1/hooks/support/{mailbox_id}/{secret}` on
  `ORBIT_PUBLIC_HOOKS_URL`. The hooks gateway lets it through since 2026-11-19 (rule 7 in
  `/etc/orbit-hooks-gateway/nginx.conf`, bodies up to 36 MB). Checked 2026-12-06 from outside: a well-formed fake
  mailbox id gets Orbit's `support_mailbox_not_found` problem+json, a malformed path the gateway's HTML 404, a 3 MB body
  reaches Orbit. One mailbox: `info@wellrox.com`, project "Support" (2026-11-19); Cloudflare Email Routing on
  `support-in.wellrox.com` (MX route1-3.mx.cloudflare.net) with the Email Worker → inbound URL delivered one test email
  that day. Nothing since: Microsoft 365 has no working mail flow redirect `info@` → `inbound@support-in.wellrox.com`
  (owner step, `docs/support.md`). Replies: SMTP `smtp.office365.com` is filled in but no password is saved, so no reply
  can be sent; plan: Cloudflare Email Service SMTP (`smtp.mx.cloudflare.net:465`, needs Workers Paid and the domain
  onboarded). This VM cannot open port 25 out (probe through Cloudflare MX impossible); port 465 to Cloudflare works.
  Mailbox SMTP passwords are encrypted with the existing app key (`ORBIT_APP_KEY_FILE`); no new env key.
- Chat webhook URLs and the `response_url` of button clicks use `ORBIT_PUBLIC_HOOKS_URL=https://orbit-hooks.easytomanage.com`
  (in `/etc/orbit/orbit.env` since f14e780; Cloudflare tunnel → hooks gateway → Orbit, outside this VM). Binaries before
  f14e780 refuse this key: a rollback to them also needs `/etc/orbit/orbit.env.before-hooks`.
- MCP public origin: `ORBIT_PUBLIC_MCP_URL=https://orbit-hooks.easytomanage.com` (in `/etc/orbit/orbit.env` since d8d3eb4,
  `docs/connect-your-agent.md`): a request with `Host: orbit-hooks.easytomanage.com` gets its own OAuth issuer and the
  resource `…/mcp`; authorize and consent stay on `orbit.easytomanage.com`. It works from outside only after Ops lets the
  MCP routes through the hooks gateway (`/etc/orbit-hooks-gateway/nginx.conf`, proposal `/tmp/mcpo/gateway/proposal.diff`).
  Binaries before d8d3eb4 refuse this key: a rollback to them also needs `/etc/orbit/orbit.env.before-d8d3eb4`.
- Phone app host for "Sign in with Orbit" (`docs/apps.md#sign-in-from-a-phone-behind-a-login-gateway`): the code is live since
  e1622cbf (2026-12-06), but `ORBIT_PUBLIC_APP_URL` is NOT set, so nothing changed. To turn it on, the owner first (1) adds the
  GitHub App callback URL `https://orbit-app.easytomanage.com/api/v1/integrations/github/user/callback` (else iPhone GitHub
  connect breaks) and (2) sets the Cloudflare Access app's Auth URL to `https://orbit-app.easytomanage.com/oauth/authorize`;
  then `sudo bash /root/ops/app-host/enable.sh --owner-steps-done`; then (3) the owner tests "Sign in with Orbit" on the
  iPhone. Undo: `sudo bash /root/ops/app-host/disable.sh` (restores `/etc/orbit/orbit.env.before-app-host`).
- Binary extracted from the image built locally on this VM from that commit
  (`orbit:46101ff`); fork commits have no published upstream image.
- Image ID: sha256:04fdcbaf8b6389fb4b64eb62b4b5c16e8d5a95cad90e8347d4bc2f95dcdfd5aa
- Database pool: `ORBIT_DATABASE_MAX_CONNECTIONS` is not set (since 78f8c7d): SQLite keeps its default of 5, the same pool
  as before. Raise it only for Postgres (default 20 there).
- Team agent sidecar code (`/opt/orbit-agent`): commit 46101ff (what's new 2026-11-25: iPhone Appearance fonts, text size and
  per app colors, iPhone link cards and task keys, tap help on touch screens; aboutOrbit: iPhone link cards, Appearance, tap
  help, view_id; before: sandbox_shell `hosts`, egress card answers; what's new 2026-11-23: more token and MCP tools, the Manage
  level (permanent task delete needs Manage, merged into that line), the internet access card fix and Allow all, the MCP tool filter and Turn all on/off;
  aboutOrbit: token tools and Manage, agent tools filter and all on/off; 2026-11-22: project icons; 2026-11-21: phone dialogs as bottom sheets,
  info tip fix; 2026-11-19: external agents with Push URL,
  support email, code mode with the agent sandbox built and off plus routine edits in chat, report and block with agent
  @handles and the /terms and /privacy pages; aboutOrbit: update_routine, the legal pages, report and block, @handles).
- iPhone push (APNs, `docs/operations.md` "iPhone push"): on since November 15, 2026, 12:07 UTC (set by Ops, outside a
  deploy): `ORBIT_APNS_KEY_FILE`, `ORBIT_APNS_KEY_ID`, `ORBIT_APNS_TEAM_ID`, `ORBIT_APNS_TOPIC` and `ORBIT_APNS_SANDBOX`
  are in `/etc/orbit/orbit.env`; the journal shows `iPhone push (APNs) is on` (topic `com.easytomanage.orbit`, sandbox
  false) at each start. A successful send writes no log line; a failed one writes `iPhone push not sent`.
- LibreOffice (Calc, Writer, Impress 24.2, `--no-install-recommends`) is installed for Office previews
  (`docs/file-previews.md`); ffmpeg makes the chat video copies.
- Desktop app downloads: https://orbit.easytomanage.com/downloads/desktop/ (installer, zip, `latest.json` for the app's update
  check; behind the exe.dev login like the rest). nginx `location /downloads/desktop/` in
  `/etc/nginx/conf.d/orbit.conf` serves `/srv/orbit-downloads/desktop/` (outside the deploy, so deploys keep it; the
  conf before this block is `/tmp/orbit.conf.before-downloads` until reboot). Publish a new version: push a tag
  `desktop-v<version>` (the version in `apps/desktop/Cargo.toml`), wait for the Desktop workflow, then
  `deploy/desktop-downloads.sh [<run id>]` as root (checks the sha256 values, removes older Orbit-* files).
- Donna's media sandbox: `deploy/donna-sandbox/setup.sh` (socket `/run/orbit-donna/sandbox.sock`, user
  `donna-sandbox`, `orbit-donna.slice`, `/var/lib/orbit-donna`, drop-in `orbit-agent.service.d/orbit-donna.conf`).
- OIDC gateway: `orbit-oidc-gateway.service`, nginx on `127.0.0.1:8400`, config in `/etc/orbit-oidc-gateway/`
  (see `docs/apps.md`). `cloudflared` is NOT installed.
- Executable: /usr/local/bin/orbit; unprivileged system user: orbit.
- Config: /etc/orbit/orbit.env (production mode); registration remains closed in instance settings.
- Environment-only startup: /etc/systemd/system/orbit.service.d/environment.conf.
- Legacy TOML is retained at /etc/orbit/orbit.toml for the old binary and rollback only.
- SQLite, attachments, encryption key: /var/lib/orbit/ (mode 700).
- Local backups: /var/backups/orbit/ (mode 700).
- systemd: orbit.service, orbit-agent.service and nginx.service, enabled at boot.
- nginx listens on 8000; Orbit listens only on loopback port 8080; the team agent
  sidecar listens only on loopback port 8790 (see "Team agent sidecar").
- exe.dev terminates TLS and authenticates private web access; nginx forwards its HTTPS transport header. Orbit trusts only loopback.
- nginx access logging is disabled for this app to avoid logging invitation/setup tokens.

## Custom-domain configuration

Orbit's `/etc/orbit/orbit.env` sets `ORBIT_PUBLIC_ORIGIN` to
`https://orbit.wellrox.com` (no trailing slash). This controls the browser
origin policy as well as generated application links. Changing DNS alone does
not update it: a mismatched origin makes sign-in fail with
`The request origin is not allowed.`

nginx's `/etc/nginx/conf.d/orbit.conf` names both the custom domain and the
exe.dev hostname `wellrox-orbit.exe.xyz`. After changing the domain, validate the application config
and nginx config, restart `orbit.service`, and reload `nginx.service`.
Keep production origin checks and the existing trusted-proxy policy enabled.
The original pre-domain application config is saved locally at
`/etc/orbit/orbit.toml.before-custom-domain`.

For CLI commands, load the same environment as the service:

```sh
sudo -u orbit bash
set -a
source /etc/orbit/orbit.env
set +a
orbit config check
```

Verified through the local nginx proxy with the HTTPS forwarding header:
readiness is healthy; a login POST with the custom origin reaches request-body
validation (400 for an empty body), while an unrelated origin still receives
403 `origin_forbidden`. Both services are active. This verifies origin handling,
not a successful authenticated login through the public domain.

### VM rename (October 29, 2026)

The exe.dev VM was renamed from `victor-vs-isolani` to `wellrox-orbit`.
The DNS CNAME for `orbit.wellrox.com` now points to `wellrox-orbit.exe.xyz`,
and nginx `server_name` names the new hostname. The public URL resolves and
redirects to the exe.dev login page.

If `orbit.wellrox.com` does not resolve, this is **not** normal. First check
that its CNAME target is `wellrox-orbit.exe.xyz` (`getent hosts orbit.wellrox.com`).
If the VM is renamed again, update the CNAME, nginx `server_name` and the
`share add` command above.

## First login and team access

The one-time setup link is stored in /home/exedev/orbit-setup-link.txt (mode 600).
Open it to create the root account, then create your workspace and project.
Do not share this setup link with teammates.

Two access layers apply:
1. Grant teammates exe.dev **Web** access (`share add wellrox-orbit team`, or individual emails). Do not grant Root access just to use Orbit.
2. Invite them to your Orbit workspace; share Orbit's invitation links directly.

SMTP is optional, configured in Admin → Settings → Email. Without SMTP,
share invitation links manually. Registration remains closed.

## Team agent sidecar

The team agent (`@Orbit Agent` in chat until an installation admin renames it in Agentic → Admin)
is a Node sidecar from
`apps/agent` (design: `.ai/agent-design.md`, operations: `docs/agent.md`).

- Service: `orbit-agent.service`, user `orbit-agent` (no access to `/var/lib/orbit`),
  `Restart=always`, started after `orbit.service`. Unit from `deploy/orbit-agent.service`;
  the drop-in `/etc/systemd/system/orbit-agent.service.d/node.conf` points `ExecStart` at
  `/opt/orbit-node/bin/node` (Node 24.11, a copy; the distro has no Node 22.19+) and sets
  the data directory mode to 0700.
- Code: `/opt/orbit-agent` (copy of `apps/agent` with `npm ci --omit=dev`), owned by root.
- Data: `/var/lib/orbit-agent/pi.sqlite` (Pi Durable transcripts and runs, no tokens).
  Orbit's backups do not include it; back it up together with Orbit's data.
- Orbit settings in `/etc/orbit/orbit.env`: `ORBIT_AGENT_URL=http://127.0.0.1:8790` and
  `ORBIT_AGENT_SECRET` (64 hex characters). Without `ORBIT_AGENT_URL` the feature is off.
- Sidecar settings in `/etc/orbit/agent.env` (root, mode 600): `ORBIT_URL=http://127.0.0.1:8000`
  (through local nginx), `ORBIT_PUBLIC_URL=https://orbit.wellrox.com`,
  `ORBIT_FORWARDED_PROTO=https`, and the same `ORBIT_AGENT_SECRET`. Defaults are kept for
  `AGENT_PORT` (8790), `AGENT_MODEL`, `AGENT_MAX_RUNS_PER_USER`, `AGENT_MAX_TOOL_CALLS` and
  `AGENT_MEMORY_TOKENS` (3000; the memory read at the start of each run, `0` turns it off).
  `AGENT_COMPACT_TOKENS`, `AGENT_COMPACT_MODEL` and `AGENT_COMPACT_THINKING` keep their defaults (a conversation is
  summarized at about 250k tokens, by `gpt-6-luna` with thinking `high`).
  `AGENT_MOCK` is not set.
- To change the secret: write a new value (`openssl rand -hex 32`) into both files, then
  restart `orbit` and `orbit-agent`.
- Each user connects their own ChatGPT account in Agentic → You (device code).
  Their tokens are sealed with the app key in Orbit's database (`agent_credentials`).
- Agent memory (team memory per workspace, private memory per person) is in Orbit's
  database (`agent_memory_*` tables, migration 63), so Orbit's backups include it. People
  see and delete entries in Agentic → You.
- Agent tools (remote MCP servers and HTTP APIs) are set up by workspace owners and admins in
  Agentic → Workspace (`agent_integrations`, migration 65). Orbit keeps each tool's
  credential sealed with the app key and makes every external call itself (HTTPS, public
  addresses only); writes need the driver's "yes" in the thread. None is set up yet.
  `ORBIT_AGENT_INTEGRATION_TEST_HOSTS` is for local tests only and must stay unset here.

```sh
sudo systemctl status orbit-agent
sudo journalctl -u orbit-agent -n 100 --no-pager
curl -fsS http://127.0.0.1:8790/health           # {"ok":true,"mock":false}
sudo systemctl restart orbit-agent                # safe at any time; Pi resumes runs
sudo systemctl stop orbit-agent                   # mentions stay queued in Orbit
sudo systemctl disable --now orbit-agent          # keep it off after reboot
```

To update the sidecar code: stop `orbit-agent`, keep the old copy
(`/opt/orbit-agent.before-<sha>`) and a copy of its data
(`tar -C /var/lib -czf /var/backups/orbit-agent/orbit-agent-before-<sha>.tgz orbit-agent`),
copy `apps/agent` (`package.json`, `package-lock.json`, `tsconfig.json`, `src`) to a new
directory, run `npm ci --omit=dev` there, move it to `/opt/orbit-agent`, and start
`orbit-agent` after `orbit`.

To turn the feature off completely: `systemctl disable --now orbit-agent`, remove the two
`ORBIT_AGENT_*` lines from `/etc/orbit/orbit.env`, and restart `orbit`.

## Health and logs

```sh
sudo systemctl status orbit orbit-agent nginx
sudo journalctl -u orbit -n 100 --no-pager
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

## Backups

An initial empty-instance snapshot was created and verified. This is not a
backup of future team work. Enable daily automatic backups in Admin → Storage.
For disaster recovery, configure an off-host S3-compatible bucket there.
Local snapshots on this VM do not protect against VM loss.

Keep /var/lib/orbit/app.key with secure off-host backups: it is needed to
decrypt saved secrets. `ORBIT_APP_KEY_FILE` points to that existing key; do not
generate a replacement during upgrades. A local mode-600 copy is
/var/backups/orbit/app.key.

Manual CLI backup (the CLI requires the live app stopped):

```sh
sudo systemctl stop orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; orbit backup create'
sudo systemctl start orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; orbit backup list'
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; orbit backup verify <id>'
```

If creating a backup fails, still start Orbit again after investigating.
Before upgrades, create and verify a backup and retain the current binary.
Never run two Orbit processes against the same SQLite database. Restore only
with Orbit stopped; see docs/operations.md and .ai/DEVELOPMENT.md.

## Expired setup link

While setup is incomplete:

```sh
sudo systemctl stop orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; orbit setup-token rotate' > /home/exedev/orbit-setup-link.txt
chmod 600 /home/exedev/orbit-setup-link.txt
sudo systemctl start orbit
```

## Deploy steps

**Default: the fixed script** (`deploy/fast-deploy.sh`, installed as `/root/ops/deploy/fast-deploy.sh` with
`fast-deploy-lib.sh` and `fast-deploy-secrets.py`; copy all three again after a change). It deploys `main` HEAD in about
6-8 minutes. The full Postgres tests and the e2e stay in the feature sessions before the merge.

```sh
sudo /root/ops/deploy/fast-deploy.sh --dry-run          # steps 1-5 only; production untouched (~3.5 min)
sudo /root/ops/deploy/fast-deploy.sh                    # the deploy; add --allow-migrations when main has new ones
sudo /root/ops/deploy/fast-deploy.sh --no-push          # the same, without the git push
sudo /root/ops/deploy/fast-deploy.sh --rollback <old7>  # back to /usr/local/bin/orbit-<old7> (+ rollback SQL, sidecar)
bash deploy/fast-deploy-test.sh                         # unit tests of the change and migration detection
```

1. Preconditions: `main` checked out, no tracked changes, `main` = HEAD, ≥ 8 GB free, `orbit-deploy begin` (the whole
   script is one `orbit-deploy run` step, which renews the lease). Diff against the running revision
   (`/orbit-build.json`): areas, Go packages, new migrations. It refuses new migrations without `--allow-migrations`, an
   edited migration always, and a new migration without `scripts/rollback/<migration>.sqlite.sql`.
2. Checks (in parallel with 3, in `orbit-builds.slice` without the `orbit-build` flock): `go build ./server/...`;
   `go vet` + `go test` (SQLite) only for the changed Go packages and their direct importers (all on go.mod/go.sum; only
   the changed ones above 40); gofmt of the changed files; web/mobile `tsc` and `apps/agent` typecheck + tests only when
   those changed.
3. `orbit-deploy image <id> main`, label = full commit, `deploy/smoke.sh`, `/orbit` copied out; a new sidecar dir
   `/opt/orbit-agent.new-<sha>` (`npm ci --omit=dev`) only when `apps/agent` src or package files differ from
   `/opt/orbit-agent`.
4. Online copy of the database (quick_check).
5. Dry run on that copy in `unshare -n` with the new binary: `config check`, `migrate run` (count must equal the new
   migrations, time), schema unchanged with 0; with migrations the rollback files run newest first and the schema must
   equal the source again.
6. Switch: keep `/usr/local/bin/orbit-<old>`; stop; snapshot with the old binary + verify; plain copy
   `/var/backups/orbit/pre-migration/orbit-before-<sha>.sqlite`; `backup-rehearsal.sh` only with migrations; sidecar swap
   (old dir `/opt/orbit-agent.before-<sha>`); install; migrate; start; readiness; sandbox proxy copy; `vm-health.conf`.
7. Smoke: web host and app host `/health/ready`, revision = main, schema = the repo's migrations, 0 `"level":"ERROR"`
   journal lines, sidecar `/health`, no new `jean-bridge` failures, OIDC discovery on the app host (issuer), orbit-hooks
   `/.well-known/oauth-authorization-server` 200 (orbit-hooks OIDC discovery is a 404 of the gateway allow list by
   design), `/api/v1/push/badge` 401 (app host and local), services active, 0 restarts. On a failure with no migration
   run: **automatic rollback** (binary, proxy copy, sidecar dir, vm-health.conf). With migrations: it stops and prints
   `--rollback <old7>`. `--browser-smoke <script>` runs a signed-in check script after this (no automatic rollback).
8. Record on top of "Verification performed" (with the rollback lines), commit, secret scan of the outgoing diff (real
   secret values + gitleaks), `git push origin main` (not with `--no-push`), lock released.

Exit codes: 0 ok; 10 failed before any production change (lock released); 20 failed after the switch began (lock kept:
check production, then `orbit-deploy end <id>`); 30 live and verified, the record or push failed. Logs:
`/root/ops/deploy/runs/<time>-<sha>/` (`deploy.log`, `checks-*.log`, `image.log`, `record.md`).

The manual steps below stay for deploys the script does not cover (env changes, unusual migrations, host changes).

Only one deploy can run on this VM. `orbit-deploy` (`scripts/deploy-guard.sh`, setup in `deploy/README.md`) holds the
lock from the merge to `main` through the verified switch. It is separate from the `orbit-build` lock. Run every step
below through `orbit-deploy run`. A step that runs outside it is not protected.

```sh
orbit-deploy status                               # first, see if a deploy is running
orbit-deploy begin '<sha>: <what is deployed>'    # prints <id>; exit 75 if a deploy is running
orbit-deploy disk                                 # before the merge; exit 73 below 3 GiB free

# A rehearsal build before the merge is also part of the deploy: begin before it, and build with
# `orbit-deploy image <id> <branch sha>`. A fast-forward merge then reuses that image.
orbit-deploy run <id> -- git -C /home/exedev/orbit merge <branch>
orbit-deploy image <id> main                      # skips the build if a clean image of this exact commit exists
orbit-deploy run <id> -- deploy/smoke.sh orbit:<sha>
orbit-deploy run <id> -- sudo systemctl stop orbit-agent orbit
orbit-deploy run <id> -- sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; orbit backup create'
# Also through `run`: backup verify, migration rehearsal on a copy, copy of the sidecar data and code,
# keep the old executable as /usr/local/bin/orbit-<old sha>, install the new one as orbit and orbit-<sha>.
orbit-deploy run <id> -- sudo systemctl start orbit
orbit-deploy run <id> -- sudo systemctl start orbit-agent
orbit-deploy run <id> -- curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready

orbit-deploy end <id>                             # only after all the checks pass
```

- `orbit-deploy image` builds from a clean `git archive` of the commit and labels the image. It reuses `orbit:<sha>`
  only if that label has the same full commit. A real merge commit has another sha, so it builds. An image with no
  label (all images from before this change, or a manual build) is built again. **Always run the smoke test.**
- Every shell needs the `<id>`. Do not lose it. `orbit-deploy status` shows it.
- If a deploy fails, keep the lock while you repair or roll back. Run `end` after production is verified.
- The lock stays through a pause of up to 2 hours with no running step. A step of any length keeps it. To extend a
  pause, run `orbit-deploy run <id> -- true`. After the 2 hours, or after a holder crash or reboot, the lock is free and
  `run` and `build` refuse with exit 75.
- If `begin` or `status` says "the previous deploy did not end", production can be half switched. Check the services,
  the revision and the schema before you continue.
- Do not delete the lock file. To release the lock of a dead session, read the `<id>` from `status`, check production,
  and run `orbit-deploy end <id>`.
- **What's new for Donna:** before the build (with the merge), add an entry on top of `apps/agent/src/whats-new.md`
  (`## <deploy date>`, then 1-4 short lines about what people can see or do; one entry per date, so add lines to
  today's entry if it exists; keep the 8 newest) and commit it to `main`. A deploy with nothing new for people adds no
  entry. The file is in `apps/agent`, so a deploy that changes it also copies the sidecar code to `/opt/orbit-agent`
  and restarts `orbit-agent`. Donna takes the revision from `/orbit-build.json` herself. Name the entry in the
  upgrade section below.
- Put each new upgrade section first under "Verification performed", with its rollback command. Cleanup reads the
  first `install -m 755 /usr/local/bin/orbit-<sha> /usr/local/bin/orbit` line in this file as the rollback copy.

Cleanup of old binaries and images, after a verified deploy:

```sh
sudo orbit-deploy cleanup           # shows the list, removes nothing
sudo orbit-deploy cleanup --apply   # removes the list; refused during a deploy
```

Cleanup keeps the installed binary, the running process's binary, the rollback copy and the 3 newest other copies, and
the images with these names. After cleanup, the rollback commands of older upgrades below can name a binary that is gone.
It does not touch backups, `/opt/orbit-agent.before-*` or `/var/backups/orbit-agent`.

## Verification performed

### January 1, 2027 iPhone build 38 (scheduled): caller ringback + reconnect beeps, Mail/Account settings reorganized, one Google sign-in, GitHub connect card, code workspace status (TestFlight internal; server unchanged; no passkeys, no Siri)

Built from `main` at `e3e3d8668` (= production `9452a79` + records + the ORBIT_SIRI compile fix) plus the build-only
commit `c08e28baf` (no `associatedDomains`, `ORBIT_SIRI=off` in eas.json; not on main). Scheduled build (first January
slot, allowance 1, 84 iPhone files changed since build 36). EAS build `54eefc88-b619-4b04-a587-afaf5e7ef826` (build
number 38, ~6 min), submission `9aaf7281-b6b5-4b8d-914d-f958218255b2` (queue ~1 min), ASC build
`a97e7d61-3adf-43c6-ade3-8c2631e9f22c` VALID ~10 min after upload, internal state IN_BETA_TESTING; What to Test set.
Plain `--non-interactive --no-wait` (no prompt). Throwaway profiles (2027-01-01): App ID com.easytomanage.orbit has only
push + app group (no Associated Domains, SiriKit, Communication Notifications); App IDs `.intents` and
`.notification-service` do not exist. So passkeys (hidden without `associatedDomains`) and Siri are out. New on main
`e3e3d8668`: with ORBIT_SIRI=off the plugin writes `orbit.siri: false` into Podfile.properties.json and the OrbitCall
podspec leaves out the `ORBIT_SIRI` Swift condition and Intents, so OrbitSiri.swift is a stub (build 37 failed there).
Checks: prebuild off/on (entitlements = profile, no extensions when off), `pod ipc spec` off/on, Swift parse both ways
(swift:6.1), mobile `tsc` clean, `bun test src` 551 pass / 0 fail, iOS bundle export OK. EAS usage after: 1 of 15 iOS.

Changes since build 36 (`0c1ff9d6`): caller's ringback (14e4019ed), reconnect cue (27ee91415), UX audit decisions and
phone layout (0ed1798de, 36adc6e4c), budget limit quiet (896696434), asked agent answers itself (a2b3a7d99), Google
connectors + one grant (f4d784be2, 481e115e8, cf99e1579), read data on by default (7df31ea8a), GitHub personal connect
(952d844c1), external agent powers (9b01f83cf), code workspace status (52daa32e6, dark), huddle voice (e4028ad49,
39cbdd598, dark). Device tests open: ringback, reconnect beeps; still open from builds 31-36. Scripts:
`/root/ops/iphone-build38/`.

### December 31, 2026 fast deploy: 9452a79, Merge branch 'project-vms': Project VMs (code workspaces on exe.dev), dark until the exe.dev key (1 migration(s): 20261231175108_code_workspaces)

`deploy/fast-deploy.sh`, deploy id `20261231T183454Z-3212869`, log `/root/ops/deploy/runs/20261231T183454Z-9452a79/deploy.log`. `main` 4bf2992 → 9452a79 (54 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 9 changed (the 50 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:9452a79` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 51 ms (expected 1), schema now 20261231175108|215
Switch: snapshot `01a2cd66-8724-7f3d-9d25-51072458c3a5` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-9452a79.sqlite`; schema 20261230075200|214 → 20261231175108|215; sidecar code swapped (old: `/opt/orbit-agent.before-9452a79`); down **37s**.
Smoke: web host ready, app host ready, revision = main, schema 20261231175108|215, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 209s; 3 image+smoke+sidecar dir 281s; 2+3 wall time (parallel) 281s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 40s; 7 smoke 6s; total 329s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 4bf2992
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261231175108_code_workspaces.sqlite.sql newest first; install the 4bf2992 binary and its proxy copy; /opt/orbit-agent.before-9452a79 back; start; vm-health.conf.before-9452a79 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-4bf2992 /usr/local/bin/orbit
# Only for a data problem (work after 18:39 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-9452a79.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 30, 2026 fast deploy: 4bf2992, Merge branch 'iphone-siri-messaging': Siri messaging and calls, message notifications with the sender (step 1 toward CarPlay) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261230T092825Z-2935675`, log `/root/ops/deploy/runs/20261230T092825Z-4bf2992/deploy.log`. `main` 2c37456 → 4bf2992 (33 files; areas: docs mobile server).
Checks: go build; go vet + go test (SQLite) on 3 changed + 2 direct dependents; web tsc 0, mobile tsc 1, agent tests 0. Image `orbit:4bf2992` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 49 ms (expected 0), schema now 20261230075200|214
Switch: snapshot `01a2c64a-a55e-708b-9ed6-073d10a23513` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-4bf2992.sqlite`; schema 20261230075200|214 → 20261230075200|214; sidecar code unchanged; down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261230075200|214, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 41s; 3 image+smoke+sidecar dir 201s; 2+3 wall time (parallel) 201s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 23s; 7 smoke 6s; total 234s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 2c37456
# = stop orbit-agent orbit; install the 2c37456 binary and its proxy copy; start; vm-health.conf.before-4bf2992 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-2c37456 /usr/local/bin/orbit
# Only for a data problem (work after 09:31 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-4bf2992.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 30, 2026 fast deploy: 2c37456, Merge branch 'quiet-runs-no-message': a routine run with nothing to report leaves no message, push or unread count (no migration)

`deploy/fast-deploy.sh`, deploy id `20261230T091412Z-2927020`, log `/root/ops/deploy/runs/20261230T091412Z-2c37456/deploy.log`. `main` a6fa3b1 → 2c37456 (10 files; areas: agent docs server).
Checks: go build; go vet + go test (SQLite) on 2 changed + 13 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:2c37456` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 68 ms (expected 0), schema now 20261230075200|214
Switch: snapshot `01a2c63f-111c-7691-b856-49b0ded8b1b9` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-2c37456.sqlite`; schema 20261230075200|214 → 20261230075200|214; sidecar code swapped (old: `/opt/orbit-agent.before-2c37456`); down **38s**.
Smoke: web host ready, app host ready, revision = main, schema 20261230075200|214, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 213s; 3 image+smoke+sidecar dir 295s; 2+3 wall time (parallel) 295s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 41s; 7 smoke 7s; total 347s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback a6fa3b1
# = stop orbit-agent orbit; install the a6fa3b1 binary and its proxy copy; /opt/orbit-agent.before-2c37456 back; start; vm-health.conf.before-2c37456 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-a6fa3b1 /usr/local/bin/orbit
# Only for a data problem (work after 09:19 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-2c37456.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 30, 2026 fast deploy: a6fa3b1, Merge branch 'huddle-reconnect-sound': reconnect cue (soft beeps, "Reconnecting…" / "Rachel is reconnecting…", chirp at recovery, Call dropped + Rejoin) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261230T090134Z-2920089`, log `/root/ops/deploy/runs/20261230T090134Z-a6fa3b1/deploy.log`. `main` f6d2c0d → a6fa3b1 (18 files; areas: docs mobile ops packages web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:a6fa3b1` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 54 ms (expected 0), schema now 20261230075200|214
Switch: snapshot `01a2c638-b78e-7969-a587-f49a2357b56f` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-a6fa3b1.sqlite`; schema 20261230075200|214 → 20261230075200|214; sidecar code unchanged; down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261230075200|214, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 65s; 3 image+smoke+sidecar dir 639s; 2+3 wall time (parallel) 639s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 22s; 7 smoke 6s; total 669s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback f6d2c0d
# = stop orbit-agent orbit; install the f6d2c0d binary and its proxy copy; start; vm-health.conf.before-a6fa3b1 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-f6d2c0d /usr/local/bin/orbit
# Only for a data problem (work after 09:12 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-a6fa3b1.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 30, 2026 fast deploy: f6d2c0d, Merge branch 'huddle-donna-live': the team agent is the voice in huddles; private tips per person (1 migration(s): 20261230075200_huddle_voice_tips)

`deploy/fast-deploy.sh`, deploy id `20261230T082218Z-2904351`, log `/root/ops/deploy/runs/20261230T082219Z-f6d2c0d/deploy.log`. `main` fc2dc4d → f6d2c0d (32 files; areas: docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 4 changed + 5 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:f6d2c0d` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 124 ms (expected 1), schema now 20261230075200|214
Switch: snapshot `01a2c60e-f854-7058-a817-14d2bbe08bd0` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-f6d2c0d.sqlite`; schema 20261230052446|213 → 20261230075200|214; sidecar code unchanged; down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261230075200|214, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 85s; 3 image+smoke+sidecar dir 256s; 2+3 wall time (parallel) 256s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 25s; 7 smoke 6s; total 291s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback fc2dc4d
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261230075200_huddle_voice_tips.sqlite.sql newest first; install the fc2dc4d binary and its proxy copy; start; vm-health.conf.before-f6d2c0d back. The binary line alone:
install -m 755 /usr/local/bin/orbit-fc2dc4d /usr/local/bin/orbit
# Only for a data problem (work after 08:26 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-f6d2c0d.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 30, 2026 fast deploy: fc2dc4d, Merge branch 'huddle-donna-live': Donna listens in huddles (live transcript, speaks when asked or useful, talks back, read-only, cost cap) (1 migration(s): 20261230052446_huddle_voice)

`deploy/fast-deploy.sh`, deploy id `20261230T074007Z-2887113`, log `/root/ops/deploy/runs/20261230T074007Z-fc2dc4d/deploy.log`. `main` 929ef62 → fc2dc4d (65 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 7 changed (the 61 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:fc2dc4d` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 98 ms (expected 1), schema now 20261230052446|213
Switch: snapshot `01a2c5e8-e7dc-75e4-b595-4bb4b0d79e21` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-fc2dc4d.sqlite`; schema 20261229142540|212 → 20261230052446|213; sidecar code swapped (old: `/opt/orbit-agent.before-fc2dc4d`); down **40s**.
Smoke: web host ready, app host ready, revision = main, schema 20261230052446|213, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 5s; 2 checks 212s; 3 image+smoke+sidecar dir 291s; 2+3 wall time (parallel) 291s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 42s; 7 smoke 5s; total 345s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 929ef62
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261230052446_huddle_voice.sqlite.sql newest first; install the 929ef62 binary and its proxy copy; /opt/orbit-agent.before-fc2dc4d back; start; vm-health.conf.before-fc2dc4d back. The binary line alone:
install -m 755 /usr/local/bin/orbit-929ef62 /usr/local/bin/orbit
# Only for a data problem (work after 07:45 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-fc2dc4d.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 30, 2026 fast deploy: 929ef62, Merge branch 'external-agent-powers': external agents get mail, browser and routines powers (card scopes, off by default; the person's approval cards) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261230T011637Z-2797718`, log `/root/ops/deploy/runs/20261230T011637Z-929ef62/deploy.log`. `main` fac673d → 929ef62 (30 files; areas: agent docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 6 changed + 9 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:929ef62` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 47 ms (expected 0), schema now 20261229142540|212
Switch: snapshot `01a2c48a-22d1-74a6-b83c-b67afb6d7fcf` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-929ef62.sqlite`; schema 20261229142540|212 → 20261229142540|212; sidecar code swapped (old: `/opt/orbit-agent.before-929ef62`); down **38s**.
Smoke: web host ready, app host ready, revision = main, schema 20261229142540|212, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 214s; 3 image+smoke+sidecar dir 316s; 2+3 wall time (parallel) 316s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 41s; 7 smoke 5s; total 365s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback fac673d
# = stop orbit-agent orbit; install the fac673d binary and its proxy copy; /opt/orbit-agent.before-929ef62 back; start; vm-health.conf.before-929ef62 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-fac673d /usr/local/bin/orbit
# Only for a data problem (work after 01:21 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-929ef62.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 30, 2026 fast deploy: fac673d, docs: record fast deploy fa6fb38 (production fa6fb38) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261230T005706Z-2786232`, log `/root/ops/deploy/runs/20261230T005706Z-fac673d/deploy.log`. `main` fa6fb38 → fac673d (24 files; areas: agent docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 2 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:fac673d` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 57 ms (expected 0), schema now 20261229142540|212
Switch: snapshot `01a2c477-9445-7780-8f47-3a43f20fd19f` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-fac673d.sqlite`; schema 20261229142540|212 → 20261229142540|212; sidecar code swapped (old: `/opt/orbit-agent.before-fac673d`); down **36s**.
Smoke: web host ready, app host ready, revision = main, schema 20261229142540|212, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 214s; 3 image+smoke+sidecar dir 268s; 2+3 wall time (parallel) 268s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 39s; 7 smoke 5s; total 318s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback fa6fb38
# = stop orbit-agent orbit; install the fa6fb38 binary and its proxy copy; /opt/orbit-agent.before-fac673d back; start; vm-health.conf.before-fac673d back. The binary line alone:
install -m 755 /usr/local/bin/orbit-fa6fb38 /usr/local/bin/orbit
# Only for a data problem (work after 01:01 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-fac673d.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 30, 2026 fast deploy: fa6fb38, Merge branch 'sonnet56-codex-login': MCP clients stay signed in (refresh reuse grace, 1 h access, 90 d sliding refresh); Sonnet 5.6 checks (no migration)

`deploy/fast-deploy.sh`, deploy id `20261230T004952Z-2777811`, log `/root/ops/deploy/runs/20261230T004952Z-fa6fb38/deploy.log`. `main` 387e60d → fa6fb38 (12 files; areas: agent docs packages server).
Checks: go build; go vet + go test (SQLite) on 2 changed + 6 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:fa6fb38` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 57 ms (expected 0), schema now 20261229142540|212
Switch: snapshot `01a2c472-9d47-73a0-bd23-21b902924f28` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-fa6fb38.sqlite`; schema 20261229142540|212 → 20261229142540|212; sidecar code unchanged; down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261229142540|212, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 5s; 2 checks 235s; 3 image+smoke+sidecar dir 376s; 2+3 wall time (parallel) 376s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 6s; total 412s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 387e60d
# = stop orbit-agent orbit; install the 387e60d binary and its proxy copy; start; vm-health.conf.before-fa6fb38 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-387e60d /usr/local/bin/orbit
# Only for a data problem (work after 00:56 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-fa6fb38.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 29, 2026 fast deploy: 387e60d, Merge branch 'huddle-ringback': the caller's side of a ring (Calling…/Ringing…, ringback tone, Cancel call, declined/no answer) (1 migration(s): 20261229142540_huddle_ring_seen)

`deploy/fast-deploy.sh`, deploy id `20261229T144840Z-2651599`, log `/root/ops/deploy/runs/20261229T144840Z-387e60d/deploy.log`. `main` b95713c → 387e60d (40 files; areas: desktop docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 5 changed + 5 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:387e60d` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 74 ms (expected 1), schema now 20261229142540|212
Switch: snapshot `01a2c24a-825a-7027-8cb0-c2226856df28` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-387e60d.sqlite`; schema 20261229092903|211 → 20261229142540|212; sidecar code unchanged; down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261229142540|212, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 5s; 2 checks 89s; 3 image+smoke+sidecar dir 265s; 2+3 wall time (parallel) 265s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 24s; 7 smoke 6s; total 302s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback b95713c
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261229142540_huddle_ring_seen.sqlite.sql newest first; install the b95713c binary and its proxy copy; start; vm-health.conf.before-387e60d back. The binary line alone:
install -m 755 /usr/local/bin/orbit-b95713c /usr/local/bin/orbit
# Only for a data problem (work after 14:53 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-387e60d.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 29, 2026 fast deploy: b95713c, Merge branch 'google-connect-polish': one Google sign-in for all Google connectors, the connector dialog fits, Google test-mode note, capture a new secret from Google's side panel (no migration)

`deploy/fast-deploy.sh`, deploy id `20261229T122009Z-2608875`, log `/root/ops/deploy/runs/20261229T122009Z-b95713c/deploy.log`. `main` 67dcd13 → b95713c (18 files; areas: desktop docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 5 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:b95713c` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 60 ms (expected 0), schema now 20261229092903|211
Switch: snapshot `01a2c1c2-5e34-7b95-b9c4-3cd09ab03ae2` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-b95713c.sqlite`; schema 20261229092903|211 → 20261229092903|211; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261229092903|211, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 112s; 3 image+smoke+sidecar dir 256s; 2+3 wall time (parallel) 256s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 20s; 7 smoke 6s; total 287s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 67dcd13
# = stop orbit-agent orbit; install the 67dcd13 binary and its proxy copy; start; vm-health.conf.before-b95713c back. The binary line alone:
install -m 755 /usr/local/bin/orbit-67dcd13 /usr/local/bin/orbit
# Only for a data problem (work after 12:24 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-b95713c.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 29, 2026 fast deploy: 67dcd13, Merge branch 'agent-sets-up-oauth-app': Donna sets up the Google OAuth app in the driver's browser; the browser, not the model, reads the client secret (no migration)

`deploy/fast-deploy.sh`, deploy id `20261229T113131Z-2591248`, log `/root/ops/deploy/runs/20261229T113131Z-67dcd13/deploy.log`. `main` 72305d8 → 67dcd13 (23 files; areas: agent desktop docs server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 4 direct dependents; web tsc 1, mobile tsc 0, agent tests 1. Image `orbit:67dcd13` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 45 ms (expected 0), schema now 20261229092903|211
Switch: snapshot `01a2c195-ed34-7829-b576-72cd7828488e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-67dcd13.sqlite`; schema 20261229092903|211 → 20261229092903|211; sidecar code swapped (old: `/opt/orbit-agent.before-67dcd13`); down **37s**.
Smoke: web host ready, app host ready, revision = main, schema 20261229092903|211, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 212s; 3 image+smoke+sidecar dir 261s; 2+3 wall time (parallel) 261s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 39s; 7 smoke 6s; total 311s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 72305d8
# = stop orbit-agent orbit; install the 72305d8 binary and its proxy copy; /opt/orbit-agent.before-67dcd13 back; start; vm-health.conf.before-67dcd13 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-72305d8 /usr/local/bin/orbit
# Only for a data problem (work after 11:35 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-67dcd13.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 29, 2026 fast deploy: 72305d8, Merge branch 'donna-chat-crash': a read-only connector's Connect card no longer crashes the Chat page; one bad message shows one line (no migration)

`deploy/fast-deploy.sh`, deploy id `20261229T105149Z-2566688`, log `/root/ops/deploy/runs/20261229T105149Z-72305d8/deploy.log`. `main` c9228b6 → 72305d8 (10 files; areas: docs mobile packages web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:72305d8` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 60 ms (expected 0), schema now 20261229092903|211
Switch: snapshot `01a2c170-fc30-76ca-9cd2-83efbfbc5f87` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-72305d8.sqlite`; schema 20261229092903|211 → 20261229092903|211; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261229092903|211, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 55s; 3 image+smoke+sidecar dir 226s; 2+3 wall time (parallel) 226s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 21s; 7 smoke 6s; total 254s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback c9228b6
# = stop orbit-agent orbit; install the c9228b6 binary and its proxy copy; start; vm-health.conf.before-72305d8 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-c9228b6 /usr/local/bin/orbit
# Only for a data problem (work after 10:55 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-72305d8.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 29, 2026 fast deploy: c9228b6, Merge branch 'connectors-google-more': Google Search Console and YouTube connectors, GA Admin tools, one Google grant (no migration)

`deploy/fast-deploy.sh`, deploy id `20261229T104449Z-2561682`, log `/root/ops/deploy/runs/20261229T104450Z-c9228b6/deploy.log`. `main` 6639ad1 → c9228b6 (15 files; areas: docs packages server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:c9228b6` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 46 ms (expected 0), schema now 20261229092903|211
Switch: snapshot `01a2c16b-6f68-792b-a1ba-c009184bd736` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-c9228b6.sqlite`; schema 20261229092903|211 → 20261229092903|211; sidecar code unchanged; down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261229092903|211, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 90s; 3 image+smoke+sidecar dir 279s; 2+3 wall time (parallel) 279s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 5s; total 311s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 6639ad1
# = stop orbit-agent orbit; install the 6639ad1 binary and its proxy copy; start; vm-health.conf.before-c9228b6 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-6639ad1 /usr/local/bin/orbit
# Only for a data problem (work after 10:49 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-c9228b6.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 29, 2026 fast deploy: 6639ad1, Merge branch 'browser-network-read-default': agents read sites' data responses by default; an off site asks with a chat card (1 migration(s): 20261229092903_agent_browser_read_data_default)

`deploy/fast-deploy.sh`, deploy id `20261229T094538Z-2542152`, log `/root/ops/deploy/runs/20261229T094538Z-6639ad1/deploy.log`. `main` 6b97caf → 6639ad1 (17 files; areas: agent docs migrations migrations-postgres ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 6 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:6639ad1` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 55 ms (expected 1), schema now 20261229092903|211
Switch: snapshot `01a2c135-3b32-743d-b80a-0bc408dca360` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-6639ad1.sqlite`; schema 20261228141802|210 → 20261229092903|211; sidecar code swapped (old: `/opt/orbit-agent.before-6639ad1`); down **42s**.
Smoke: web host ready, app host ready, revision = main, schema 20261229092903|211, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 5s; 2 checks 212s; 3 image+smoke+sidecar dir 276s; 2+3 wall time (parallel) 276s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 45s; 7 smoke 6s; total 333s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 6b97caf
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261229092903_agent_browser_read_data_default.sqlite.sql newest first; install the 6b97caf binary and its proxy copy; /opt/orbit-agent.before-6639ad1 back; start; vm-health.conf.before-6639ad1 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-6b97caf /usr/local/bin/orbit
# Only for a data problem (work after 09:50 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-6639ad1.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 28, 2026 fast deploy: 6b97caf, Merge branch 'connector-google-analytics': Google Analytics connector with the workspace's registered Google OAuth app (1 migration(s): 20261228141802_agent_oauth_apps)

`deploy/fast-deploy.sh`, deploy id `20261228T144028Z-2345129`, log `/root/ops/deploy/runs/20261228T144028Z-6b97caf/deploy.log`. `main` 4e99e65 → 6b97caf (28 files; areas: docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 6 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:6b97caf` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 46 ms (expected 1), schema now 20261228141802|210
Switch: snapshot `01a2bd1c-4ebe-7886-9e41-4dbad99cb30e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-6b97caf.sqlite`; schema 20261223193740|209 → 20261228141802|210; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261228141802|210, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 72s; 3 image+smoke+sidecar dir 246s; 2+3 wall time (parallel) 246s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 20s; 7 smoke 6s; total 276s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 4e99e65
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261228141802_agent_oauth_apps.sqlite.sql newest first; install the 4e99e65 binary and its proxy copy; start; vm-health.conf.before-6b97caf back. The binary line alone:
install -m 755 /usr/local/bin/orbit-4e99e65 /usr/local/bin/orbit
# Only for a data problem (work after 14:44 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-6b97caf.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 28, 2026 fast deploy: 4e99e65, Merge branch 'mention-answers-itself': the agent a person mentions answers itself; no hand-back of handovers (no migration)

`deploy/fast-deploy.sh`, deploy id `20261228T142113Z-2333562`, log `/root/ops/deploy/runs/20261228T142113Z-4e99e65/deploy.log`. `main` a35051a → 4e99e65 (10 files; areas: agent docs mobile server web).
Checks: go build; go vet + go test (SQLite) on 1 changed + 1 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:4e99e65` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 73 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2bd0a-b252-7e34-b11c-96b0230a8371` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-4e99e65.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code swapped (old: `/opt/orbit-agent.before-4e99e65`); down **32s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 212s; 3 image+smoke+sidecar dir 246s; 2+3 wall time (parallel) 246s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 35s; 7 smoke 6s; total 291s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback a35051a
# = stop orbit-agent orbit; install the a35051a binary and its proxy copy; /opt/orbit-agent.before-4e99e65 back; start; vm-health.conf.before-4e99e65 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-a35051a /usr/local/bin/orbit
# Only for a data problem (work after 14:25 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-4e99e65.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 28, 2026 fast deploy: a35051a, Merge branch 'iphone-passkeys': passkeys in the iPhone app (app host as its own relying party, AASA, native sign-in and Add passkey) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261228T094622Z-2281361`, log `/root/ops/deploy/runs/20261228T094622Z-a35051a/deploy.log`. `main` 8ff6147 → a35051a (19 files; areas: docs js-deps mobile server).
Checks: go build; go vet + go test (SQLite) on 3 changed (the 52 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:a35051a` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 53 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2bc0f-49ca-7b0d-8090-0134b6a4b68c` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-a35051a.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 81s; 3 image+smoke+sidecar dir 262s; 2+3 wall time (parallel) 262s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 21s; 7 smoke 6s; total 292s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 8ff6147
# = stop orbit-agent orbit; install the 8ff6147 binary and its proxy copy; start; vm-health.conf.before-a35051a back. The binary line alone:
install -m 755 /usr/local/bin/orbit-8ff6147 /usr/local/bin/orbit
# Only for a data problem (work after 09:50 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-a35051a.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 28, 2026 fast deploy: 8ff6147, Merge branch 'ux-audit-1228-decisions': UX audit 2026-12-28 decisions (Mail settings tabs, personal settings in Account, names, clock, Activity previews, create buttons, Devices card) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261228T084131Z-2261963`, log `/root/ops/deploy/runs/20261228T084131Z-8ff6147/deploy.log`. `main` ea703b7 → 8ff6147 (83 files; areas: agent docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 7 changed + 21 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:8ff6147` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 65 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2bbd4-ce87-7295-bcce-4291de1a5231` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-8ff6147.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code swapped (old: `/opt/orbit-agent.before-8ff6147`); down **32s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 212s; 3 image+smoke+sidecar dir 320s; 2+3 wall time (parallel) 320s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 34s; 7 smoke 6s; total 364s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback ea703b7
# = stop orbit-agent orbit; install the ea703b7 binary and its proxy copy; /opt/orbit-agent.before-8ff6147 back; start; vm-health.conf.before-8ff6147 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-ea703b7 /usr/local/bin/orbit
# Only for a data problem (work after 08:46 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-8ff6147.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 28, 2026 fast deploy: ea703b7, Merge branch 'budget-limit-quiet': a used model budget pauses scheduled runs quietly, with one notice (no migration)

`deploy/fast-deploy.sh`, deploy id `20261228T080256Z-2243344`, log `/root/ops/deploy/runs/20261228T080256Z-ea703b7/deploy.log`. `main` 900d9db → ea703b7 (20 files; areas: agent docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 3 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:ea703b7` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 56 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2bbb1-6da4-79e0-9854-80d7db37f7ba` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-ea703b7.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code swapped (old: `/opt/orbit-agent.before-ea703b7`); down **33s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 235s; 3 image+smoke+sidecar dir 316s; 2+3 wall time (parallel) 316s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 35s; 7 smoke 6s; total 361s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 900d9db
# = stop orbit-agent orbit; install the 900d9db binary and its proxy copy; /opt/orbit-agent.before-ea703b7 back; start; vm-health.conf.before-ea703b7 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-900d9db /usr/local/bin/orbit
# Only for a data problem (work after 08:08 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-ea703b7.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 28, 2026 fast deploy: 900d9db, Merge branch 'ux-audit-2026-12-28': weekly UX audit fixes (phone rows, Mail title, stale nav paths, Ctrl hints) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261228T073119Z-2226982`, log `/root/ops/deploy/runs/20261228T073119Z-900d9db/deploy.log`. `main` 8e9f3c8 → 900d9db (23 files; areas: docs mobile server web).
Checks: go build; go vet + go test (SQLite) on 5 changed + 7 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:900d9db` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 52 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2bb93-abd6-7397-961a-8108ce48e7ae` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-900d9db.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code unchanged; down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 93s; 3 image+smoke+sidecar dir 262s; 2+3 wall time (parallel) 262s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 24s; 7 smoke 6s; total 297s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 8e9f3c8
# = stop orbit-agent orbit; install the 8e9f3c8 binary and its proxy copy; start; vm-health.conf.before-900d9db back. The binary line alone:
install -m 755 /usr/local/bin/orbit-8e9f3c8 /usr/local/bin/orbit
# Only for a data problem (work after 07:35 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-900d9db.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 31, 2026 failed iPhone build (EAS number 37, last December slot): Swift compile error, nothing in TestFlight

Scheduled build from `main` at `df23087a3` (production `4bf2992`) plus a build-only commit `f404b0dd2` (not on main):
`associatedDomains` out of `app.json` and `ORBIT_SIRI=off` in `eas.json`, because the Apple portal is not ready (throwaway
profile for App ID `JX2A42QPY8`: capabilities App Groups, In-App Purchase, Push only, no Associated Domains; App IDs
`com.easytomanage.orbit.intents` and `.notification-service` do not exist). EAS build
`d38dba49-1f9f-4d37-8e70-1ea330a4c1ad` ERRORED after ~4 min: `XCODE_BUILD_ERROR` in
`modules/orbit-call/ios/OrbitSiri.swift` (`INStartCallIntent(callRecordToCallBack: .unknown)`: the parameter is
`INCallRecord?`). That file compiles also with `ORBIT_SIRI=off`. Fixed on main (`callRecordToCallBack: nil`), not
compiled (no Xcode on the VM). EAS usage after: 15 of 15 iOS (the failed build counts). The last good iPhone build stays
build 36 (`0c1ff9d6`); the next scheduled build (January) gets the next number.

### December 27, 2026 iPhone build 36 (scheduled): Copy + Select text, agent Stop, Connectors + Connect cards, agents in doc comments, move any message to a thread, Settings → Agents tabs, Claude 5.6 models (TestFlight internal; server unchanged)

Built from `main` at `0c1ff9d6` (= production `8e9f3c8` + its record; coordinator Jean a249c63d). Scheduled build
(allowance 14 on day 27, 73 iPhone files changed since build 35). EAS build `9ab28b2d-ae53-4c01-89b2-58463e269941`
(build number 36, ~5 min), submission `7d57ad66-b3a0-40ea-a7ef-9a06e782c1b9` (queue ~1 min), ASC build
`76eb20f2-e705-4c80-9556-87faff59bc2f` VALID ~3 min after upload, internal state IN_BETA_TESTING; What to Test set.
Plain `--non-interactive --no-wait` (no prompt). No native change since build 35: `package.json` and `app.json`
unchanged (`expo-clipboard` is in the app since build 1); introspect: entitlements aps-environment production + app group
`group.com.easytomanage.orbit`, `UIBackgroundModes` audio, voip, fetch, remote-notification, so no throwaway profile
check. Checks: mobile `tsc` clean, `bun test src` 535 pass / 0 fail, iOS bundle export OK (`--clear`). EAS usage after:
14 of 15 iOS.

Changes since build 35 (`99b1cbaa`): agents in doc comments + Accept (5ce0fd067), Connectors phase 1 + 2 (1d2a4b0a9,
04de42802), agent Stop (34a4a886f), Copy writes the clipboard + Select text (604d00a15), Settings → Agents tabs
(4a796c80b), Claude Opus/Sonnet 5.6 (04db84766), any member moves any message to a thread (1e020db17), agent's own
browser tab (1936f42c9). Device tests open: all of these; still open from builds 31-35: CallKit, speaker route,
background audio, secure keyboard + AutoFill, notifications clear on read, huddle join after the call screen.
Scripts: `/root/ops/iphone-build36/`.

### December 24, 2026 fast deploy: 8e9f3c8, Merge branch 'browser-approvals-always-allow': every browser question is a chat card with Always allow (desktop 0.1.31) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261224T122645Z-1368880`, log `/root/ops/deploy/runs/20261224T122646Z-8e9f3c8/deploy.log`. `main` 32266c8 → 8e9f3c8 (14 files; areas: agent desktop docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 4 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:8e9f3c8` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 72 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2a808-3820-7453-bcb0-3ad108c2d3c7` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-8e9f3c8.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code swapped (old: `/opt/orbit-agent.before-8e9f3c8`); down **30s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 195s; 3 image+smoke+sidecar dir 230s; 2+3 wall time (parallel) 230s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 32s; 7 smoke 6s; total 273s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 32266c8
# = stop orbit-agent orbit; install the 32266c8 binary and its proxy copy; /opt/orbit-agent.before-8e9f3c8 back; start; vm-health.conf.before-8e9f3c8 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-32266c8 /usr/local/bin/orbit
# Only for a data problem (work after 12:30 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-8e9f3c8.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 24, 2026 fast deploy: 32266c8, Merge branch 'agent-browser-background-tab': the agent works in its own tab, in the background (desktop 0.1.30, cloud browser) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261224T093658Z-1327264`, log `/root/ops/deploy/runs/20261224T093658Z-32266c8/deploy.log`. `main` f6a7884 → 32266c8 (36 files; areas: agent desktop docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:32266c8` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 53 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2a76d-5b79-7400-8137-413cfddff83c` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-32266c8.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code swapped (old: `/opt/orbit-agent.before-32266c8`); down **29s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 207s; 3 image+smoke+sidecar dir 271s; 2+3 wall time (parallel) 271s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 31s; 7 smoke 5s; total 309s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback f6a7884
# = stop orbit-agent orbit; install the f6a7884 binary and its proxy copy; /opt/orbit-agent.before-32266c8 back; start; vm-health.conf.before-32266c8 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-f6a7884 /usr/local/bin/orbit
# Only for a data problem (work after 09:41 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-32266c8.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 24, 2026 fast deploy: f6a7884, Merge branch 'thread-move-fixes': any member moves any message (also finished agent answers) to a thread; related-messages check finds the whole topic (recall 42% -> 97%), Select all (no migration)

`deploy/fast-deploy.sh`, deploy id `20261224T092945Z-1320533`, log `/root/ops/deploy/runs/20261224T092945Z-f6a7884/deploy.log`. `main` c4f6959 → f6a7884 (21 files; areas: agent docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 13 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:f6a7884` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 63 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2a767-6d41-7573-9ed4-9e49f1d180e5` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-f6a7884.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code swapped (old: `/opt/orbit-agent.before-f6a7884`); down **29s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 223s; 3 image+smoke+sidecar dir 312s; 2+3 wall time (parallel) 312s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 31s; 7 smoke 6s; total 354s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback c4f6959
# = stop orbit-agent orbit; install the c4f6959 binary and its proxy copy; /opt/orbit-agent.before-f6a7884 back; start; vm-health.conf.before-f6a7884 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-c4f6959 /usr/local/bin/orbit
# Only for a data problem (work after 09:35 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-f6a7884.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 24, 2026 fast deploy: c4f6959, Merge branch 'agentic-settings-cleanup': Settings → Agents tabs (Agents, Routines, Skills, Models & billing, Safety, Memory); Connectors owns agent access and the Advanced editor (no migration)

`deploy/fast-deploy.sh`, deploy id `20261224T091117Z-1299204`, log `/root/ops/deploy/runs/20261224T091117Z-c4f6959/deploy.log`. `main` 0fa7dc5 → c4f6959 (111 files; areas: agent docs mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:c4f6959` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 56 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2a757-a5f4-7eea-b87b-a1de00bf543e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-c4f6959.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code swapped (old: `/opt/orbit-agent.before-c4f6959`); down **32s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 6s; 2 checks 247s; 3 image+smoke+sidecar dir 384s; 2+3 wall time (parallel) 384s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 34s; 7 smoke 6s; total 431s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 0fa7dc5
# = stop orbit-agent orbit; install the 0fa7dc5 binary and its proxy copy; /opt/orbit-agent.before-c4f6959 back; start; vm-health.conf.before-c4f6959 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-0fa7dc5 /usr/local/bin/orbit
# Only for a data problem (work after 09:17 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-c4f6959.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 24, 2026 fast deploy: 0fa7dc5, Merge branch 'upstream-1224-ygo': official ygo v1.71.1 (upstream dd71fe75), depth check counts integrated ancestors of pending structs (no migration)

`deploy/fast-deploy.sh`, deploy id `20261224T090151Z-1281517`, log `/root/ops/deploy/runs/20261224T090151Z-0fa7dc5/deploy.log`. `main` 30542e6 → 0fa7dc5 (88 files; areas: docs image server).
Checks: go build; go vet + go test (SQLite) on all (go.mod/go.sum changed); web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:0fa7dc5` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 97 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2a74e-a7d1-7e38-8816-e7df5b61d5a7` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-0fa7dc5.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 298s; 3 image+smoke+sidecar dir 365s; 2+3 wall time (parallel) 365s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 21s; 7 smoke 6s; total 394s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 30542e6
# = stop orbit-agent orbit; install the 30542e6 binary and its proxy copy; start; vm-health.conf.before-0fa7dc5 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-30542e6 /usr/local/bin/orbit
# Only for a data problem (work after 09:07 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-0fa7dc5.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 24, 2026 fast deploy: 30542e6, Merge branch 'models-claude-5-6': Claude Opus 5.6 and Sonnet 5.6 for workspace keys (Pi 1.11.0) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261224T080701Z-1232808`, log `/root/ops/deploy/runs/20261224T080701Z-30542e6/deploy.log`. `main` 4e90fd6 → 30542e6 (30 files; areas: agent docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 1 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:30542e6` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 65 ms (expected 0), schema now 20261223193740|209
Switch: snapshot `01a2a71b-fd77-7934-9759-849061a3eadc` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-30542e6.sqlite`; schema 20261223193740|209 → 20261223193740|209; sidecar code swapped (old: `/opt/orbit-agent.before-30542e6`); down **32s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 5s; 2 checks 233s; 3 image+smoke+sidecar dir 331s; 2+3 wall time (parallel) 331s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 34s; 7 smoke 6s; total 377s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 4e90fd6
# = stop orbit-agent orbit; install the 4e90fd6 binary and its proxy copy; /opt/orbit-agent.before-30542e6 back; start; vm-health.conf.before-30542e6 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-4e90fd6 /usr/local/bin/orbit
# Only for a data problem (work after 08:12 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-30542e6.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 23, 2026 fast deploy: 4e90fd6, Merge branch 'agent-stop-run': Stop for running agent runs (button, Esc, typed stop, stop all runs) (1 migration(s): 20261223193740_agent_run_stops)

`deploy/fast-deploy.sh`, deploy id `20261223T205542Z-1110363`, log `/root/ops/deploy/runs/20261223T205542Z-4e90fd6/deploy.log`. `main` ae8e304 → 4e90fd6 (42 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 4 changed + 14 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:4e90fd6` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 54 ms (expected 1), schema now 20261223193740|209
Switch: snapshot `01a2a4b4-80f5-7c15-9857-772fb7f0d925` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-4e90fd6.sqlite`; schema 20261223193528|208 → 20261223193740|209; sidecar code swapped (old: `/opt/orbit-agent.before-4e90fd6`); down **30s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193740|209, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 209s; 3 image+smoke+sidecar dir 276s; 2+3 wall time (parallel) 276s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 32s; 7 smoke 6s; total 318s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback ae8e304
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261223193740_agent_run_stops.sqlite.sql newest first; install the ae8e304 binary and its proxy copy; /opt/orbit-agent.before-4e90fd6 back; start; vm-health.conf.before-4e90fd6 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-ae8e304 /usr/local/bin/orbit
# Only for a data problem (work after 21:00 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-4e90fd6.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 23, 2026 fast deploy: ae8e304, Merge branch 'connectors-ux': Connectors phase 2 — Settings → Connectors, Connect apps, agent access (no migration)

`deploy/fast-deploy.sh`, deploy id `20261223T204316Z-1100933`, log `/root/ops/deploy/runs/20261223T204316Z-ae8e304/deploy.log`. `main` c412a28 → ae8e304 (31 files; areas: agent docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 12 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:ae8e304` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 86 ms (expected 0), schema now 20261223193528|208
Switch: snapshot `01a2a4aa-1e68-7e90-952d-898f24e36f01` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-ae8e304.sqlite`; schema 20261223193528|208 → 20261223193528|208; sidecar code swapped (old: `/opt/orbit-agent.before-ae8e304`); down **32s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193528|208, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 170s; 3 image+smoke+sidecar dir 339s; 2+3 wall time (parallel) 339s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 34s; 7 smoke 6s; total 385s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback c412a28
# = stop orbit-agent orbit; install the c412a28 binary and its proxy copy; /opt/orbit-agent.before-ae8e304 back; start; vm-health.conf.before-ae8e304 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-c412a28 /usr/local/bin/orbit
# Only for a data problem (work after 20:49 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-ae8e304.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 23, 2026 fast deploy: c412a28, Merge branch 'connectors-ux': Connectors phase 1 — per-person sign-ins and the Connect card in chat (1 migration(s): 20261223193528_connectors)

`deploy/fast-deploy.sh`, deploy id `20261223T201933Z-1086964`, log `/root/ops/deploy/runs/20261223T201933Z-c412a28/deploy.log`. `main` 75f4e1e → c412a28 (40 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 6 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:c412a28` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 115 ms (expected 1), schema now 20261223193528|208
Switch: snapshot `01a2a494-5b83-7bac-9cec-d21953b42442` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-c412a28.sqlite`; schema 20261223133528|207 → 20261223193528|208; sidecar code swapped (old: `/opt/orbit-agent.before-c412a28`); down **39s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223193528|208, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 5s; 2 checks 166s; 3 image+smoke+sidecar dir 335s; 2+3 wall time (parallel) 335s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 43s; 7 smoke 6s; total 390s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 75f4e1e
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261223193528_connectors.sqlite.sql newest first; install the 75f4e1e binary and its proxy copy; /opt/orbit-agent.before-c412a28 back; start; vm-health.conf.before-c412a28 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-75f4e1e /usr/local/bin/orbit
# Only for a data problem (work after 20:25 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-c412a28.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 23, 2026 fast deploy: 75f4e1e, Merge branch 'cloud-browser-screenshot': cloud browser screenshots show the live view (no white after End), element pictures, share in the driver's DM (no migration)

`deploy/fast-deploy.sh`, deploy id `20261223T151622Z-1014803`, log `/root/ops/deploy/runs/20261223T151622Z-75f4e1e/deploy.log`. `main` 027cf7b → 75f4e1e (11 files; areas: agent docs server).
Checks: go build; go vet + go test (SQLite) on 2 changed + 5 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:75f4e1e` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 46 ms (expected 0), schema now 20261223133528|207
Switch: snapshot `01a2a37d-0fdc-7905-a95a-f09630108066` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-75f4e1e.sqlite`; schema 20261223133528|207 → 20261223133528|207; sidecar code swapped (old: `/opt/orbit-agent.before-75f4e1e`); down **30s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223133528|207, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 122s; 3 image+smoke+sidecar dir 226s; 2+3 wall time (parallel) 226s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 32s; 7 smoke 6s; total 267s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 027cf7b
# = stop orbit-agent orbit; install the 027cf7b binary and its proxy copy; /opt/orbit-agent.before-75f4e1e back; start; vm-health.conf.before-75f4e1e back. The binary line alone:
install -m 755 /usr/local/bin/orbit-027cf7b /usr/local/bin/orbit
# Only for a data problem (work after 15:20 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-75f4e1e.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 23, 2026 fast deploy: 027cf7b, Merge branch 'doc-comment-agents': thread fixture with the agent fields (web build typecheck) (1 migration(s): 20261223133528_doc_comment_agents)

`deploy/fast-deploy.sh`, deploy id `20261223T143513Z-985885`, log `/root/ops/deploy/runs/20261223T143513Z-027cf7b/deploy.log`. `main` e101c57 → 027cf7b (66 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 7 changed (the 35 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:027cf7b` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 81 ms (expected 1), schema now 20261223133528|207
Switch: snapshot `01a2a357-add4-76b5-a675-b992a9e148b2` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-027cf7b.sqlite`; schema 20261222075417|206 → 20261223133528|207; sidecar code swapped (old: `/opt/orbit-agent.before-027cf7b`); down **32s**.
Smoke: web host ready, app host ready, revision = main, schema 20261223133528|207, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 133s; 3 image+smoke+sidecar dir 243s; 2+3 wall time (parallel) 243s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 35s; 7 smoke 6s; total 289s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback e101c57
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261223133528_doc_comment_agents.sqlite.sql newest first; install the e101c57 binary and its proxy copy; /opt/orbit-agent.before-027cf7b back; start; vm-health.conf.before-027cf7b back. The binary line alone:
install -m 755 /usr/local/bin/orbit-e101c57 /usr/local/bin/orbit
# Only for a data problem (work after 14:39 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-027cf7b.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 23, 2026 fast deploy: e101c57, Merge branch 'improvements-cli-approve': server CLI approves and declines Suggest a change requests for an admin (no migration)

`deploy/fast-deploy.sh`, deploy id `20261223T133621Z-954123`, log `/root/ops/deploy/runs/20261223T133621Z-e101c57/deploy.log`. `main` 0063f5f → e101c57 (5 files; areas: docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:e101c57` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 69 ms (expected 0), schema now 20261222075417|206
Switch: snapshot `01a2a321-1d8c-766f-b02a-b3b735b3eab3` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-e101c57.sqlite`; schema 20261222075417|206 → 20261222075417|206; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 32s; 3 image+smoke+sidecar dir 201s; 2+3 wall time (parallel) 201s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 22s; 7 smoke 5s; total 231s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 0063f5f
# = stop orbit-agent orbit; install the 0063f5f binary and its proxy copy; start; vm-health.conf.before-e101c57 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-0063f5f /usr/local/bin/orbit
# Only for a data problem (work after 13:39 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-e101c57.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 23, 2026 fast deploy: 0063f5f, Merge branch 'cloud-upload-hidden-inputs': browser_upload finds hidden file fields, upload buttons and drop zones (no migration)

`deploy/fast-deploy.sh`, deploy id `20261223T091336Z-903091`, log `/root/ops/deploy/runs/20261223T091336Z-0063f5f/deploy.log`. `main` 425e5d6 → 0063f5f (10 files; areas: agent desktop docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:0063f5f` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 49 ms (expected 0), schema now 20261222075417|206
Switch: snapshot `01a2a231-448d-7b41-b81b-414d7411723c` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-0063f5f.sqlite`; schema 20261222075417|206 → 20261222075417|206; sidecar code swapped (old: `/opt/orbit-agent.before-0063f5f`); down **36s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 127s; 3 image+smoke+sidecar dir 248s; 2+3 wall time (parallel) 248s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 39s; 7 smoke 6s; total 295s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 425e5d6
# = stop orbit-agent orbit; install the 425e5d6 binary and its proxy copy; /opt/orbit-agent.before-0063f5f back; start; vm-health.conf.before-0063f5f back. The binary line alone:
install -m 755 /usr/local/bin/orbit-425e5d6 /usr/local/bin/orbit
# Only for a data problem (work after 09:17 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-0063f5f.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 22, 2026 fast deploy: 425e5d6, Merge branch 'cloud-browser-upload': an allowed upload also allows the page's site for the run (no migration)

`deploy/fast-deploy.sh`, deploy id `20261222T182041Z-746000`, log `/root/ops/deploy/runs/20261222T182042Z-425e5d6/deploy.log`. `main` 64e9972 → 425e5d6 (4 files; areas: docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 1 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:425e5d6` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 56 ms (expected 0), schema now 20261222075417|206
Switch: snapshot `01a29eff-1c7f-726d-90d4-8d71dc6e53f9` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-425e5d6.sqlite`; schema 20261222075417|206 → 20261222075417|206; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 34s; 3 image+smoke+sidecar dir 203s; 2+3 wall time (parallel) 203s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 20s; 7 smoke 6s; total 233s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 64e9972
# = stop orbit-agent orbit; install the 64e9972 binary and its proxy copy; start; vm-health.conf.before-425e5d6 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-64e9972 /usr/local/bin/orbit
# Only for a data problem (work after 18:24 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-425e5d6.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 22, 2026 fast deploy: 64e9972, Merge branch 'cloud-browser-upload': agents upload Drive and /work files through the cloud browser, one approval per batch (no migration)

`deploy/fast-deploy.sh`, deploy id `20261222T181202Z-739457`, log `/root/ops/deploy/runs/20261222T181202Z-64e9972/deploy.log`. `main` 8fe54ed → 64e9972 (23 files; areas: agent docs server).
Checks: go build; go vet + go test (SQLite) on 4 changed + 8 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:64e9972` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 45 ms (expected 0), schema now 20261222075417|206
Switch: snapshot `01a29ef7-ea61-7c06-9e47-75df65a2535b` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-64e9972.sqlite`; schema 20261222075417|206 → 20261222075417|206; sidecar code swapped (old: `/opt/orbit-agent.before-64e9972`); down **30s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 124s; 3 image+smoke+sidecar dir 251s; 2+3 wall time (parallel) 251s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 33s; 7 smoke 6s; total 293s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 8fe54ed
# = stop orbit-agent orbit; install the 8fe54ed binary and its proxy copy; /opt/orbit-agent.before-64e9972 back; start; vm-health.conf.before-64e9972 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-8fe54ed /usr/local/bin/orbit
# Only for a data problem (work after 18:16 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-64e9972.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 22, 2026 fast deploy: 8fe54ed, Merge branch 'cloud-browser-iphone-frames': the cloud browser live view shows the picture on the iPhone (no migration)

`deploy/fast-deploy.sh`, deploy id `20261222T174341Z-721974`, log `/root/ops/deploy/runs/20261222T174341Z-8fe54ed/deploy.log`. `main` 55add80 → 8fe54ed (8 files; areas: docs server).
Checks: go build; go vet + go test (SQLite) on 2 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:8fe54ed` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 50 ms (expected 0), schema now 20261222075417|206
Switch: snapshot `01a29edd-1bb2-7df2-9dfc-3874d780a533` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-8fe54ed.sqlite`; schema 20261222075417|206 → 20261222075417|206; sidecar code unchanged; down **17s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 33s; 3 image+smoke+sidecar dir 195s; 2+3 wall time (parallel) 196s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 19s; 7 smoke 6s; total 224s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 55add80
# = stop orbit-agent orbit; install the 55add80 binary and its proxy copy; start; vm-health.conf.before-8fe54ed back. The binary line alone:
install -m 755 /usr/local/bin/orbit-55add80 /usr/local/bin/orbit
# Only for a data problem (work after 17:47 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-8fe54ed.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 22, 2026 fast deploy: 55add80, Merge branch 'huddle-connect-time': huddles connect in about 1 s; no 429 storm from the iPhone app (no migration)

`deploy/fast-deploy.sh`, deploy id `20261222T173313Z-708603`, log `/root/ops/deploy/runs/20261222T173313Z-55add80/deploy.log`. `main` bacecbe → 55add80 (9 files; areas: docs mobile ops packages server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 1 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:55add80` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 56 ms (expected 0), schema now 20261222075417|206
Switch: snapshot `01a29ed3-ffd4-75b5-89ec-1d88e52bdee3` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-55add80.sqlite`; schema 20261222075417|206 → 20261222075417|206; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 64s; 3 image+smoke+sidecar dir 225s; 2+3 wall time (parallel) 225s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 21s; 7 smoke 6s; total 256s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback bacecbe
# = stop orbit-agent orbit; install the bacecbe binary and its proxy copy; start; vm-health.conf.before-55add80 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-bacecbe /usr/local/bin/orbit
# Only for a data problem (work after 17:37 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-55add80.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 22, 2026 fast deploy: bacecbe, Merge branch 'iphone-clear-notifications': iPhone notifications clear when what they show is read (no migration)

`deploy/fast-deploy.sh`, deploy id `20261222T101430Z-616705`, log `/root/ops/deploy/runs/20261222T101430Z-bacecbe/deploy.log`. `main` 2f8cff0 → bacecbe (20 files; areas: docs js-deps mobile packages server).
Checks: go build; go vet + go test (SQLite) on 3 changed + 5 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:bacecbe` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 56 ms (expected 0), schema now 20261222075417|206
Switch: snapshot `01a29d42-8d20-7d97-b06b-afd6d3f8bf56` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-bacecbe.sqlite`; schema 20261222075417|206 → 20261222075417|206; sidecar code unchanged; down **16s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 74s; 3 image+smoke+sidecar dir 239s; 2+3 wall time (parallel) 239s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 20s; 7 smoke 5s; total 268s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 2f8cff0
# = stop orbit-agent orbit; install the 2f8cff0 binary and its proxy copy; start; vm-health.conf.before-bacecbe back. The binary line alone:
install -m 755 /usr/local/bin/orbit-2f8cff0 /usr/local/bin/orbit
# Only for a data problem (work after 10:18 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-bacecbe.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 22, 2026 iPhone build 35 (early, approved by David): notifications clear when read, badge from the server count, background silent push, faster huddle join without a 429 storm (TestFlight internal; server unchanged)

Built from `main` at `99b1cbaa` (= production `8fe54ed` + its record; coordinator Jean a249c63d). Early build outside
the schedule, approved by David (bug fixes). EAS build `e538cbd4-eb8a-413a-b3b9-145356e4b156` (build number 35, ~6 min),
submission `f8e7ceed-0430-429a-806a-0fe4b169270a` (queue ~5 min), ASC build `07477ed0-d6f7-4685-86d7-86dd3ae3142b`
VALID ~23 min after upload, internal state IN_BETA_TESTING; What to Test set. Plain `--non-interactive --no-wait` (no
prompt). Native change since build 34: new module `expo-task-manager` and `enableBackgroundRemoteNotifications`, so
`UIBackgroundModes` = audio, voip, fetch, remote-notification (Info.plist keys, no App ID capability); entitlements
unchanged (aps-environment production + app group `group.com.easytomanage.orbit`), so no throwaway profile check.
Checks: mobile `tsc` clean, `bun test src` 532 pass / 0 fail, iOS bundle export OK (`--clear`). EAS usage after: 13 of 15 iOS.

Changes since build 34 (`423e2eb1`): no request storm / 429 on each inactive → active (for example after the CallKit
screen, which refused a huddle publish) and faster huddle join (b08076293); clear delivered notifications of what is
read, badge from the server count, background silent push (ab2f2ed77). Device tests open: notifications clear on open /
on read from the laptop, huddle join after the call screen; still open from builds 31-34: CallKit, speaker route,
background audio, secure keyboard + AutoFill. Scripts: `/root/ops/iphone-build35/`.

### December 22, 2026 iPhone build 34 (early, approved by David): cloud browser approval cards, live thumbnail, typing passwords from the phone, member profile per workspace (TestFlight internal; server unchanged)

Built from `main` at `423e2eb1` (= production `2f8cff0` + its record; coordinator Jean a249c63d). Early build outside
the schedule, approved by David (he needs the cloud browser on his phone while away from his laptop). EAS build
`4c575af5-2d0c-48e4-90bc-193dab5dc365` (build number 34, ~7 min), submission `104bc617-565c-404b-ae5f-5f527a28be81`
(queue ~1 min), ASC build `c42a362a-d7c3-4666-a73e-54471d9e7fa6` VALID ~8 min after, internal state IN_BETA_TESTING;
What to Test set. Plain `--non-interactive --no-wait` (no prompt). No native change since build 33 (`dd6a41ff`): JS only.
Checks: mobile `tsc` clean, `bun test src` 527 pass / 0 fail, iOS bundle export OK (`--clear`). EAS usage after: 12 of 15 iOS.

Changes since build 33: cloud browser questions as chat approval cards + live thumbnail under the agent's message
(61c27fa51), typing passwords from the phone (secure keyboard following the page's focused field, AutoFill content
types) and a tap fallback (9825fc295), member profile per workspace (ca1b0e91d). Tested on a test instance (Expo web
preview of the app: secure field, Return, drag scroll) and on production as David (web, phone size). Device tests open:
secure keyboard + Password AutoFill + paste on a real iPhone, pinch, the live thumbnail; still open from builds 31-33:
CallKit, speaker route, background audio. Scripts: `/root/ops/iphone-build34/`.

### December 22, 2026 fast deploy: 2f8cff0, Merge branch 'cloud-browser-approve-preview': type passwords in the cloud browser from the phone; Always allow on a site also lets the agent use the browser (no migration)

`deploy/fast-deploy.sh`, deploy id `20261222T085751Z-591252`, log `/root/ops/deploy/runs/20261222T085751Z-2f8cff0/deploy.log`. `main` 332b051 → 2f8cff0 (12 files; areas: docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:2f8cff0` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 49 ms (expected 0), schema now 20261222075417|206
Switch: snapshot `01a29cfc-52f0-79e9-9946-0e6d1c838fe5` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-2f8cff0.sqlite`; schema 20261222075417|206 → 20261222075417|206; sidecar code unchanged; down **16s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 72s; 3 image+smoke+sidecar dir 237s; 2+3 wall time (parallel) 237s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 19s; 7 smoke 5s; total 264s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 332b051
# = stop orbit-agent orbit; install the 332b051 binary and its proxy copy; start; vm-health.conf.before-2f8cff0 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-332b051 /usr/local/bin/orbit
# Only for a data problem (work after 09:01 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-2f8cff0.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 22, 2026 fast deploy: 332b051, Merge branch 'cloud-browser-approve-preview': cloud browser questions are approval cards in the chat; live thumbnail under the agent's message (no migration)

`deploy/fast-deploy.sh`, deploy id `20261222T082927Z-578202`, log `/root/ops/deploy/runs/20261222T082927Z-332b051/deploy.log`. `main` 14ef663 → 332b051 (23 files; areas: agent docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 3 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:332b051` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 52 ms (expected 0), schema now 20261222075417|206
Switch: snapshot `01a29ce2-b0c9-7e8c-b7c0-26c290bf30a3` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-332b051.sqlite`; schema 20261222075417|206 → 20261222075417|206; sidecar code swapped (old: `/opt/orbit-agent.before-332b051`); down **28s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 147s; 3 image+smoke+sidecar dir 262s; 2+3 wall time (parallel) 262s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 30s; 7 smoke 6s; total 300s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 14ef663
# = stop orbit-agent orbit; install the 14ef663 binary and its proxy copy; /opt/orbit-agent.before-332b051 back; start; vm-health.conf.before-332b051 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-14ef663 /usr/local/bin/orbit
# Only for a data problem (work after 08:33 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-332b051.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 22, 2026 fast deploy: 14ef663, Merge branch 'upstream-1222-member-profiles': a separate profile per workspace (upstream e5ea6e4e) (1 migration(s): 20261222075417_member_profiles)

`deploy/fast-deploy.sh`, deploy id `20261222T081046Z-566069`, log `/root/ops/deploy/runs/20261222T081046Z-14ef663/deploy.log`. `main` 0854a55 → 14ef663 (29 files; areas: docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 21 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:14ef663` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 71 ms (expected 1), schema now 20261222075417|206
Switch: snapshot `01a29cd5-b0ab-7403-9bbb-52ee0bef2841` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-14ef663.sqlite`; schema 20261220151520|205 → 20261222075417|206; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261222075417|206, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 158s; 3 image+smoke+sidecar dir 528s; 2+3 wall time (parallel) 528s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 21s; 7 smoke 6s; total 560s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 0854a55
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261222075417_member_profiles.sqlite.sql newest first; install the 0854a55 binary and its proxy copy; start; vm-health.conf.before-14ef663 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-0854a55 /usr/local/bin/orbit
# Only for a data problem (work after 08:19 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-14ef663.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 21, 2026 iPhone build 33: cloud browser screen + settings card, in-app links open in the app, no empty chat notifications (TestFlight internal; server unchanged)

Built from `main` at `dd6a41ff` (= production `0854a55` + its record; coordinator Jean a249c63d; schedule: day 21 →
allowance 11, used 10 before). EAS build `3c82e166-00ec-47c2-a9c5-28ad558bb6c8` (build number 33, ~7 min), submission
`49f125e6-efa8-4d3f-b2e4-6ddcc43208c6` (queue ~1 min), ASC build `38527e64-0ac9-461f-a053-03a616d04316` VALID ~2 min
after, internal state IN_BETA_TESTING; What to Test set. Plain `--non-interactive --no-wait` (no prompt).
No native change since build 32 (`c8b8a108`): JS only (`package.json` adds only a `lint` script). Entitlements unchanged
(`aps-environment`, app group; `UIBackgroundModes` audio + voip), so no throwaway-profile check. Checks: mobile `tsc`
clean, `bun test src` 524 pass / 0 fail, iOS bundle export OK (`--clear`). No device check on the VM. EAS usage after:
11 of 15 iOS, 0 cost.

Changes since build 32: cloud browser iPhone screen, settings card (Agentic → Cloud browser) and preview link
(bc60d3b89, e90edbf5f, 3beb1b2f3), in-app links such as the agent's "View email" open in the app (e22ac4bb5), no empty
or content-free chat notifications (07d201d7e), MCP/SDK types (6326e0cbe). Device tests open: cloud browser live view
(tap, type + keyboard, pinch), log-in to a site and watch an agent, in-app links, empty-notification fix; still open
from builds 31/32: CallKit, speaker route, background audio, notes recorder. Scripts: `/root/ops/iphone-build33/`.

### December 21, 2026 fast deploy: 0854a55, Merge branch 'agent-reply-context-relay-mention': quote replies reach the agent; a mention in a relay thread is the replier's instruction (no migration)

`deploy/fast-deploy.sh`, deploy id `20261221T145434Z-389346`, log `/root/ops/deploy/runs/20261221T145434Z-0854a55/deploy.log`. `main` f400eb6 → 0854a55 (11 files; areas: agent docs other server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 4 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:0854a55` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 44 ms (expected 0), schema now 20261220151520|205
Switch: snapshot `01a2991c-cd13-790a-9794-4c09535dae60` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-0854a55.sqlite`; schema 20261220151520|205 → 20261220151520|205; sidecar code swapped (old: `/opt/orbit-agent.before-0854a55`); down **41s**.
Smoke: web host ready, app host ready, revision = main, schema 20261220151520|205, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 126s; 3 image+smoke+sidecar dir 251s; 2+3 wall time (parallel) 251s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 44s; 7 smoke 6s; total 306s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback f400eb6
# = stop orbit-agent orbit; install the f400eb6 binary and its proxy copy; /opt/orbit-agent.before-0854a55 back; start; vm-health.conf.before-0854a55 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-f400eb6 /usr/local/bin/orbit
# Only for a data problem (work after 14:58 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-0854a55.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 20, 2026 fast deploy: f400eb6, Merge branch 'cloud-browser': About Orbit names the cloud browser (1 migration(s): 20261220151520_cloud_browser)

`deploy/fast-deploy.sh`, deploy id `20261220T161426Z-172295`, log `/root/ops/deploy/runs/20261220T161426Z-f400eb6/deploy.log`. `main` ec64515 → f400eb6 (68 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 7 changed + 25 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:f400eb6` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 69 ms (expected 1), schema now 20261220151520|205
Switch: snapshot `01a2943f-db36-72e3-93e4-53b105679479` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-f400eb6.sqlite`; schema 20261218140057|204 → 20261220151520|205; sidecar code swapped (old: `/opt/orbit-agent.before-f400eb6`); down **26s**.
Smoke: web host ready, app host ready, revision = main, schema 20261220151520|205, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 142s; 3 image+smoke+sidecar dir 273s; 2+3 wall time (parallel) 273s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 28s; 7 smoke 6s; total 310s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback ec64515
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261220151520_cloud_browser.sqlite.sql newest first; install the ec64515 binary and its proxy copy; /opt/orbit-agent.before-f400eb6 back; start; vm-health.conf.before-f400eb6 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-ec64515 /usr/local/bin/orbit
# Only for a data problem (work after 16:19 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-f400eb6.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 20, 2026 fast deploy: ec64515, Merge branch 'mcp-upstream-tools': all upstream MCP tools (mail with mail:read/mail:write, purge/trash/teamspace/project-member tools under manage) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261220T141829Z-125234`, log `/root/ops/deploy/runs/20261220T141829Z-ec64515/deploy.log`. `main` eb6f610 → ec64515 (26 files; areas: docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 5 changed + 7 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:ec64515` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 103 ms (expected 0), schema now 20261218140057|204
Switch: snapshot `01a293d5-65c2-7bd8-9007-6c8b96e15a58` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-ec64515.sqlite`; schema 20261218140057|204 → 20261218140057|204; sidecar code unchanged; down **17s**.
Smoke: web host ready, app host ready, revision = main, schema 20261218140057|204, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 70s; 3 image+smoke+sidecar dir 251s; 2+3 wall time (parallel) 251s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 19s; 7 smoke 6s; total 281s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback eb6f610
# = stop orbit-agent orbit; install the eb6f610 binary and its proxy copy; start; vm-health.conf.before-ec64515 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-eb6f610 /usr/local/bin/orbit
# Only for a data problem (work after 14:22 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-ec64515.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 20, 2026 fast deploy: eb6f610, Merge branch 'in-app-relative-links': agent's in-app links ([View email](/mail/t/<id>)) open in the app on web, desktop and iPhone (no migration)

`deploy/fast-deploy.sh`, deploy id `20261220T092822Z-73265`, log `/root/ops/deploy/runs/20261220T092822Z-eb6f610/deploy.log`. `main` a0d1c79 → eb6f610 (11 files; areas: docs mobile web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:eb6f610` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 62 ms (expected 0), schema now 20261218140057|204
Switch: snapshot `01a292cb-1187-773d-8452-c7b3f7d7c0e3` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-eb6f610.sqlite`; schema 20261218140057|204 → 20261218140057|204; sidecar code unchanged; down **17s**.
Smoke: web host ready, app host ready, revision = main, schema 20261218140057|204, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 53s; 3 image+smoke+sidecar dir 207s; 2+3 wall time (parallel) 207s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 20s; 7 smoke 6s; total 234s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback a0d1c79
# = stop orbit-agent orbit; install the a0d1c79 binary and its proxy copy; start; vm-health.conf.before-eb6f610 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-a0d1c79 /usr/local/bin/orbit
# Only for a data problem (work after 09:31 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-eb6f610.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 20, 2026 fast deploy: a0d1c79, Merge branch 'upstream-tab-notice-push': tab notices go to the other browsers when the user left (upstream 74234e04 + 0031c142) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261220T080100Z-53409`, log `/root/ops/deploy/runs/20261220T080100Z-a0d1c79/deploy.log`. `main` db3c74e → a0d1c79 (19 files; areas: docs server web).
Checks: go build; go vet + go test (SQLite) on 4 changed + 19 direct dependents; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:a0d1c79` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 50 ms (expected 0), schema now 20261218140057|204
Switch: snapshot `01a2927c-1974-7191-b16a-c2f8737e8b8c` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-a0d1c79.sqlite`; schema 20261218140057|204 → 20261218140057|204; sidecar code unchanged; down **16s**.
Smoke: web host ready, app host ready, revision = main, schema 20261218140057|204, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 148s; 3 image+smoke+sidecar dir 271s; 2+3 wall time (parallel) 271s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 19s; 7 smoke 6s; total 300s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback db3c74e
# = stop orbit-agent orbit; install the db3c74e binary and its proxy copy; start; vm-health.conf.before-a0d1c79 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-db3c74e /usr/local/bin/orbit
# Only for a data problem (work after 08:05 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-a0d1c79.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 20, 2026 fast deploy: db3c74e, docs: record iPhone build 32 (TestFlight, server unchanged) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261220T070502Z-37086`, log `/root/ops/deploy/runs/20261220T070503Z-db3c74e/deploy.log`. `main` ea2fa47 → db3c74e (9 files; areas: agent docs mobile server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 0, mobile tsc 1, agent tests 1. Image `orbit:db3c74e` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 49 ms (expected 0), schema now 20261218140057|204
Switch: snapshot `01a29248-4bdc-7647-aa5c-1d27e7e0980b` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-db3c74e.sqlite`; schema 20261218140057|204 → 20261218140057|204; sidecar code swapped (old: `/opt/orbit-agent.before-db3c74e`); down **26s**.
Smoke: web host ready, app host ready, revision = main, schema 20261218140057|204, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 128s; 3 image+smoke+sidecar dir 234s; 2+3 wall time (parallel) 234s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 29s; 7 smoke 6s; total 272s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback ea2fa47
# = stop orbit-agent orbit; install the ea2fa47 binary and its proxy copy; /opt/orbit-agent.before-db3c74e back; start; vm-health.conf.before-db3c74e back. The binary line alone:
install -m 755 /usr/local/bin/orbit-ea2fa47 /usr/local/bin/orbit
# Only for a data problem (work after 07:09 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-db3c74e.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 19, 2026 iPhone build 32: iPhone speaker route + Speaker button, call quality on weak networks, notes in Drive › Meetings, Drive links on tasks, menu fix (TestFlight internal; server unchanged)

Built from `main` at `c8b8a108` (= production `ea2fa47` + its record; coordinator Jean a249c63d; schedule: day 19 →
allowance 10, used 9 before). EAS build `737fb66f-6fd3-41e8-b7f9-1f73466ca071` (build number 32, ~6 min), submission
`bb7cfb75-9bb5-4d09-87e0-da192038fbed` (queue ~1 min), ASC build `2693a32e-0453-4716-bc40-61f7c42449f6` VALID ~2 min
after, internal state IN_BETA_TESTING; What to Test set. Plain `--non-interactive --no-wait` (no prompt).
Native changes since build 31 (`9604029c`): `modules/orbit-call/ios/OrbitAudioRoute.swift` (speaker override, route
events, `AVRoutePickerView`; podspec adds AVKit), CallKit answer adds `defaultToSpeaker`. Entitlements unchanged
(`aps-environment`, app group; `UIBackgroundModes` audio + voip), so no throwaway-profile check. Checks: mobile `tsc`
clean, `bun test src` 517 pass / 0 fail, iOS bundle export OK (`--clear`, private TMPDIR). No device check on the VM.
EAS usage after: 10 of 15 iOS, 0 cost.

Changes since build 31: huddles start on the loudspeaker (headphones/Bluetooth take the sound) + labelled Speaker
button with the system route picker (eceb4aced), call quality on poor networks / ICE restart (eceb4aced), huddle notes
saved to Drive › Meetings (989e6fb80), Drive files and folders linked to tasks (b58f96328), iOS menu-close fix for the
emoji picker and settings menu (3606b61b0), deleted custom emoji out of quick reactions (6cf312643). Device tests open:
speaker route with and without AirPods (connect/remove during a call), CallKit answer + system speaker button in sync
with the app's button, call on weak cellular, Wi-Fi ↔ cellular switch during a call; still open from build 31: CallKit
ring/Accept/Decline, background audio, notes recorder. Scripts: `/root/ops/iphone-build32/`.

### December 19, 2026 fast deploy: ea2fa47, Merge branch 'upstream-1219-batch': upstream 2026-12-19 NO-BRAINER items (no migration)

`deploy/fast-deploy.sh`, deploy id `20261219T061838Z-3995829`, log `/root/ops/deploy/runs/20261219T061838Z-ea2fa47/deploy.log`. `main` 4588a15 → ea2fa47 (16 files; areas: docs mobile web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:ea2fa47` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 60 ms (expected 0), schema now 20261218140057|204
Switch: snapshot `01a28cf6-e8be-748c-89d7-f9b0497bf4c2` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-ea2fa47.sqlite`; schema 20261218140057|204 → 20261218140057|204; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261218140057|204, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 56s; 3 image+smoke+sidecar dir 201s; 2+3 wall time (parallel) 201s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 21s; 7 smoke 6s; total 229s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 4588a15
# = stop orbit-agent orbit; install the 4588a15 binary and its proxy copy; start; vm-health.conf.before-ea2fa47 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-4588a15 /usr/local/bin/orbit
# Only for a data problem (work after 06:22 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-ea2fa47.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 18, 2026 fast deploy: 4588a15, Merge branch 'huddle-call-quality': call quality on poor networks, iPhone speaker route (no migration)

`deploy/fast-deploy.sh`, deploy id `20261218T152554Z-3853842`, log `/root/ops/deploy/runs/20261218T152554Z-4588a15/deploy.log`. `main` 1f145c2 → 4588a15 (27 files; areas: docs mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 2 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:4588a15` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 49 ms (expected 0), schema now 20261218140057|204
Switch: snapshot `01a289c6-1274-726d-92c9-ee2d9aeea7fb` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-4588a15.sqlite`; schema 20261218140057|204 → 20261218140057|204; sidecar code unchanged; down **17s**.
Smoke: web host ready, app host ready, revision = main, schema 20261218140057|204, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 65s; 3 image+smoke+sidecar dir 231s; 2+3 wall time (parallel) 231s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 20s; 7 smoke 6s; total 260s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 1f145c2
# = stop orbit-agent orbit; install the 1f145c2 binary and its proxy copy; start; vm-health.conf.before-4588a15 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-1f145c2 /usr/local/bin/orbit
# Only for a data problem (work after 15:29 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-4588a15.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 18, 2026 fast deploy: 1f145c2, Merge branch 'huddle-notes-to-drive': save huddle notes to Drive › Meetings (1 migration(s): 20261218140057_huddle_notes_drive)

`deploy/fast-deploy.sh`, deploy id `20261218T143709Z-3834673`, log `/root/ops/deploy/runs/20261218T143709Z-1f145c2/deploy.log`. `main` 75e24b7 → 1f145c2 (27 files; areas: docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 4 changed + 8 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:1f145c2` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 159 ms (expected 1), schema now 20261218140057|204
Switch: snapshot `01a2899a-435d-7d73-a1f8-829dbf4f8730` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-1f145c2.sqlite`; schema 20261218081805|203 → 20261218140057|204; sidecar code unchanged; down **30s**.
Smoke: web host ready, app host ready, revision = main, schema 20261218140057|204, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 109s; 3 image+smoke+sidecar dir 284s; 2+3 wall time (parallel) 284s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 33s; 7 smoke 5s; total 326s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 75e24b7
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261218140057_huddle_notes_drive.sqlite.sql newest first; install the 75e24b7 binary and its proxy copy; start; vm-health.conf.before-1f145c2 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-75e24b7 /usr/local/bin/orbit
# Only for a data problem (work after 14:41 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-1f145c2.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 18, 2026 fast deploy: 75e24b7, Merge branch 'task-drive-links': link Drive files and folders to tasks (1 migration(s): 20261218081805_task_drive_links)

`deploy/fast-deploy.sh`, deploy id `20261218T084733Z-3746030`, log `/root/ops/deploy/runs/20261218T084733Z-75e24b7/deploy.log`. `main` d8d0a0c → 75e24b7 (48 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 4 changed + 24 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:75e24b7` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 53 ms (expected 1), schema now 20261218081805|203
Switch: snapshot `01a2885a-7661-7624-8afc-7c728a610c8c` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-75e24b7.sqlite`; schema 20261217145739|202 → 20261218081805|203; sidecar code swapped (old: `/opt/orbit-agent.before-75e24b7`); down **35s**.
Smoke: web host ready, app host ready, revision = main, schema 20261218081805|203, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 155s; 3 image+smoke+sidecar dir 301s; 2+3 wall time (parallel) 301s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 37s; 7 smoke 5s; total 348s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback d8d0a0c
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261218081805_task_drive_links.sqlite.sql newest first; install the d8d0a0c binary and its proxy copy; /opt/orbit-agent.before-75e24b7 back; start; vm-health.conf.before-75e24b7 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-d8d0a0c /usr/local/bin/orbit
# Only for a data problem (work after 08:52 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-75e24b7.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 18, 2026 fast deploy: d8d0a0c, Merge branch 'browser-panel-layout': resizable side browser, one side pane at a time (no migration)

`deploy/fast-deploy.sh`, deploy id `20261218T081143Z-3728121`, log `/root/ops/deploy/runs/20261218T081143Z-d8d0a0c/deploy.log`. `main` d34f771 → d8d0a0c (12 files; areas: docs web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:d8d0a0c` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 50 ms (expected 0), schema now 20261217145739|202
Switch: snapshot `01a28838-20b8-7282-ae31-36bdbfe6017d` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-d8d0a0c.sqlite`; schema 20261217145739|202 → 20261217145739|202; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217145739|202, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 50s; 3 image+smoke+sidecar dir 204s; 2+3 wall time (parallel) 204s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 22s; 7 smoke 6s; total 233s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback d34f771
# = stop orbit-agent orbit; install the d34f771 binary and its proxy copy; start; vm-health.conf.before-d8d0a0c back. The binary line alone:
install -m 755 /usr/local/bin/orbit-d34f771 /usr/local/bin/orbit
# Only for a data problem (work after 08:15 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-d8d0a0c.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 18, 2026 fast deploy: d34f771, Merge branch 'agent-browser-efficiency': agent browser uses fewer tool calls (desktop 0.1.29) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261218T075141Z-3713316`, log `/root/ops/deploy/runs/20261218T075142Z-d34f771/deploy.log`. `main` f693e5f → d34f771 (19 files; areas: agent desktop docs server web).
Checks: go build; go vet + go test (SQLite) on 1 changed + 3 direct dependents; web tsc 1, mobile tsc 0, agent tests 1. Image `orbit:d34f771` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 76 ms (expected 0), schema now 20261217145739|202
Switch: snapshot `01a28828-3ba2-718c-91c0-11a54dc2b69e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-d34f771.sqlite`; schema 20261217145739|202 → 20261217145739|202; sidecar code swapped (old: `/opt/orbit-agent.before-d34f771`); down **48s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217145739|202, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 139s; 3 image+smoke+sidecar dir 361s; 2+3 wall time (parallel) 361s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 50s; 7 smoke 6s; total 422s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback f693e5f
# = stop orbit-agent orbit; install the f693e5f binary and its proxy copy; /opt/orbit-agent.before-d34f771 back; start; vm-health.conf.before-d34f771 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-f693e5f /usr/local/bin/orbit
# Only for a data problem (work after 07:57 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-d34f771.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 iPhone build 31: huddles with CallKit ring, huddle notes, move to thread, image zoom, several accounts (TestFlight internal; server unchanged)

Built from `main` at `9604029c` (= production `f693e5f` + its record; coordinator Jean a249c63d; moved up by David,
inside the allowance: day 17 → 9, used 8 before). EAS build `4eec630d-b952-45ad-aaee-24d45e83a311` (build number 31,
~8 min), submission `e25ec7fe-26e6-4c87-947f-141da8e46142` (queue ~1 min), ASC build `91fe0050-7e8b-4a93-b094-17eef750eb54`
VALID ~7 min after, internal state IN_BETA_TESTING; What to Test set. Plain `--non-interactive --no-wait` (no prompt).
Native changes since build 30 (`10070df4`): react-native-webrtc 155 + `@config-plugins/react-native-webrtc`, the local
Expo module `modules/orbit-call` (Swift: PushKit + CallKit, app-delegate subscriber; compiled on EAS without error),
`UIBackgroundModes` `audio` + `voip`, ring sound `assets/sounds/huddle-ring.wav` (expo-notifications `sounds`),
microphone strings name huddles. Entitlements unchanged (`aps-environment`, app group): the time-sensitive entitlement
was dropped with the CallKit change (the App ID never got that capability; throwaway-profile checks K757ZFF23Z,
XTALLKXKXH, Z3J6Z47MXG, YCN95G66V5, all deleted). Checks: mobile `tsc` clean, `bun test src` 516 pass / 0 fail, iOS
bundle export OK (private TMPDIR). No device check on the VM. EAS usage after: 9 of 15 iOS, 0 cost.

Changes since build 30: huddles (audio calls, ring as a CallKit phone call with Accept/Decline on the lock screen, Add
people, missed huddles), huddle notes ("Include my voice"), move to thread (long press, Undo), image pinch/double-tap
zoom, `#`/`@` suggestions close after a pick, bare email addresses as links, Cloudflare Access service token on
sign-in, several accounts with a switch, iPhone Duo/landscape fixes (task rows, sheets), no retry on a 4xx, saved
view draft reset. Device tests open: CallKit ring locked/unlocked, Accept joins with audio both ways (also app killed),
Decline, mute/End from the system UI, ring stops when answered on another device, background audio, notes recorder,
APNs `.voip` topic with the production key. Scripts: `/root/ops/iphone-build31/`.

### December 17, 2026 fast deploy: f693e5f, Merge branch 'iphone-callkit': huddle rings as iPhone phone calls (CallKit + PushKit) (1 migration(s): 20261217145739_push_voip_devices)

`deploy/fast-deploy.sh`, deploy id `20261217T151929Z-3525400`, log `/root/ops/deploy/runs/20261217T151929Z-f693e5f/deploy.log`. `main` 395340d → f693e5f (41 files; areas: docs migrations migrations-postgres mobile ops packages server).
Checks: go build; go vet + go test (SQLite) on 5 changed + 8 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:f693e5f` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 53 ms (expected 1), schema now 20261217145739|202
Switch: snapshot `01a2849a-32bc-7299-96d4-28b0793186c3` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-f693e5f.sqlite`; schema 20261217120529|201 → 20261217145739|202; sidecar code unchanged; down **56s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217145739|202, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 96s; 3 image+smoke+sidecar dir 254s; 2+3 wall time (parallel) 254s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 59s; 7 smoke 5s; total 322s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 395340d
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261217145739_push_voip_devices.sqlite.sql newest first; install the 395340d binary and its proxy copy; start; vm-health.conf.before-f693e5f back. The binary line alone:
install -m 755 /usr/local/bin/orbit-395340d /usr/local/bin/orbit
# Only for a data problem (work after 15:23 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-f693e5f.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 fast deploy: 395340d, Merge branch 'huddle-mini-window-v2': the mini window looks like the app's huddle window (no migration)

`deploy/fast-deploy.sh`, deploy id `20261217T135702Z-3501461`, log `/root/ops/deploy/runs/20261217T135702Z-395340d/deploy.log`. `main` 8d54ee3 → 395340d (9 files; areas: desktop docs ops web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:395340d` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 47 ms (expected 0), schema now 20261217120529|201
Switch: snapshot `01a2844d-cea7-7101-8dad-26a16941b194` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-395340d.sqlite`; schema 20261217120529|201 → 20261217120529|201; sidecar code unchanged; down **27s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217120529|201, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 51s; 3 image+smoke+sidecar dir 198s; 2+3 wall time (parallel) 198s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 30s; 7 smoke 6s; total 234s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 8d54ee3
# = stop orbit-agent orbit; install the 8d54ee3 binary and its proxy copy; start; vm-health.conf.before-395340d back. The binary line alone:
install -m 755 /usr/local/bin/orbit-8d54ee3 /usr/local/bin/orbit
# Only for a data problem (work after 14:00 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-395340d.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 fast deploy: 8d54ee3, Merge branch 'huddle-mini-window-v2': huddle mini window with video (desktop 0.1.28) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261217T134144Z-3485115`, log `/root/ops/deploy/runs/20261217T134144Z-8d54ee3/deploy.log`. `main` 8181f74 → 8d54ee3 (20 files; areas: desktop docs ops packages web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:8d54ee3` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 133 ms (expected 0), schema now 20261217120529|201
Switch: snapshot `01a28440-418d-7925-8d1e-44b927112544` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-8d54ee3.sqlite`; schema 20261217120529|201 → 20261217120529|201; sidecar code unchanged; down **27s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217120529|201, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 53s; 3 image+smoke+sidecar dir 226s; 2+3 wall time (parallel) 226s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 31s; 7 smoke 6s; total 265s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 8181f74
# = stop orbit-agent orbit; install the 8181f74 binary and its proxy copy; start; vm-health.conf.before-8d54ee3 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-8181f74 /usr/local/bin/orbit
# Only for a data problem (work after 13:45 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-8d54ee3.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 fast deploy: 8181f74, Merge branch 'hash-suggest-after-pick': # and @ suggestions stay closed after a pick (no migration)

`deploy/fast-deploy.sh`, deploy id `20261217T123623Z-3444990`, log `/root/ops/deploy/runs/20261217T123623Z-8181f74/deploy.log`. `main` 23a983b → 8181f74 (6 files; areas: docs mobile web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:8181f74` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 61 ms (expected 0), schema now 20261217120529|201
Switch: snapshot `01a28404-9014-7a17-a9eb-4995d77ba859` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-8181f74.sqlite`; schema 20261217120529|201 → 20261217120529|201; sidecar code unchanged; down **27s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217120529|201, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 61s; 3 image+smoke+sidecar dir 235s; 2+3 wall time (parallel) 235s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 30s; 7 smoke 6s; total 273s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 23a983b
# = stop orbit-agent orbit; install the 23a983b binary and its proxy copy; start; vm-health.conf.before-8181f74 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-23a983b /usr/local/bin/orbit
# Only for a data problem (work after 12:40 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-8181f74.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 fast deploy: 23a983b, Merge branch 'mail-trigger-sender-filter': "Only mail from" sender filter for mail triggers (1 migration(s): 20261217120529_routine_trigger_from_addresses)

`deploy/fast-deploy.sh`, deploy id `20261217T121654Z-3430595`, log `/root/ops/deploy/runs/20261217T121654Z-23a983b/deploy.log`. `main` 7b8bc38 → 23a983b (20 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 14 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:23a983b` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 61 ms (expected 1), schema now 20261217120529|201
Switch: snapshot `01a283f4-5659-7f36-aa07-d68eef09f9a2` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-23a983b.sqlite`; schema 20261217084235|200 → 20261217120529|201; sidecar code swapped (old: `/opt/orbit-agent.before-23a983b`); down **58s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217120529|201, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 163s; 3 image+smoke+sidecar dir 339s; 2+3 wall time (parallel) 339s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 60s; 7 smoke 6s; total 409s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 7b8bc38
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261217120529_routine_trigger_from_addresses.sqlite.sql newest first; install the 7b8bc38 binary and its proxy copy; /opt/orbit-agent.before-23a983b back; start; vm-health.conf.before-23a983b back. The binary line alone:
install -m 755 /usr/local/bin/orbit-7b8bc38 /usr/local/bin/orbit
# Only for a data problem (work after 12:22 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-23a983b.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 fast deploy: 7b8bc38, Merge branch 'drag-to-thread': move-to-thread dialogs keep their messages while they close (no migration)

`deploy/fast-deploy.sh`, deploy id `20261217T090033Z-3375626`, log `/root/ops/deploy/runs/20261217T090033Z-7b8bc38/deploy.log`. `main` 8ffb40c → 7b8bc38 (2 files; areas: docs web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:7b8bc38` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 48 ms (expected 0), schema now 20261217084235|200
Switch: snapshot `01a2833e-48f3-74e2-b966-cca9d4f5c2d2` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-7b8bc38.sqlite`; schema 20261217084235|200 → 20261217084235|200; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217084235|200, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 50s; 3 image+smoke+sidecar dir 192s; 2+3 wall time (parallel) 192s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 21s; 7 smoke 5s; total 219s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 8ffb40c
# = stop orbit-agent orbit; install the 8ffb40c binary and its proxy copy; start; vm-health.conf.before-7b8bc38 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-8ffb40c /usr/local/bin/orbit
# Only for a data problem (work after 09:03 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-7b8bc38.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 fast deploy: 8ffb40c, Merge branch 'drag-to-thread': related-messages decision ids as an enum (no migration)

`deploy/fast-deploy.sh`, deploy id `20261217T085141Z-3368377`, log `/root/ops/deploy/runs/20261217T085141Z-8ffb40c/deploy.log`. `main` 7bbd92b → 8ffb40c (4 files; areas: docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 3 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:8ffb40c` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 60 ms (expected 0), schema now 20261217084235|200
Switch: snapshot `01a28336-629b-71cc-8dca-b5d3c55e3ea4` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-8ffb40c.sqlite`; schema 20261217084235|200 → 20261217084235|200; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217084235|200, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 45s; 3 image+smoke+sidecar dir 205s; 2+3 wall time (parallel) 205s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 22s; 7 smoke 5s; total 234s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 7bbd92b
# = stop orbit-agent orbit; install the 7bbd92b binary and its proxy copy; start; vm-health.conf.before-8ffb40c back. The binary line alone:
install -m 755 /usr/local/bin/orbit-7bbd92b /usr/local/bin/orbit
# Only for a data problem (work after 08:55 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-8ffb40c.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 fast deploy: 7bbd92b, Merge branch 'drag-to-thread': related-messages check as a Claude Haiku decision with the workspace's Anthropic key (1 migration(s): 20261217084235_agent_decision_settings)

`deploy/fast-deploy.sh`, deploy id `20261217T084604Z-3364443`, log `/root/ops/deploy/runs/20261217T084604Z-7bbd92b/deploy.log`. `main` 8168f0a → 7bbd92b (10 files; areas: docs migrations migrations-postgres ops server).
Checks: go build; go vet + go test (SQLite) on 2 changed + 5 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:7bbd92b` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 79 ms (expected 1), schema now 20261217084235|200
Switch: snapshot `01a28331-4f8d-703a-9e02-c55ab37fa2f3` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-7bbd92b.sqlite`; schema 20261217074225|199 → 20261217084235|200; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217084235|200, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 49s; 3 image+smoke+sidecar dir 208s; 2+3 wall time (parallel) 208s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 20s; 7 smoke 6s; total 238s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 8168f0a
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261217084235_agent_decision_settings.sqlite.sql newest first; install the 8168f0a binary and its proxy copy; start; vm-health.conf.before-7bbd92b back. The binary line alone:
install -m 755 /usr/local/bin/orbit-8168f0a /usr/local/bin/orbit
# Only for a data problem (work after 08:49 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-7bbd92b.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 fast deploy: 8168f0a, Merge branch 'drag-to-thread': wiring test and what's-new fixes (1 migration(s): 20261217074225_chat_thread_moves)

`deploy/fast-deploy.sh`, deploy id `20261217T083111Z-3357300`, log `/root/ops/deploy/runs/20261217T083112Z-8168f0a/deploy.log`. `main` 7aee0fc → 8168f0a (49 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 4 changed + 13 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:8168f0a` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 76 ms (expected 1), schema now 20261217074225|199
Switch: snapshot `01a28324-7491-7dc6-a009-65906373537f` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-8168f0a.sqlite`; schema 20261216164532|198 → 20261217074225|199; sidecar code swapped (old: `/opt/orbit-agent.before-8168f0a`); down **26s**.
Smoke: web host ready, app host ready, revision = main, schema 20261217074225|199, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 136s; 3 image+smoke+sidecar dir 259s; 2+3 wall time (parallel) 259s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 29s; 7 smoke 6s; total 296s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 7aee0fc
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261217074225_chat_thread_moves.sqlite.sql newest first; install the 7aee0fc binary and its proxy copy; /opt/orbit-agent.before-8168f0a back; start; vm-health.conf.before-8168f0a back. The binary line alone:
install -m 755 /usr/local/bin/orbit-7aee0fc /usr/local/bin/orbit
# Only for a data problem (work after 08:35 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-8168f0a.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 17, 2026 fast deploy: 7aee0fc, Merge branch 'upstream-1217-asks': upstream ebb0ad21 (iPhone Duo layout, landscape sheets, no 4xx retry) and fb37900e + a266016c (Cloudflare Access service token, Blocked by a proxy) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261217T074228Z-3333441`, log `/root/ops/deploy/runs/20261217T074228Z-7aee0fc/deploy.log`. `main` 6fa8ae2 → 7aee0fc (58 files; areas: docs mobile packages server).
Checks: go build; go vet + go test (SQLite) on 4 changed (the 44 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:7aee0fc` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 40 ms (expected 0), schema now 20261216164532|198
Switch: snapshot `01a282f7-dacc-77f8-85d3-39a7b4165555` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-7aee0fc.sqlite`; schema 20261216164532|198 → 20261216164532|198; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216164532|198, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 93s; 3 image+smoke+sidecar dir 260s; 2+3 wall time (parallel) 260s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 5s; total 290s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 6fa8ae2
# = stop orbit-agent orbit; install the 6fa8ae2 binary and its proxy copy; start; vm-health.conf.before-7aee0fc back. The binary line alone:
install -m 755 /usr/local/bin/orbit-6fa8ae2 /usr/local/bin/orbit
# Only for a data problem (work after 07:46 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-7aee0fc.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: 6fa8ae2, Merge branch 'huddle-notes': huddle notes, a transcript without a recording (each client its own microphone, whisper.cpp, no audio kept) and the agent's notes in the conversation (1 migration(s): 20261216164532_huddle_notes)

`deploy/fast-deploy.sh`, deploy id `20261216T172731Z-3183811`, log `/root/ops/deploy/runs/20261216T172731Z-6fa8ae2/deploy.log`. `main` eaa73c2 → 6fa8ae2 (59 files; areas: agent desktop docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 6 changed + 13 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:6fa8ae2` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 50 ms (expected 1), schema now 20261216164532|198
Switch: snapshot `01a27fe9-b0c9-7d23-a4a9-cef6b89e38a6` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-6fa8ae2.sqlite`; schema 20261216152539|197 → 20261216164532|198; sidecar code swapped (old: `/opt/orbit-agent.before-6fa8ae2`); down **27s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216164532|198, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 141s; 3 image+smoke+sidecar dir 295s; 2+3 wall time (parallel) 295s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 31s; 7 smoke 6s; total 336s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback eaa73c2
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261216164532_huddle_notes.sqlite.sql newest first; install the eaa73c2 binary and its proxy copy; /opt/orbit-agent.before-6fa8ae2 back; start; vm-health.conf.before-6fa8ae2 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-eaa73c2 /usr/local/bin/orbit
# Only for a data problem (work after 17:32 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-6fa8ae2.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: eaa73c2, Merge branch 'image-zoom': image zoom works on touch, mouse and iPhone (double tap/click, drag pan, pinch, 1-5x; Drive previews zoom too) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261216T164349Z-3158693`, log `/root/ops/deploy/runs/20261216T164349Z-eaa73c2/deploy.log`. `main` da24ba1 → eaa73c2 (10 files; areas: docs mobile web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:eaa73c2` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 56 ms (expected 0), schema now 20261216152539|197
Switch: snapshot `01a27fc0-7269-7b75-a985-b78f66fb754e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-eaa73c2.sqlite`; schema 20261216152539|197 → 20261216152539|197; sidecar code unchanged; down **25s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216152539|197, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 59s; 3 image+smoke+sidecar dir 217s; 2+3 wall time (parallel) 217s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 28s; 7 smoke 6s; total 252s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback da24ba1
# = stop orbit-agent orbit; install the da24ba1 binary and its proxy copy; start; vm-health.conf.before-eaa73c2 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-da24ba1 /usr/local/bin/orbit
# Only for a data problem (work after 16:47 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-eaa73c2.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: da24ba1, Merge branch 'huddles-cloudflare': a shared screen comes in sharp (VP9, keep resolution, 3 Mbit/s, wide and full-screen view) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261216T162919Z-3151032`, log `/root/ops/deploy/runs/20261216T162919Z-da24ba1/deploy.log`. `main` 19574b6 → da24ba1 (8 files; areas: docs ops packages server web).
Checks: go build; go vet + go test (SQLite) on 1 changed + 1 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:da24ba1` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 42 ms (expected 0), schema now 20261216152539|197
Switch: snapshot `01a27fb3-63af-7b00-aea7-8e4b28bf3ceb` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-da24ba1.sqlite`; schema 20261216152539|197 → 20261216152539|197; sidecar code unchanged; down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216152539|197, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 69s; 3 image+smoke+sidecar dir 229s; 2+3 wall time (parallel) 229s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 23s; 7 smoke 6s; total 262s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 19574b6
# = stop orbit-agent orbit; install the 19574b6 binary and its proxy copy; start; vm-health.conf.before-da24ba1 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-19574b6 /usr/local/bin/orbit
# Only for a data problem (work after 16:33 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-da24ba1.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: 19574b6, Merge branch 'desktop-crash-huddle-window': desktop 0.1.26 crash traces and huddle mini window; web huddle pop-out (Document PiP) and its own error boundary (no migration)

`deploy/fast-deploy.sh`, deploy id `20261216T160819Z-3141679`, log `/root/ops/deploy/runs/20261216T160819Z-19574b6/deploy.log`. `main` 37a65e2 → 19574b6 (24 files; areas: desktop docs ops web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:19574b6` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 46 ms (expected 0), schema now 20261216152539|197
Switch: snapshot `01a27f9f-b5f1-7917-a2fb-6e02e26bdba7` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-19574b6.sqlite`; schema 20261216152539|197 → 20261216152539|197; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216152539|197, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 51s; 3 image+smoke+sidecar dir 202s; 2+3 wall time (parallel) 202s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 21s; 7 smoke 6s; total 230s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 37a65e2
# = stop orbit-agent orbit; install the 37a65e2 binary and its proxy copy; start; vm-health.conf.before-19574b6 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-37a65e2 /usr/local/bin/orbit
# Only for a data problem (work after 16:11 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-19574b6.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: 37a65e2, Merge branch 'huddles-cloudflare': huddles ring in DMs (Join, Decline, missed), and Add people also from outside the conversation (1 migration(s): 20261216152539_huddle_invites)

`deploy/fast-deploy.sh`, deploy id `20261216T154306Z-3128456`, log `/root/ops/deploy/runs/20261216T154306Z-37a65e2/deploy.log`. `main` 0e57d1a → 37a65e2 (39 files; areas: docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 6 changed + 11 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:37a65e2` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 146 ms (expected 1), schema now 20261216152539|197
Switch: snapshot `01a27f8a-b1e7-76c8-86c3-15e66c347f9f` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-37a65e2.sqlite`; schema 20261216131110|196 → 20261216152539|197; sidecar code unchanged; down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216152539|197, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 120s; 3 image+smoke+sidecar dir 334s; 2+3 wall time (parallel) 334s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 22s; 7 smoke 6s; total 367s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 0e57d1a
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261216152539_huddle_invites.sqlite.sql newest first; install the 0e57d1a binary and its proxy copy; start; vm-health.conf.before-37a65e2 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-0e57d1a /usr/local/bin/orbit
# Only for a data problem (work after 15:48 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-37a65e2.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: 0e57d1a, Merge branch 'mail-attachment-to-work': work_from_mail copies a mail attachment into the agent's private /work (no migration)

`deploy/fast-deploy.sh`, deploy id `20261216T151255Z-3110205`, log `/root/ops/deploy/runs/20261216T151255Z-0e57d1a/deploy.log`. `main` e515008 → 0e57d1a (14 files; areas: agent docs other server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:0e57d1a` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 38 ms (expected 0), schema now 20261216131110|196
Switch: snapshot `01a27f6d-3698-7a98-985e-842a686ded9e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-0e57d1a.sqlite`; schema 20261216131110|196 → 20261216131110|196; sidecar code swapped (old: `/opt/orbit-agent.before-0e57d1a`); down **26s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216131110|196, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 122s; 3 image+smoke+sidecar dir 216s; 2+3 wall time (parallel) 216s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 28s; 7 smoke 6s; total 252s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback e515008
# = stop orbit-agent orbit; install the e515008 binary and its proxy copy; /opt/orbit-agent.before-0e57d1a back; start; vm-health.conf.before-0e57d1a back. The binary line alone:
install -m 755 /usr/local/bin/orbit-e515008 /usr/local/bin/orbit
# Only for a data problem (work after 15:16 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-0e57d1a.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: e515008, Merge branch 'huddles-cloudflare': huddles, audio calls with optional camera and screen share through Cloudflare Realtime (1 migration(s): 20261216131110_huddles)

`deploy/fast-deploy.sh`, deploy id `20261216T145653Z-3084413`, log `/root/ops/deploy/runs/20261216T145653Z-e515008/deploy.log`. `main` 6bad95f → e515008 (65 files; areas: desktop docs js-deps migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 7 changed (the 49 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:e515008` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 68 ms (expected 1), schema now 20261216131110|196
Switch: snapshot `01a27f5f-a2cf-7760-88a3-81300cf62d39` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-e515008.sqlite`; schema 20261216112619|195 → 20261216131110|196; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216131110|196, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 115s; 3 image+smoke+sidecar dir 287s; 2+3 wall time (parallel) 287s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 20s; 7 smoke 6s; total 316s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 6bad95f
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261216131110_huddles.sqlite.sql newest first; install the 6bad95f binary and its proxy copy; start; vm-health.conf.before-e515008 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-6bad95f /usr/local/bin/orbit
# Only for a data problem (work after 15:01 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-e515008.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: 6bad95f, Merge branch 'chat-email-links': email addresses in messages are links (no migration)

`deploy/fast-deploy.sh`, deploy id `20261216T144818Z-3070867`, log `/root/ops/deploy/runs/20261216T144818Z-6bad95f/deploy.log`. `main` b4274fd → 6bad95f (14 files; areas: docs mobile packages web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:6bad95f` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 99 ms (expected 0), schema now 20261216112619|195
Switch: snapshot `01a27f5a-86fa-7ebe-9a41-85a651858f97` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-6bad95f.sqlite`; schema 20261216112619|195 → 20261216112619|195; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216112619|195, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 98s; 3 image+smoke+sidecar dir 469s; 2+3 wall time (parallel) 469s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 21s; 7 smoke 6s; total 497s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback b4274fd
# = stop orbit-agent orbit; install the b4274fd binary and its proxy copy; start; vm-health.conf.before-6bad95f back. The binary line alone:
install -m 755 /usr/local/bin/orbit-b4274fd /usr/local/bin/orbit
# Only for a data problem (work after 14:56 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-6bad95f.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: b4274fd, Merge branch 'code-cleanup': remove the Rust server, dead code and noise comments (no migration)

`deploy/fast-deploy.sh`, deploy id `20261216T143334Z-3032624`, log `/root/ops/deploy/runs/20261216T143334Z-b4274fd/deploy.log`. `main` 0138343 → b4274fd (1112 files; areas: agent desktop docs image mobile ops other packages server web).
Checks: go build; go vet + go test (SQLite) on all (go.mod/go.sum changed); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:b4274fd` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 140 ms (expected 0), schema now 20261216112619|195
Switch: snapshot `01a27f4c-2683-7950-8673-6bb79bbfddc2` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-b4274fd.sqlite`; schema 20261216112619|195 → 20261216112619|195; sidecar code swapped (old: `/opt/orbit-agent.before-b4274fd`); down **40s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216112619|195, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 337s; 3 image+smoke+sidecar dir 406s; 2+3 wall time (parallel) 406s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 43s; 7 smoke 6s; total 460s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 0138343
# = stop orbit-agent orbit; install the 0138343 binary and its proxy copy; /opt/orbit-agent.before-b4274fd back; start; vm-health.conf.before-b4274fd back. The binary line alone:
install -m 755 /usr/local/bin/orbit-0138343 /usr/local/bin/orbit
# Only for a data problem (work after 14:40 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-b4274fd.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: 0138343, Merge branch 'mailbox-cloudflare-rules': Orbit manages the Cloudflare routing rule of each mail address (1 migration(s): 20261216112619_mail_cloudflare_rules)

`deploy/fast-deploy.sh`, deploy id `20261216T115133Z-2919282`, log `/root/ops/deploy/runs/20261216T115133Z-0138343/deploy.log`. `main` 867d454 → 0138343 (24 files; areas: docs migrations migrations-postgres ops packages server web).
Checks: go build; go vet + go test (SQLite) on 6 changed + 25 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:0138343` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 94 ms (expected 1), schema now 20261216112619|195
Switch: snapshot `01a27eb2-ddce-7839-931e-220425d807d3` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-0138343.sqlite`; schema 20261215162600|194 → 20261216112619|195; sidecar code unchanged; down **25s**.
Smoke: web host ready, app host ready, revision = main, schema 20261216112619|195, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 84s; 3 image+smoke+sidecar dir 9s; 2+3 wall time (parallel) 84s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 29s; 7 smoke 5s; total 121s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 867d454
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261216112619_mail_cloudflare_rules.sqlite.sql newest first; install the 867d454 binary and its proxy copy; start; vm-health.conf.before-0138343 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-867d454 /usr/local/bin/orbit
# Only for a data problem (work after 11:53 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-0138343.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: 867d454, Merge branch 'handover-reply-place': handovers answer where the driver asked; agents can DM their driver (no migration)

`deploy/fast-deploy.sh`, deploy id `20261216T100905Z-2889907`, log `/root/ops/deploy/runs/20261216T100905Z-867d454/deploy.log`. `main` a561c53 → 867d454 (10 files; areas: agent docs server).
Checks: go build; go vet + go test (SQLite) on 2 changed + 1 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:867d454` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 40 ms (expected 0), schema now 20261215162600|194
Switch: snapshot `01a27e57-e857-7de8-b8c5-b355db2d55bd` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-867d454.sqlite`; schema 20261215162600|194 → 20261215162600|194; sidecar code swapped (old: `/opt/orbit-agent.before-867d454`); down **29s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215162600|194, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 124s; 3 image+smoke+sidecar dir 271s; 2+3 wall time (parallel) 271s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 31s; 7 smoke 6s; total 311s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback a561c53
# = stop orbit-agent orbit; install the a561c53 binary and its proxy copy; /opt/orbit-agent.before-867d454 back; start; vm-health.conf.before-867d454 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-a561c53 /usr/local/bin/orbit
# Only for a data problem (work after 10:13 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-867d454.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: a561c53, Merge pull request #2 from DaveDushi/feat/copyable-connection-ids: copyable connection, workspace and user IDs (no migration)

`deploy/fast-deploy.sh`, deploy id `20261216T095019Z-2879886`, log `/root/ops/deploy/runs/20261216T095019Z-a561c53/deploy.log`. `main` fb1cdb6 → a561c53 (15 files; areas: docs server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 2 direct dependents; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:a561c53` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 41 ms (expected 0), schema now 20261215162600|194
Switch: snapshot `01a27e45-d9bf-7092-8586-4738dc5d912a` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-a561c53.sqlite`; schema 20261215162600|194 → 20261215162600|194; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215162600|194, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 58s; 3 image+smoke+sidecar dir 215s; 2+3 wall time (parallel) 215s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 20s; 7 smoke 6s; total 243s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback fb1cdb6
# = stop orbit-agent orbit; install the fb1cdb6 binary and its proxy copy; start; vm-health.conf.before-a561c53 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-fb1cdb6 /usr/local/bin/orbit
# Only for a data problem (work after 09:53 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-a561c53.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 16, 2026 fast deploy: fb1cdb6, Merge branch 'iphone-multi-account': several accounts in the iPhone app, user_id in every push (upstream 6fdfc2be) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261216T090634Z-2858953`, log `/root/ops/deploy/runs/20261216T090634Z-fb1cdb6/deploy.log`. `main` 8582947 → fb1cdb6 (35 files; areas: docs mobile server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 1 direct dependents; web tsc 0, mobile tsc 1, agent tests 0. Image `orbit:fb1cdb6` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 58 ms (expected 0), schema now 20261215162600|194
Switch: snapshot `01a27e1e-a439-7144-8a6f-6aa6b1ece302` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-fb1cdb6.sqlite`; schema 20261215162600|194 → 20261215162600|194; sidecar code unchanged; down **26s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215162600|194, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 5s; 2 checks 135s; 3 image+smoke+sidecar dir 266s; 2+3 wall time (parallel) 266s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 28s; 7 smoke 6s; total 306s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 8582947
# = stop orbit-agent orbit; install the 8582947 binary and its proxy copy; start; vm-health.conf.before-fb1cdb6 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-8582947 /usr/local/bin/orbit
# Only for a data problem (work after 09:11 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-fb1cdb6.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 fast deploy: 8582947, Merge branch 'shipments-mailbox': mail triggers start a routine on each new mail of a mailbox (1 migration(s): 20261215162600_routine_mail_triggers)

`deploy/fast-deploy.sh`, deploy id `20261215T165855Z-2734075`, log `/root/ops/deploy/runs/20261215T165855Z-8582947/deploy.log`. `main` 887f863 → 8582947 (20 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 3 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:8582947` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 84 ms (expected 1), schema now 20261215162600|194
Switch: snapshot `01a27aa9-a760-7a93-aaa0-1a3c4554d015` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-8582947.sqlite`; schema 20261215134611|193 → 20261215162600|194; sidecar code swapped (old: `/opt/orbit-agent.before-8582947`); down **28s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215162600|194, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 140s; 3 image+smoke+sidecar dir 330s; 2+3 wall time (parallel) 330s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 31s; 7 smoke 6s; total 370s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 887f863
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261215162600_routine_mail_triggers.sqlite.sql newest first; install the 887f863 binary and its proxy copy; /opt/orbit-agent.before-8582947 back; start; vm-health.conf.before-8582947 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-887f863 /usr/local/bin/orbit
# Only for a data problem (work after 17:04 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-8582947.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 fast deploy: 887f863, Merge branch 'feedback-flow': admins are told when a member's suggestion waits for approval (inbox + push, menu count) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261215T164001Z-2724853`, log `/root/ops/deploy/runs/20261215T164002Z-887f863/deploy.log`. `main` 7e26b2d → 887f863 (26 files; areas: docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 19 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:887f863` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 44 ms (expected 0), schema now 20261215134611|193
Switch: snapshot `01a27a97-bb5b-7d94-b4f7-4519b15b558a` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-887f863.sqlite`; schema 20261215134611|193 → 20261215134611|193; sidecar code unchanged; down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215134611|193, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 137s; 3 image+smoke+sidecar dir 287s; 2+3 wall time (parallel) 287s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 6s; total 321s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 7e26b2d
# = stop orbit-agent orbit; install the 7e26b2d binary and its proxy copy; start; vm-health.conf.before-887f863 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-7e26b2d /usr/local/bin/orbit
# Only for a data problem (work after 16:44 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-887f863.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 fast deploy: 7e26b2d, Merge branch 'home-unread-mark-read': opening a Home inbox item marks it read (no migration)

`deploy/fast-deploy.sh`, deploy id `20261215T162744Z-2712378`, log `/root/ops/deploy/runs/20261215T162744Z-7e26b2d/deploy.log`. `main` d65fbde → 7e26b2d (10 files; areas: docs mobile server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 19 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:7e26b2d` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 67 ms (expected 0), schema now 20261215134611|193
Switch: snapshot `01a27a8d-d3db-7612-b4d7-8a77671cb425` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-7e26b2d.sqlite`; schema 20261215134611|193 → 20261215134611|193; sidecar code unchanged; down **32s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215134611|193, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 180s; 3 image+smoke+sidecar dir 377s; 2+3 wall time (parallel) 377s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 35s; 7 smoke 5s; total 420s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback d65fbde
# = stop orbit-agent orbit; install the d65fbde binary and its proxy copy; start; vm-health.conf.before-7e26b2d back. The binary line alone:
install -m 755 /usr/local/bin/orbit-d65fbde /usr/local/bin/orbit
# Only for a data problem (work after 16:34 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-7e26b2d.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 iPhone build 30: Expo SDK 58.1, Mail tab, read receipts, image editor, one search (TestFlight internal; server unchanged)

Built from `main` at `10070df4` (= production `d65fbde` + its record; coordinator Jean a249c63d; scheduled slot, day 15
allowance 8). Native changes since build 29 (`f3dcd1f4`): Expo SDK 58.1 / React Native 0.88.2 (upstream 41c8a339: expo
58.0.25 → 58.1.3, react-native 0.88.1 → 0.88.2, react-native-screens 4.30 → 4.31, expo-router and expo-web-browser 58.1,
small bumps of expo-file-system, -network, -notifications, -secure-store, -sharing, -status-bar). No new native module:
Mail uses react-native-webview (in since build 26), the image editor is an Expo DOM component, voice notes use expo-audio
(build 28). `app.json` unchanged; Info.plist has camera, photos, microphone and speech strings; entitlements unchanged
(app group + push). No prompt in the non-interactive build. Checks: `expo install --check` up to date, `expo-doctor`
20/20, mobile `tsc` clean, `bun test src` 479 pass / 0 fail, iOS bundle export OK (`--clear`, private TMPDIR). No device
check on the VM. EAS usage before: 7 of 15 iOS; after: 8 of 15, 0 cost.

Changes since build 29 (`f3dcd1f4`): Mail tab (mailboxes, folders, labels, search, swipe actions, threads with images,
compose/reply/forward, Send later; images load through the app host); chat read receipts in DMs (Sent, Delivered, Seen on
the latest own message; switch in Notifications); reply quote jumps to the original; image editor before send (crop,
rotate, draw, arrow, rectangle, text, blur); one search for everything (incl. voice notes and mail); Home start page;
right-to-left text in the docs editor; Profile → My suggestions (category, screenshot); agents: Always allow on every
approval, Never ask per agent, "Include my mail" on heartbeats, thread following ("Stop agent replies in this thread"),
agent browser preview in chat.

EAS build `e6b2ac65-1cae-4cac-b835-3019d8e4052f`, build number 30 (version 1.0.0, ~7 min). Submission
`e380c504-1109-4967-bfa4-373235cfbf16` (~12 min in the queue; eas.json restored, temporary `AuthKey.p8` deleted). ASC
build `54b372d0-efe2-4a8a-9748-8bad17a72678`: `VALID` ~2 min after, internal state `IN_BETA_TESTING`; "What to Test"
set. Scripts: `/root/ops/iphone-build30/`.

### December 15, 2026 fast deploy: d65fbde, Merge branch 'agent-thread-follow': agents follow chat threads (1 migration(s): 20261215134611_agent_thread_follows)

`deploy/fast-deploy.sh`, deploy id `20261215T140830Z-2678922`, log `/root/ops/deploy/runs/20261215T140830Z-d65fbde/deploy.log`. `main` be3f995 → d65fbde (28 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:d65fbde` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 88 ms (expected 1), schema now 20261215134611|193
Switch: snapshot `01a27a0c-d237-748d-8f38-9375d111f4a1` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-d65fbde.sqlite`; schema 20261215123748|192 → 20261215134611|193; sidecar code swapped (old: `/opt/orbit-agent.before-d65fbde`); down **27s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215134611|193, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 141s; 3 image+smoke+sidecar dir 277s; 2+3 wall time (parallel) 277s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 30s; 7 smoke 6s; total 315s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback be3f995
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261215134611_agent_thread_follows.sqlite.sql newest first; install the be3f995 binary and its proxy copy; /opt/orbit-agent.before-d65fbde back; start; vm-health.conf.before-d65fbde back. The binary line alone:
install -m 755 /usr/local/bin/orbit-be3f995 /usr/local/bin/orbit
# Only for a data problem (work after 14:13 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-d65fbde.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 fast deploy: be3f995, Merge branch 'mail-images-look': golden empty document (1 migration(s): 20261215123748_mail_ask_before_images)

`deploy/fast-deploy.sh`, deploy id `20261215T131543Z-2651751`, log `/root/ops/deploy/runs/20261215T131543Z-be3f995/deploy.log`. `main` b352584 → be3f995 (37 files; areas: docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 8 changed (the 66 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:be3f995` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 57 ms (expected 1), schema now 20261215123748|192
Switch: snapshot `01a279dd-a748-7ca8-a2e1-458d0d8f5957` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-be3f995.sqlite`; schema 20261215120346|191 → 20261215123748|192; sidecar code unchanged; down **24s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215123748|192, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 155s; 3 image+smoke+sidecar dir 351s; 2+3 wall time (parallel) 351s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 26s; 7 smoke 6s; total 387s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback b352584
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261215123748_mail_ask_before_images.sqlite.sql newest first; install the b352584 binary and its proxy copy; start; vm-health.conf.before-be3f995 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-b352584 /usr/local/bin/orbit
# Only for a data problem (work after 13:21 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-be3f995.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 fast deploy: b352584, Merge branch 'agent-mail-attachments': agents attach files to mail drafts and sends (1 migration(s): 20261215120346_agent_mail_attach)

`deploy/fast-deploy.sh`, deploy id `20261215T121137Z-2603596`, log `/root/ops/deploy/runs/20261215T121137Z-b352584/deploy.log`. `main` e7b2834 → b352584 (20 files; areas: agent docs migrations migrations-postgres ops server).
Checks: go build; go vet + go test (SQLite) on 3 changed + 14 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:b352584` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 61 ms (expected 1), schema now 20261215120346|191
Switch: snapshot `01a279a2-691e-7090-80f7-1a1fdadc1b96` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-b352584.sqlite`; schema 20261215110647|190 → 20261215120346|191; sidecar code swapped (old: `/opt/orbit-agent.before-b352584`); down **26s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215120346|191, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 191s; 3 image+smoke+sidecar dir 315s; 2+3 wall time (parallel) 315s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 28s; 7 smoke 6s; total 353s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback e7b2834
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261215120346_agent_mail_attach.sqlite.sql newest first; install the e7b2834 binary and its proxy copy; /opt/orbit-agent.before-b352584 back; start; vm-health.conf.before-b352584 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-e7b2834 /usr/local/bin/orbit
# Only for a data problem (work after 12:16 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-b352584.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 fast deploy: e7b2834, Merge branch 'integration-risk-override': Always allow for every approval, Never ask per agent (1 migration(s): 20261215110647_approvals_always_allow_risky)

`deploy/fast-deploy.sh`, deploy id `20261215T113455Z-2582620`, log `/root/ops/deploy/runs/20261215T113455Z-e7b2834/deploy.log`. `main` e8cfb85 → e7b2834 (46 files; areas: agent desktop docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 3 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:e7b2834` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 154 ms (expected 1), schema now 20261215110647|190
Switch: snapshot `01a27980-d367-7dda-b776-9b6cd1d46c8e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-e7b2834.sqlite`; schema 20261215094157|189 → 20261215110647|190; sidecar code swapped (old: `/opt/orbit-agent.before-e7b2834`); down **27s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215110647|190, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 172s; 3 image+smoke+sidecar dir 315s; 2+3 wall time (parallel) 315s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 29s; 7 smoke 6s; total 355s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback e8cfb85
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261215110647_approvals_always_allow_risky.sqlite.sql newest first; install the e8cfb85 binary and its proxy copy; /opt/orbit-agent.before-e7b2834 back; start; vm-health.conf.before-e7b2834 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-e8cfb85 /usr/local/bin/orbit
# Only for a data problem (work after 11:40 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-e7b2834.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 fast deploy: e8cfb85, Merge branch 'external-agent-voice-notes': external agents get voice notes as transcripts (no migration)

`deploy/fast-deploy.sh`, deploy id `20261215T111118Z-2557453`, log `/root/ops/deploy/runs/20261215T111119Z-e8cfb85/deploy.log`. `main` cc4ef3d → e8cfb85 (7 files; areas: docs server).
Checks: go build; go vet + go test (SQLite) on 2 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:e8cfb85` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 50 ms (expected 0), schema now 20261215094157|189
Switch: snapshot `01a2796a-94db-7c63-ad2c-e8eceedb6588` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-e8cfb85.sqlite`; schema 20261215094157|189 → 20261215094157|189; sidecar code unchanged; down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215094157|189, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 131s; 3 image+smoke+sidecar dir 274s; 2+3 wall time (parallel) 274s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 5s; total 307s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback cc4ef3d
# = stop orbit-agent orbit; install the cc4ef3d binary and its proxy copy; start; vm-health.conf.before-e8cfb85 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-cc4ef3d /usr/local/bin/orbit
# Only for a data problem (work after 11:15 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-e8cfb85.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 fast deploy: cc4ef3d, Merge branch 'pa-mail-checks': the PAs check mail (Donna personal, Nora shared to readers only) (1 migration(s): 20261215094157_pa_mail_checks)

`deploy/fast-deploy.sh`, deploy id `20261215T101441Z-2540802`, log `/root/ops/deploy/runs/20261215T101441Z-cc4ef3d/deploy.log`. `main` 945378b → cc4ef3d (27 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 5 changed + 12 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:cc4ef3d` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 97 ms (expected 1), schema now 20261215094157|189
Switch: snapshot `01a27936-ea7b-7b67-9a53-c9abd29e6f7c` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-cc4ef3d.sqlite`; schema 20261214193116|188 → 20261215094157|189; sidecar code swapped (old: `/opt/orbit-agent.before-cc4ef3d`); down **28s**.
Smoke: web host ready, app host ready, revision = main, schema 20261215094157|189, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 140s; 3 image+smoke+sidecar dir 287s; 2+3 wall time (parallel) 287s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 30s; 7 smoke 6s; total 326s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 945378b
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261215094157_pa_mail_checks.sqlite.sql newest first; install the 945378b binary and its proxy copy; /opt/orbit-agent.before-cc4ef3d back; start; vm-health.conf.before-cc4ef3d back. The binary line alone:
install -m 755 /usr/local/bin/orbit-945378b /usr/local/bin/orbit
# Only for a data problem (work after 10:19 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-cc4ef3d.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 15, 2026 fast deploy: 945378b, Merge branch 'desktop-browser': browser switches always on (desktop 0.1.23) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261215T095313Z-2522351`, log `/root/ops/deploy/runs/20261215T095313Z-945378b/deploy.log`. `main` 63a2202 → 945378b (14 files; areas: desktop docs server web).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:945378b` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 76 ms (expected 0), schema now 20261214193116|188
Switch: snapshot `01a27923-c77d-768f-9b9a-627d64a79085` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-945378b.sqlite`; schema 20261214193116|188 → 20261214193116|188; sidecar code unchanged; down **31s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214193116|188, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 163s; 3 image+smoke+sidecar dir 319s; 2+3 wall time (parallel) 319s; 4 online database copy 1s; 5 migration dry run 1s; 6 switch 33s; 7 smoke 5s; total 362s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 63a2202
# = stop orbit-agent orbit; install the 63a2202 binary and its proxy copy; start; vm-health.conf.before-945378b back. The binary line alone:
install -m 755 /usr/local/bin/orbit-63a2202 /usr/local/bin/orbit
# Only for a data problem (work after 09:58 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-945378b.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 63a2202, Merge branch 'chat-read-receipts': the read receipt mark only on your latest message (no migration)

`deploy/fast-deploy.sh`, deploy id `20261214T202627Z-2412374`, log `/root/ops/deploy/runs/20261214T202628Z-63a2202/deploy.log`. `main` 24e2f09 → 63a2202 (11 files; areas: docs mobile packages web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:63a2202` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 55 ms (expected 0), schema now 20261214193116|188
Switch: snapshot `01a2763f-98ca-7365-a5d1-62edef730ab2` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-63a2202.sqlite`; schema 20261214193116|188 → 20261214193116|188; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214193116|188, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 59s; 3 image+smoke+sidecar dir 219s; 2+3 wall time (parallel) 219s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 22s; 7 smoke 6s; total 249s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 24e2f09
# = stop orbit-agent orbit; install the 24e2f09 binary and its proxy copy; start; vm-health.conf.before-63a2202 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-24e2f09 /usr/local/bin/orbit
# Only for a data problem (work after 20:30 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-63a2202.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 24e2f09, Merge branch 'chat-read-receipts': read receipts in DMs and group DMs (Sent, Delivered, Seen) (1 migration(s): 20261214193116_chat_read_receipts)

`deploy/fast-deploy.sh`, deploy id `20261214T200622Z-2403570`, log `/root/ops/deploy/runs/20261214T200622Z-24e2f09/deploy.log`. `main` da7c52e → 24e2f09 (41 files; areas: docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 4 changed + 12 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:24e2f09` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 165 ms (expected 1), schema now 20261214193116|188
Switch: snapshot `01a2762e-1b9f-7894-82ce-57c42c2ce394` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-24e2f09.sqlite`; schema 20261214162718|187 → 20261214193116|188; sidecar code unchanged; down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214193116|188, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 120s; 3 image+smoke+sidecar dir 276s; 2+3 wall time (parallel) 276s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 22s; 7 smoke 6s; total 308s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback da7c52e
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261214193116_chat_read_receipts.sqlite.sql newest first; install the da7c52e binary and its proxy copy; start; vm-health.conf.before-24e2f09 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-da7c52e /usr/local/bin/orbit
# Only for a data problem (work after 20:11 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-24e2f09.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: da7c52e, Merge branch 'desktop-browser': the browser inside Orbit's content area (desktop 0.1.22) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261214T172418Z-2364275`, log `/root/ops/deploy/runs/20261214T172418Z-da7c52e/deploy.log`. `main` 7aac449 → da7c52e (19 files; areas: desktop docs web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:da7c52e` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 47 ms (expected 0), schema now 20261214162718|187
Switch: snapshot `01a27599-4047-7562-b5be-fd443017c8ed` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-da7c52e.sqlite`; schema 20261214162718|187 → 20261214162718|187; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214162718|187, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 86s; 3 image+smoke+sidecar dir 248s; 2+3 wall time (parallel) 248s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 21s; 7 smoke 5s; total 275s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 7aac449
# = stop orbit-agent orbit; install the 7aac449 binary and its proxy copy; start; vm-health.conf.before-da7c52e back. The binary line alone:
install -m 755 /usr/local/bin/orbit-7aac449 /usr/local/bin/orbit
# Only for a data problem (work after 17:28 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-da7c52e.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 7aac449, Merge branch 'desktop-browser': agent browser round 4, unattended read-only routines (desktop 0.1.21) (1 migration(s): 20261214162718_agent_routine_browser_grants)

`deploy/fast-deploy.sh`, deploy id `20261214T165017Z-2339933`, log `/root/ops/deploy/runs/20261214T165017Z-7aac449/deploy.log`. `main` 2b9977e → 7aac449 (20 files; areas: desktop docs migrations migrations-postgres ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:7aac449` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 50 ms (expected 1), schema now 20261214162718|187
Switch: snapshot `01a2757a-9b6c-7b07-9f0e-d5253e027ef3` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-7aac449.sqlite`; schema 20261214155442|186 → 20261214162718|187; sidecar code unchanged; down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214162718|187, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 148s; 3 image+smoke+sidecar dir 279s; 2+3 wall time (parallel) 279s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 5s; total 310s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 2b9977e
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261214162718_agent_routine_browser_grants.sqlite.sql newest first; install the 2b9977e binary and its proxy copy; start; vm-health.conf.before-7aac449 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-2b9977e /usr/local/bin/orbit
# Only for a data problem (work after 16:54 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-7aac449.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 2b9977e, Merge branch 'desktop-browser': agent browser round 3, network data and eval (desktop 0.1.20) (1 migration(s): 20261214155442_agent_browser_read_data)

`deploy/fast-deploy.sh`, deploy id `20261214T161957Z-2315110`, log `/root/ops/deploy/runs/20261214T161957Z-2b9977e/deploy.log`. `main` 286492e → 2b9977e (24 files; areas: agent desktop docs migrations migrations-postgres ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:2b9977e` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 138 ms (expected 1), schema now 20261214155442|186
Switch: snapshot `01a2755f-4930-7b6a-bb6c-cacb52f75a66` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-2b9977e.sqlite`; schema 20261214113531|185 → 20261214155442|186; sidecar code swapped (old: `/opt/orbit-agent.before-2b9977e`); down **26s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214155442|186, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 166s; 3 image+smoke+sidecar dir 307s; 2+3 wall time (parallel) 307s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 29s; 7 smoke 5s; total 345s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 286492e
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261214155442_agent_browser_read_data.sqlite.sql newest first; install the 286492e binary and its proxy copy; /opt/orbit-agent.before-2b9977e back; start; vm-health.conf.before-2b9977e back. The binary line alone:
install -m 755 /usr/local/bin/orbit-286492e /usr/local/bin/orbit
# Only for a data problem (work after 16:25 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-2b9977e.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 286492e, Merge branch 'desktop-browser': agent browser round 2, tables (desktop 0.1.19) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261214T155353Z-2288854`, log `/root/ops/deploy/runs/20261214T155353Z-286492e/deploy.log`. `main` ec7e909 → 286492e (17 files; areas: agent desktop docs server web).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 1, mobile tsc 0, agent tests 1. Image `orbit:286492e` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 43 ms (expected 0), schema now 20261214113531|185
Switch: snapshot `01a27546-f86f-74f9-9403-53231fa20302` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-286492e.sqlite`; schema 20261214113531|185 → 20261214113531|185; sidecar code swapped (old: `/opt/orbit-agent.before-286492e`); down **25s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214113531|185, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 143s; 3 image+smoke+sidecar dir 277s; 2+3 wall time (parallel) 277s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 27s; 7 smoke 6s; total 314s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback ec7e909
# = stop orbit-agent orbit; install the ec7e909 binary and its proxy copy; /opt/orbit-agent.before-286492e back; start; vm-health.conf.before-286492e back. The binary line alone:
install -m 755 /usr/local/bin/orbit-ec7e909 /usr/local/bin/orbit
# Only for a data problem (work after 15:58 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-286492e.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: ec7e909, style: gofmt agent/browser.go (no migration)

`deploy/fast-deploy.sh`, deploy id `20261214T153920Z-2280345`, log `/root/ops/deploy/runs/20261214T153921Z-ec7e909/deploy.log`. `main` f669c84 → ec7e909 (22 files; areas: agent desktop docs server web).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 1, mobile tsc 0, agent tests 1. Image `orbit:ec7e909` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 48 ms (expected 0), schema now 20261214113531|185
Switch: snapshot `01a27537-555d-72de-a784-091d1a33b7fa` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-ec7e909.sqlite`; schema 20261214113531|185 → 20261214113531|185; sidecar code swapped (old: `/opt/orbit-agent.before-ec7e909`); down **24s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214113531|185, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 125s; 3 image+smoke+sidecar dir 17s; 2+3 wall time (parallel) 125s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 27s; 7 smoke 5s; total 161s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback f669c84
# = stop orbit-agent orbit; install the f669c84 binary and its proxy copy; /opt/orbit-agent.before-ec7e909 back; start; vm-health.conf.before-ec7e909 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-f669c84 /usr/local/bin/orbit
# Only for a data problem (work after 15:41 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-ec7e909.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: f669c84, Merge branch 'desktop-browser': toast hover fix, desktop 0.1.17 (no migration)

`deploy/fast-deploy.sh`, deploy id `20261214T142659Z-2216542`, log `/root/ops/deploy/runs/20261214T142659Z-f669c84/deploy.log`. `main` c166dcd → f669c84 (15 files; areas: desktop docs web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:f669c84` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 46 ms (expected 0), schema now 20261214113531|185
Switch: snapshot `01a274f6-e6a3-793c-a226-5a316e2fa1d0` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-f669c84.sqlite`; schema 20261214113531|185 → 20261214113531|185; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214113531|185, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 83s; 3 image+smoke+sidecar dir 247s; 2+3 wall time (parallel) 247s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 21s; 7 smoke 6s; total 275s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback c166dcd
# = stop orbit-agent orbit; install the c166dcd binary and its proxy copy; start; vm-health.conf.before-f669c84 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-c166dcd /usr/local/bin/orbit
# Only for a data problem (work after 14:31 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-f669c84.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: c166dcd, Merge branch 'desktop-browser': desktop 0.1.15 (saved passwords with agent protections, compact browser preview, hideable panel, no more chromewebdata) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261214T123916Z-2180143`, log `/root/ops/deploy/runs/20261214T123916Z-c166dcd/deploy.log`. `main` 7e54da0 → c166dcd (24 files; areas: agent desktop docs mobile packages web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:c166dcd` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 63 ms (expected 0), schema now 20261214113531|185
Switch: snapshot `01a27494-a787-7985-b3ac-5c4a6b43b4ac` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-c166dcd.sqlite`; schema 20261214113531|185 → 20261214113531|185; sidecar code swapped (old: `/opt/orbit-agent.before-c166dcd`); down **23s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214113531|185, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 133s; 3 image+smoke+sidecar dir 271s; 2+3 wall time (parallel) 271s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 25s; 7 smoke 6s; total 303s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 7e54da0
# = stop orbit-agent orbit; install the 7e54da0 binary and its proxy copy; /opt/orbit-agent.before-c166dcd back; start; vm-health.conf.before-c166dcd back. The binary line alone:
install -m 755 /usr/local/bin/orbit-7e54da0 /usr/local/bin/orbit
# Only for a data problem (work after 12:43 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-c166dcd.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 7e54da0, Merge branch 'desktop-browser': apps as bookmarks, apps in the desktop browser panel, desktop 0.1.14 (migration 20261214113531) (1 migration(s): 20261214113531_app_bookmarks)

`deploy/fast-deploy.sh`, deploy id `20261214T120304Z-2154227`, log `/root/ops/deploy/runs/20261214T120304Z-7e54da0/deploy.log`. `main` 7807bbc → 7e54da0 (40 files; areas: agent desktop docs migrations migrations-postgres ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:7e54da0` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 79 ms (expected 1), schema now 20261214113531|185
Switch: snapshot `01a27474-06e1-7c90-9b61-f10d997b5d6e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-7e54da0.sqlite`; schema 20261214103800|184 → 20261214113531|185; sidecar code swapped (old: `/opt/orbit-agent.before-7e54da0`); down **23s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214113531|185, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 170s; 3 image+smoke+sidecar dir 301s; 2+3 wall time (parallel) 301s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 25s; 7 smoke 6s; total 337s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 7807bbc
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261214113531_app_bookmarks.sqlite.sql newest first; install the 7807bbc binary and its proxy copy; /opt/orbit-agent.before-7e54da0 back; start; vm-health.conf.before-7e54da0 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-7807bbc /usr/local/bin/orbit
# Only for a data problem (work after 12:08 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-7e54da0.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 7807bbc, Merge branch 'desktop-browser': agents use the driver's Orbit desktop browser, desktop 0.1.13 (migration 20261214103800) (1 migration(s): 20261214103800_agent_browser_sites)

`deploy/fast-deploy.sh`, deploy id `20261214T112137Z-2125471`, log `/root/ops/deploy/runs/20261214T112137Z-7807bbc/deploy.log`. `main` 5da53a1 → 7807bbc (56 files; areas: agent desktop docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed (the 50 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:7807bbc` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 48 ms (expected 1), schema now 20261214103800|184
Switch: snapshot `01a2744e-1b07-7572-a821-f07724a6f3da` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-7807bbc.sqlite`; schema 20261214093952|183 → 20261214103800|184; sidecar code swapped (old: `/opt/orbit-agent.before-7807bbc`); down **24s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214103800|184, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 145s; 3 image+smoke+sidecar dir 304s; 2+3 wall time (parallel) 304s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 26s; 7 smoke 6s; total 340s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 5da53a1
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261214103800_agent_browser_sites.sqlite.sql newest first; install the 5da53a1 binary and its proxy copy; /opt/orbit-agent.before-7807bbc back; start; vm-health.conf.before-7807bbc back. The binary line alone:
install -m 755 /usr/local/bin/orbit-5da53a1 /usr/local/bin/orbit
# Only for a data problem (work after 11:26 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-7807bbc.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 5da53a1, Merge branch 'feedback-flow': members suggest changes with approval, screenshots, categories, author notices; CLI works next to a serving Orbit (migration 20261214093952) (1 migration(s): 20261214093952_improvement_feedback_flow)

`deploy/fast-deploy.sh`, deploy id `20261214T102004Z-2103234`, log `/root/ops/deploy/runs/20261214T102004Z-5da53a1/deploy.log`. `main` ec6d06f → 5da53a1 (52 files; areas: docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 8 changed (the 72 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:5da53a1` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 97 ms (expected 1), schema now 20261214093952|183
Switch: snapshot `01a27414-fc46-7df4-9f16-78bde784f8fd` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-5da53a1.sqlite`; schema 20261214091623|182 → 20261214093952|183; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214093952|183, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 85s; 3 image+smoke+sidecar dir 252s; 2+3 wall time (parallel) 252s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 20s; 7 smoke 6s; total 283s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback ec6d06f
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261214093952_improvement_feedback_flow.sqlite.sql newest first; install the ec6d06f binary and its proxy copy; start; vm-health.conf.before-5da53a1 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-ec6d06f /usr/local/bin/orbit
# Only for a data problem (work after 10:24 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-5da53a1.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: ec6d06f, Merge branch 'chat-reply-jump-image-annotate': reply quote jumps to the original (iPhone + web), image editor before send (no migration)

`deploy/fast-deploy.sh`, deploy id `20261214T100944Z-2099451`, log `/root/ops/deploy/runs/20261214T100944Z-ec6d06f/deploy.log`. `main` 091840c → ec6d06f (22 files; areas: docs mobile packages web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:ec6d06f` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 38 ms (expected 0), schema now 20261214091623|182
Switch: snapshot `01a2740a-d988-7144-8580-24d9642677c0` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-ec6d06f.sqlite`; schema 20261214091623|182 → 20261214091623|182; sidecar code unchanged; down **17s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214091623|182, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 57s; 3 image+smoke+sidecar dir 212s; 2+3 wall time (parallel) 212s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 19s; 7 smoke 5s; total 237s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 091840c
# = stop orbit-agent orbit; install the 091840c binary and its proxy copy; start; vm-health.conf.before-ec6d06f back. The binary line alone:
install -m 755 /usr/local/bin/orbit-091840c /usr/local/bin/orbit
# Only for a data problem (work after 10:13 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-ec6d06f.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 091840c, Merge branch 'ask-bar-overlap': the Ask bar no longer covers page ends, composers or action bars (no migration)

`deploy/fast-deploy.sh`, deploy id `20261214T095755Z-2092960`, log `/root/ops/deploy/runs/20261214T095755Z-091840c/deploy.log`. `main` 35bb424 → 091840c (46 files; areas: desktop docs web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:091840c` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 57 ms (expected 0), schema now 20261214091623|182
Switch: snapshot `01a27400-6955-7e91-bcf2-bac9f66d5ff0` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-091840c.sqlite`; schema 20261214091623|182 → 20261214091623|182; sidecar code unchanged; down **17s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214091623|182, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 60s; 3 image+smoke+sidecar dir 237s; 2+3 wall time (parallel) 237s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 19s; 7 smoke 6s; total 263s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 35bb424
# = stop orbit-agent orbit; install the 35bb424 binary and its proxy copy; start; vm-health.conf.before-091840c back. The binary line alone:
install -m 755 /usr/local/bin/orbit-35bb424 /usr/local/bin/orbit
# Only for a data problem (work after 10:01 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-091840c.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 35bb424, Merge branch 'mcp-oauth-refresh-loop': MCP OAuth refresh lease, retries and the server's real error (migration 20261214091623) (1 migration(s): 20261214091623_agent_integration_refresh_state)

`deploy/fast-deploy.sh`, deploy id `20261214T093559Z-2076327`, log `/root/ops/deploy/runs/20261214T093559Z-35bb424/deploy.log`. `main` 60678f6 → 35bb424 (13 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 4 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:35bb424` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 82 ms (expected 1), schema now 20261214091623|182
Switch: snapshot `01a273ed-5cf3-7e98-94f1-d4a55c95995e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-35bb424.sqlite`; schema 20261214074332|181 → 20261214091623|182; sidecar code swapped (old: `/opt/orbit-agent.before-35bb424`); down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214091623|182, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 153s; 3 image+smoke+sidecar dir 300s; 2+3 wall time (parallel) 300s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 25s; 7 smoke 6s; total 336s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 60678f6
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261214091623_agent_integration_refresh_state.sqlite.sql newest first; install the 60678f6 binary and its proxy copy; /opt/orbit-agent.before-35bb424 back; start; vm-health.conf.before-35bb424 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-60678f6 /usr/local/bin/orbit
# Only for a data problem (work after 09:41 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-35bb424.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 60678f6, Merge branch 'upstream-1214-search': SMTP test listener fix (flaky connection reset) (1 migration(s): 20261214074332_search_indexes)

`deploy/fast-deploy.sh`, deploy id `20261214T085826Z-2044241`, log `/root/ops/deploy/runs/20261214T085826Z-60678f6/deploy.log`. `main` 9a8727e → 60678f6 (135 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on all (go.mod/go.sum changed); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:60678f6` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 57 ms (expected 1), schema now 20261214074332|181
Switch: snapshot `01a273c8-d8e3-774c-8d87-903cc08d4ee8` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-60678f6.sqlite`; schema 20261214074023|180 → 20261214074332|181; sidecar code swapped (old: `/opt/orbit-agent.before-60678f6`); down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214074332|181, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 163s; 3 image+smoke+sidecar dir 20s; 2+3 wall time (parallel) 163s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 6s; total 194s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 9a8727e
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261214074332_search_indexes.sqlite.sql newest first; install the 9a8727e binary and its proxy copy; /opt/orbit-agent.before-60678f6 back; start; vm-health.conf.before-60678f6 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-9a8727e /usr/local/bin/orbit
# Only for a data problem (work after 09:01 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-60678f6.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 9a8727e, Merge branch 'upstream-1214-batch': Home columns + start page (upstream 5de2f9fe, migration 20261214074023), Docs import + RTL + justify (upstream af12e7d9, 928c5e11), MCP image tools (upstream e925d126), Expo 58.1 / RN 0.88.2 (upstream 41c8a339) (1 migration(s): 20261214074023_home_layout_columns_start_page)

`deploy/fast-deploy.sh`, deploy id `20261214T080029Z-2002887`, log `/root/ops/deploy/runs/20261214T080029Z-9a8727e/deploy.log`. `main` 4778107 → 9a8727e (83 files; areas: docs js-deps migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 9 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:9a8727e` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 105 ms (expected 1), schema now 20261214074023|180
Switch: snapshot `01a273a3-ae56-7a8a-b7e1-66af0a062fba` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-9a8727e.sqlite`; schema 20261213114121|179 → 20261214074023|180; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261214074023|180, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 6s; 2 checks 102s; 3 image+smoke+sidecar dir 1199s; 2+3 wall time (parallel) 1199s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 21s; 7 smoke 6s; total 1233s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 4778107
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261214074023_home_layout_columns_start_page.sqlite.sql newest first; install the 4778107 binary and its proxy copy; start; vm-health.conf.before-9a8727e back. The binary line alone:
install -m 755 /usr/local/bin/orbit-4778107 /usr/local/bin/orbit
# Only for a data problem (work after 08:20 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-9a8727e.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 14, 2026 fast deploy: 4778107, Merge branch 'upstream-1214-bottombar': pad mobile dock above Android gesture bar (upstream 532ac66e) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261214T060128Z-1972291`, log `/root/ops/deploy/runs/20261214T060128Z-4778107/deploy.log`. `main` 8078dd0 → 4778107 (4 files; areas: docs web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:4778107` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 49 ms (expected 0), schema now 20261213114121|179
Switch: snapshot `01a27327-803b-7c28-bae6-cdef14edc8aa` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-4778107.sqlite`; schema 20261213114121|179 → 20261213114121|179; sidecar code unchanged; down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261213114121|179, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 56s; 3 image+smoke+sidecar dir 209s; 2+3 wall time (parallel) 209s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 6s; total 239s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 8078dd0
# = stop orbit-agent orbit; install the 8078dd0 binary and its proxy copy; start; vm-health.conf.before-4778107 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-8078dd0 /usr/local/bin/orbit
# Only for a data problem (work after 06:04 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-4778107.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 13, 2026 iPhone build 29: swipe to reply, agent mail_send, routine triggers, full app access (TestFlight internal; server unchanged)

Built from `main` at `f3dcd1f4` (= production `8078dd0` + its record; coordinator Jean a249c63d; scheduled slot, day 13
allowance 7). No native change since build 28 (`2c5a1e23`): `package.json` and `app.json` unchanged; swipe to reply uses
React Native `PanResponder` + `Animated` (no gesture-handler or reanimated). No prompt in the non-interactive build.
Checks: mobile `tsc` clean, `bun test src` 441 pass / 0 fail, iOS bundle export OK (`--clear`). No device check on the
VM. EAS usage before: 6 of 15 iOS; after: 7 of 15, 0 cost.

Changes since build 28 (`2c5a1e23`): swipe a chat message left to reply, keyboard opens at once (also after Reply/Edit in
the menu; tables still scroll sideways); agent `mail_send` approval card shows the whole email, "Always allow" per exact
recipient; Settings → Agentic → Routines: Triggers per routine (Shopify, HMAC, token webhooks) and an Event badge on event
runs; Agents: "Full app access" switch and badge; Notifications: new mail for mailbox readers; docs databases load rows a
page at a time with "Show more".

EAS build `ac259a33-dc7c-4d46-8d88-f90abbf48b5e`, build number 29 (version 1.0.0, ~7 min). Submission
`cfe46bf1-df10-440a-b700-617e5bad97b8` (~1 min in the queue; eas.json restored, temporary `AuthKey.p8` deleted). ASC
build `da40fa45-220b-434c-91d3-b394fb961aae`: `VALID` ~3 min after, internal state `IN_BETA_TESTING`; "What to Test" set.
Scripts: `/root/ops/iphone-build29/` (new ASC helper `asc.mjs` there; the b14 one is gone).

### December 13, 2026 fast deploy: 8078dd0, Merge branch 'upstream-1213-export-fix': fast-deploy maps testdata changes to their package (1 migration(s): 20261213114121_mail_inline_attachments)

`deploy/fast-deploy.sh`, deploy id `20261213T120150Z-1842657`, log `/root/ops/deploy/runs/20261213T120150Z-8078dd0/deploy.log`. `main` c21c76f → 8078dd0 (25 files; areas: docs migrations migrations-postgres mobile ops server).
Checks: go build; go vet + go test (SQLite) on 3 changed + 17 direct dependents; web tsc 0, mobile tsc 1, agent tests 0. Image `orbit:8078dd0` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 53 ms (expected 1), schema now 20261213114121|179
Switch: snapshot `01a26f4b-11ba-73b5-9ce2-8b3d220c371c` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-8078dd0.sqlite`; schema 20261211120413|178 → 20261213114121|179; sidecar code unchanged; down **17s**.
Smoke: web host ready, app host ready, revision = main, schema 20261213114121|179, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 66s; 3 image+smoke+sidecar dir 204s; 2+3 wall time (parallel) 204s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 20s; 7 smoke 6s; total 235s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback c21c76f
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261213114121_mail_inline_attachments.sqlite.sql newest first; install the c21c76f binary and its proxy copy; start; vm-health.conf.before-8078dd0 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-c21c76f /usr/local/bin/orbit
# Only for a data problem (work after 12:05 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-8078dd0.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 13, 2026 fast deploy: c21c76f, Merge branch 'upstream-1213-export-fix': export gives each page after a database its own .blocknote.json (upstream cb1cf34f) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261213T060221Z-1794413`, log `/root/ops/deploy/runs/20261213T060221Z-c21c76f/deploy.log`. `main` 95a848f → c21c76f (6 files; areas: docs ops server).
Checks: go build; go vet + go test (SQLite) on 2 changed + 4 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:c21c76f` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 40 ms (expected 0), schema now 20261211120413|178
Switch: snapshot `01a26e01-b24c-76be-9e1f-be47d3037549` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-c21c76f.sqlite`; schema 20261211120413|178 → 20261211120413|178; sidecar code unchanged; down **15s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211120413|178, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 31s; 3 image+smoke+sidecar dir 188s; 2+3 wall time (parallel) 188s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 18s; 7 smoke 6s; total 216s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 95a848f
# = stop orbit-agent orbit; install the 95a848f binary and its proxy copy; start; vm-health.conf.before-c21c76f back. The binary line alone:
install -m 755 /usr/local/bin/orbit-95a848f /usr/local/bin/orbit
# Only for a data problem (work after 06:05 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-c21c76f.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 12, 2026 fast deploy: 95a848f, Merge branch 'model-gpt-6-3-astra': Pi 1.10.0 (GPT-6.3 Astra) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261212T164405Z-1697839`, log `/root/ops/deploy/runs/20261212T164405Z-95a848f/deploy.log`. `main` 4cef4c0 → 95a848f (10 files; areas: agent docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:95a848f` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 46 ms (expected 0), schema now 20261211120413|178
Switch: snapshot `01a26b27-263d-7a22-8be2-8a241457e233` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-95a848f.sqlite`; schema 20261211120413|178 → 20261211120413|178; sidecar code swapped (old: `/opt/orbit-agent.before-95a848f`); down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211120413|178, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 118s; 3 image+smoke+sidecar dir 209s; 2+3 wall time (parallel) 209s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 22s; 7 smoke 6s; total 239s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 4cef4c0
# = stop orbit-agent orbit; install the 4cef4c0 binary and its proxy copy; /opt/orbit-agent.before-95a848f back; start; vm-health.conf.before-95a848f back. The binary line alone:
install -m 755 /usr/local/bin/orbit-4cef4c0 /usr/local/bin/orbit
# Only for a data problem (work after 16:47 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-95a848f.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 11, 2026 fast deploy: 4cef4c0, Merge branch 'workspace-signature-styles': safe styles in mail HTML and the workspace signature (1 migration(s): 20261211120413_mail_workspace_signatures)

`deploy/fast-deploy.sh`, deploy id `20261211T124840Z-1501720`, log `/root/ops/deploy/runs/20261211T124840Z-4cef4c0/deploy.log`. `main` 5420a45 → 4cef4c0 (40 files; areas: docs migrations migrations-postgres ops packages server web).
Checks: go build; go vet + go test (SQLite) on 5 changed + 16 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:4cef4c0` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 78 ms (expected 1), schema now 20261211120413|178
Switch: snapshot `01a26529-daf3-7d3c-aea4-77e813eefb03` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-4cef4c0.sqlite`; schema 20261211110543|177 → 20261211120413|178; sidecar code unchanged; down **17s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211120413|178, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 96s; 3 image+smoke+sidecar dir 247s; 2+3 wall time (parallel) 247s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 20s; 7 smoke 6s; total 277s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 5420a45
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261211120413_mail_workspace_signatures.sqlite.sql newest first; install the 5420a45 binary and its proxy copy; start; vm-health.conf.before-4cef4c0 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-5420a45 /usr/local/bin/orbit
# Only for a data problem (work after 12:52 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-4cef4c0.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 11, 2026 fast deploy: 5420a45, Merge branch 'agent-full-app-access': full app access for agents (orbit_api, orbit_api_search) (1 migration(s): 20261211110543_agent_full_app_access)

`deploy/fast-deploy.sh`, deploy id `20261211T112321Z-1475481`, log `/root/ops/deploy/runs/20261211T112321Z-5420a45/deploy.log`. `main` bbd99fc → 5420a45 (30 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 4 changed + 6 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:5420a45` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 45 ms (expected 1), schema now 20261211110543|177
Switch: snapshot `01a264db-cd48-7508-b64d-347c555e2312` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-5420a45.sqlite`; schema 20261211095538|176 → 20261211110543|177; sidecar code swapped (old: `/opt/orbit-agent.before-5420a45`); down **26s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211110543|177, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 127s; 3 image+smoke+sidecar dir 252s; 2+3 wall time (parallel) 252s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 29s; 7 smoke 6s; total 289s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback bbd99fc
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261211110543_agent_full_app_access.sqlite.sql newest first; install the bbd99fc binary and its proxy copy; /opt/orbit-agent.before-5420a45 back; start; vm-health.conf.before-5420a45 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-bbd99fc /usr/local/bin/orbit
# Only for a data problem (work after 11:27 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-5420a45.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 11, 2026 fast deploy: bbd99fc, Merge branch 'routine-event-triggers': Shopify trigger dedupe by X-Shopify-Webhook-Id; gitleaks test fixtures (no migration)

`deploy/fast-deploy.sh`, deploy id `20261211T104627Z-1460586`, log `/root/ops/deploy/runs/20261211T104627Z-bbd99fc/deploy.log`. `main` ac3b6d6 → bbd99fc (5 files; areas: docs other server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 1 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:bbd99fc` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 36 ms (expected 0), schema now 20261211095538|176
Switch: snapshot `01a264b8-ca7b-79b7-80d3-8d7fdd2a2394` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-bbd99fc.sqlite`; schema 20261211095538|176 → 20261211095538|176; sidecar code unchanged; down **17s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211095538|176, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 25s; 3 image+smoke+sidecar dir 171s; 2+3 wall time (parallel) 172s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 19s; 7 smoke 5s; total 198s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback ac3b6d6
# = stop orbit-agent orbit; install the ac3b6d6 binary and its proxy copy; start; vm-health.conf.before-bbd99fc back. The binary line alone:
install -m 755 /usr/local/bin/orbit-ac3b6d6 /usr/local/bin/orbit
# Only for a data problem (work after 10:49 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-bbd99fc.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 11, 2026 fast deploy: ac3b6d6, Merge branch 'routine-event-triggers': routines start at once on webhook events (Shopify, HMAC, token) (1 migration(s): 20261211095507_routine_triggers)

`deploy/fast-deploy.sh`, deploy id `20261211T103941Z-1455243`, log `/root/ops/deploy/runs/20261211T103941Z-ac3b6d6/deploy.log`. `main` 1bcd8cc → ac3b6d6 (41 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 5 changed (the 48 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:ac3b6d6` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 62 ms (expected 1), schema now 20261211095538|176
Switch: snapshot `01a264b3-c935-756f-8f8d-2fab18ebf4b1` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-ac3b6d6.sqlite`; schema 20261211095538|175 → 20261211095538|176; sidecar code swapped (old: `/opt/orbit-agent.before-ac3b6d6`); down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211095538|176, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 126s; 3 image+smoke+sidecar dir 249s; 2+3 wall time (parallel) 249s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 5s; total 280s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 1bcd8cc
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261211095507_routine_triggers.sqlite.sql newest first; install the 1bcd8cc binary and its proxy copy; /opt/orbit-agent.before-ac3b6d6 back; start; vm-health.conf.before-ac3b6d6 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-1bcd8cc /usr/local/bin/orbit
# Only for a data problem (work after 10:43 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-ac3b6d6.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 11, 2026 fast deploy: 1bcd8cc, Merge branch 'agent-mail-send': mail_send Always allow per exact recipient (driver + agent) (1 migration(s): 20261211095538_agent_mail_recipient_rules)

`deploy/fast-deploy.sh`, deploy id `20261211T100851Z-1444008`, log `/root/ops/deploy/runs/20261211T100851Z-1bcd8cc/deploy.log`. `main` 29a2029 → 1bcd8cc (23 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 11 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:1bcd8cc` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 53 ms (expected 1), schema now 20261211095538|175
Switch: snapshot `01a26497-b01b-7f3f-80bc-206ce61f00d6` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-1bcd8cc.sqlite`; schema 20261211091804|174 → 20261211095538|175; sidecar code swapped (old: `/opt/orbit-agent.before-1bcd8cc`); down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211095538|175, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 127s; 3 image+smoke+sidecar dir 258s; 2+3 wall time (parallel) 258s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 5s; total 289s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 29a2029
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261211095538_agent_mail_recipient_rules.sqlite.sql newest first; install the 29a2029 binary and its proxy copy; /opt/orbit-agent.before-1bcd8cc back; start; vm-health.conf.before-1bcd8cc back. The binary line alone:
install -m 755 /usr/local/bin/orbit-29a2029 /usr/local/bin/orbit
# Only for a data problem (work after 10:13 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-1bcd8cc.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 11, 2026 fast deploy: 29a2029, Merge branch 'agent-mail-send': agents send email for their driver (mail_send) after a yes on the whole email (1 migration(s): 20261211091804_agent_mail_send)

`deploy/fast-deploy.sh`, deploy id `20261211T094633Z-1430705`, log `/root/ops/deploy/runs/20261211T094633Z-29a2029/deploy.log`. `main` 9ffe53f → 29a2029 (23 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 3 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:29a2029` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 40 ms (expected 1), schema now 20261211091804|174
Switch: snapshot `01a26482-c69d-711a-9907-da321b5aae7f` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-29a2029.sqlite`; schema 20261211084507|173 → 20261211091804|174; sidecar code swapped (old: `/opt/orbit-agent.before-29a2029`); down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211091804|174, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 126s; 3 image+smoke+sidecar dir 225s; 2+3 wall time (parallel) 225s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 5s; total 257s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 9ffe53f
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261211091804_agent_mail_send.sqlite.sql newest first; install the 9ffe53f binary and its proxy copy; /opt/orbit-agent.before-29a2029 back; start; vm-health.conf.before-29a2029 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-9ffe53f /usr/local/bin/orbit
# Only for a data problem (work after 09:50 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-29a2029.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 11, 2026 fast deploy: 9ffe53f, Merge branch 'relay-capture-fix': a DM relay takes only the target's reply in the relayed message's thread (privacy leak fix) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261211T094155Z-1427134`, log `/root/ops/deploy/runs/20261211T094155Z-9ffe53f/deploy.log`. `main` 61f0a7f → 9ffe53f (4 files; areas: agent docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:9ffe53f` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 38 ms (expected 0), schema now 20261211084507|173
Switch: snapshot `01a2647e-134d-7766-aa62-04f060b7e048` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-9ffe53f.sqlite`; schema 20261211084507|173 → 20261211084507|173; sidecar code swapped (old: `/opt/orbit-agent.before-9ffe53f`); down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211084507|173, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 112s; 3 image+smoke+sidecar dir 195s; 2+3 wall time (parallel) 195s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 5s; total 227s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 61f0a7f
# = stop orbit-agent orbit; install the 61f0a7f binary and its proxy copy; /opt/orbit-agent.before-9ffe53f back; start; vm-health.conf.before-9ffe53f back. The binary line alone:
install -m 755 /usr/local/bin/orbit-61f0a7f /usr/local/bin/orbit
# Only for a data problem (work after 09:45 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-9ffe53f.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 11, 2026 fast deploy: 61f0a7f, Merge branch 'upstream-1211-databases-scale': upstream databases at scale (#211, #212), mail SPF note; Go sync point 051fba0fa (6 migration(s): 20261211075702_pages_live_children 20261211075703_cell_keys 20261211075704_computed_values 20261211075705_value_keys_covering_index 20261211075706_computed_restore_marks_row 20261211084507_pages_parent)

`deploy/fast-deploy.sh`, deploy id `20261211T093502Z-1416848`, log `/root/ops/deploy/runs/20261211T093502Z-61f0a7f/deploy.log`. `main` 274fe1c → 61f0a7f (190 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 15 changed (the 63 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:61f0a7f` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 6 migration(s) in 213 ms (expected 6), schema now 20261211084507|173
Switch: snapshot `01a26479-6637-7da6-a2f5-34a83b520019` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-61f0a7f.sqlite`; schema 20261210191104|167 → 20261211084507|173; sidecar code swapped (old: `/opt/orbit-agent.before-61f0a7f`); down **24s**.
Smoke: web host ready, app host ready, revision = main, schema 20261211084507|173, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 147s; 3 image+smoke+sidecar dir 300s; 2+3 wall time (parallel) 300s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 27s; 7 smoke 5s; total 336s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 274fe1c
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261211084507_pages_parent.sqlite.sql scripts/rollback/20261211075706_computed_restore_marks_row.sqlite.sql scripts/rollback/20261211075705_value_keys_covering_index.sqlite.sql scripts/rollback/20261211075704_computed_values.sqlite.sql scripts/rollback/20261211075703_cell_keys.sqlite.sql scripts/rollback/20261211075702_pages_live_children.sqlite.sql newest first; install the 274fe1c binary and its proxy copy; /opt/orbit-agent.before-61f0a7f back; start; vm-health.conf.before-61f0a7f back. The binary line alone:
install -m 755 /usr/local/bin/orbit-274fe1c /usr/local/bin/orbit
# Only for a data problem (work after 09:40 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-61f0a7f.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 10, 2026 fast deploy: 274fe1c, docs: record fast deploy c7f4f2f (production c7f4f2f) (1 migration(s): 20261210190915_mail_my_addresses)

`deploy/fast-deploy.sh`, deploy id `20261210T195005Z-1282554`, log `/root/ops/deploy/runs/20261210T195005Z-274fe1c/deploy.log`. `main` c7f4f2f → 274fe1c (23 files; areas: docs migrations migrations-postgres ops packages server web).
Checks: go build; go vet + go test (SQLite) on 5 changed + 19 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:274fe1c` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 31 ms (expected 1), schema now 20261210191104|167
Switch: snapshot `01a26185-776f-725d-a5f8-96d5286feed7` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-274fe1c.sqlite`; schema 20261210191104|166 → 20261210191104|167; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261210191104|167, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 117s; 3 image+smoke+sidecar dir 258s; 2+3 wall time (parallel) 258s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 20s; 7 smoke 6s; total 287s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback c7f4f2f
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261210190915_mail_my_addresses.sqlite.sql newest first; install the c7f4f2f binary and its proxy copy; start; vm-health.conf.before-274fe1c back. The binary line alone:
install -m 755 /usr/local/bin/orbit-c7f4f2f /usr/local/bin/orbit
# Only for a data problem (work after 19:54 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-274fe1c.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 10, 2026 fast deploy: c7f4f2f, Merge branch 'mail-notifications': mail notifications (push + inbox item for new mail) (1 migration(s): 20261210191104_mail_notifications)

`deploy/fast-deploy.sh`, deploy id `20261210T193233Z-1272380`, log `/root/ops/deploy/runs/20261210T193233Z-c7f4f2f/deploy.log`. `main` 0bacb6c → c7f4f2f (30 files; areas: docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 6 changed + 23 direct dependents; web tsc ok, mobile tsc ok, agent tests 0. Image `orbit:c7f4f2f` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 78 ms (expected 1), schema now 20261210191104|166; rollback files rehearsed: schema equal to the source.
Switch: snapshot `01a26177-ff42-7e2f-843e-c379d5a49ff7` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-c7f4f2f.sqlite`; schema 20261209183828|165 → 20261210191104|166; sidecar code unchanged; down **18s**.
Smoke: every check passed except "schema 20261210191104|167", a false alarm: during the run another session merged 2be424929 (migration 20261210190915_mail_my_addresses) into the main checkout, and step 7 counts the migration files of the checkout, not of c7f4f2f (166 files, 166 applied). Production revision c7f4f2f verified by hand; step 8 (this record, push) done by hand. Step times: 1 preconditions 3s; 2 checks 131s; 3 image+smoke+sidecar dir 426s; 5 migration dry run 1s; 6 switch 20s; total 456s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 0bacb6c
```

### December 10, 2026 fast deploy: 0bacb6c, Merge branch 'mail-trial-orbit-wellrox': mail sending docs (no migration)

`deploy/fast-deploy.sh`, deploy id `20261210T185110Z-1249529`, log `/root/ops/deploy/runs/20261210T185110Z-0bacb6c/deploy.log`. `main` 2b46812 → 0bacb6c (3 files; areas: agent docs).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:0bacb6c` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 32 ms (expected 0), schema now 20261209183828|165
Switch: snapshot `01a2614e-8b4f-7381-af5c-61ef4c428bdf` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-0bacb6c.sqlite`; schema 20261209183828|165 → 20261209183828|165; sidecar code swapped (old: `/opt/orbit-agent.before-0bacb6c`); down **24s**.
Smoke: web host ready, app host ready, revision = main, schema 20261209183828|165, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 110s; 3 image+smoke+sidecar dir 196s; 2+3 wall time (parallel) 196s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 28s; 7 smoke 5s; total 229s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 2b46812
# = stop orbit-agent orbit; install the 2b46812 binary and its proxy copy; /opt/orbit-agent.before-0bacb6c back; start; vm-health.conf.before-0bacb6c back. The binary line alone:
install -m 755 /usr/local/bin/orbit-2b46812 /usr/local/bin/orbit
# Only for a data problem (work after 18:54 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-0bacb6c.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 10, 2026 fast deploy: 2b46812, Merge branch 'mail-trial-orbit-wellrox': agent new-message mail drafts (no migration)

`deploy/fast-deploy.sh`, deploy id `20261210T184519Z-1246372`, log `/root/ops/deploy/runs/20261210T184519Z-2b46812/deploy.log`. `main` e596976 → 2b46812 (3 files; areas: docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:2b46812` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 30 ms (expected 0), schema now 20261209183828|165
Switch: snapshot `01a26149-29c1-7d53-a542-b6db8535835e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-2b46812.sqlite`; schema 20261209183828|165 → 20261209183828|165; sidecar code unchanged; down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261209183828|165, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 33s; 3 image+smoke+sidecar dir 192s; 2+3 wall time (parallel) 192s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 22s; 7 smoke 5s; total 222s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback e596976
# = stop orbit-agent orbit; install the e596976 binary and its proxy copy; start; vm-health.conf.before-2b46812 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-e596976 /usr/local/bin/orbit
# Only for a data problem (work after 18:48 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-2b46812.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 10, 2026 fast deploy: e596976, Merge branch 'mail-trial-orbit-wellrox': read Cloudflare's Received-SPF (mail trial DMARC fix) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261210T181640Z-1234806`, log `/root/ops/deploy/runs/20261210T181640Z-e596976/deploy.log`. `main` 05b92b4 → e596976 (6 files; areas: docs server).
Checks: go build; go vet + go test (SQLite) on 2 changed + 10 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:e596976` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 30 ms (expected 0), schema now 20261209183828|165
Switch: snapshot `01a2612f-413d-7393-b8c2-c12ccda37b4b` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-e596976.sqlite`; schema 20261209183828|165 → 20261209183828|165; sidecar code unchanged; down **23s**.
Smoke: web host ready, app host ready, revision = main, schema 20261209183828|165, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 59s; 3 image+smoke+sidecar dir 213s; 2+3 wall time (parallel) 213s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 25s; 7 smoke 6s; total 247s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 05b92b4
# = stop orbit-agent orbit; install the 05b92b4 binary and its proxy copy; start; vm-health.conf.before-e596976 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-05b92b4 /usr/local/bin/orbit
# Only for a data problem (work after 18:20 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-e596976.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 10, 2026 fast deploy: 05b92b4, Merge branch 'mail-trial-orbit-wellrox': mail trial address mail.wellrox.com (no migration)

`deploy/fast-deploy.sh`, deploy id `20261210T145036Z-1202988`, log `/root/ops/deploy/runs/20261210T145036Z-05b92b4/deploy.log`. `main` e9dbfad → 05b92b4 (4 files; areas: agent docs other).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:05b92b4` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 36 ms (expected 0), schema now 20261209183828|165
Switch: snapshot `01a26072-2284-70f1-a5eb-8f887fcd51eb` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-05b92b4.sqlite`; schema 20261209183828|165 → 20261209183828|165; sidecar code swapped (old: `/opt/orbit-agent.before-05b92b4`); down **29s**.
Smoke: web host ready, app host ready, revision = main, schema 20261209183828|165, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 106s; 3 image+smoke+sidecar dir 185s; 2+3 wall time (parallel) 185s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 31s; 7 smoke 6s; total 223s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback e9dbfad
# = stop orbit-agent orbit; install the e9dbfad binary and its proxy copy; /opt/orbit-agent.before-05b92b4 back; start; vm-health.conf.before-05b92b4 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-e9dbfad /usr/local/bin/orbit
# Only for a data problem (work after 14:53 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-05b92b4.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 10, 2026 fast deploy: e9dbfad, Merge branch 'mail-trial-orbit-wellrox': Orbit Mail trial (Cloudflare inbound, web UI, agent mail tools) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261210T110417Z-1158657`, log `/root/ops/deploy/runs/20261210T110417Z-e9dbfad/deploy.log`. `main` 4fea699 → e9dbfad (146 files; areas: agent docs packages server web).
Checks: go build; go vet + go test (SQLite) on 5 changed (the 47 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:e9dbfad` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 31 ms (expected 0), schema now 20261209183828|165
Switch: snapshot `01a25fa4-a270-7795-881c-33d9ce241c6e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-e9dbfad.sqlite`; schema 20261209183828|165 → 20261209183828|165; sidecar code swapped (old: `/opt/orbit-agent.before-e9dbfad`); down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261209183828|165, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 150s; 3 image+smoke+sidecar dir 292s; 2+3 wall time (parallel) 292s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 23s; 7 smoke 5s; total 326s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 4fea699
# = stop orbit-agent orbit; install the 4fea699 binary and its proxy copy; /opt/orbit-agent.before-e9dbfad back; start; vm-health.conf.before-e9dbfad back. The binary line alone:
install -m 755 /usr/local/bin/orbit-4fea699 /usr/local/bin/orbit
# Only for a data problem (work after 11:09 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-e9dbfad.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 10, 2026 fast deploy: 4fea699, Merge pull request #1 from DaveDushi/feat/push-mpim: report group DMs as mpim to external agents (no migration)

`deploy/fast-deploy.sh`, deploy id `20261210T104746Z-1150691`, log `/root/ops/deploy/runs/20261210T104746Z-4fea699/deploy.log`. `main` baf3af3 → 4fea699 (6 files; areas: docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:4fea699` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 31 ms (expected 0), schema now 20261209183828|165
Switch: snapshot `01a25f93-fd6d-70aa-af20-afc1b8ce1795` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-4fea699.sqlite`; schema 20261209183828|165 → 20261209183828|165; sidecar code unchanged; down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261209183828|165, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 34s; 3 image+smoke+sidecar dir 193s; 2+3 wall time (parallel) 193s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 5s; total 225s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback baf3af3
# = stop orbit-agent orbit; install the baf3af3 binary and its proxy copy; start; vm-health.conf.before-4fea699 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-baf3af3 /usr/local/bin/orbit
# Only for a data problem (work after 10:51 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-4fea699.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 9, 2026 fast deploy: baf3af3, Merge branch 'voice-notes': voice notes in chat (record, play, M4A copy, whisper.cpp transcript, agents) (1 migration(s): 20261209183828_chat_voice_notes)

`deploy/fast-deploy.sh`, deploy id `20261209T192504Z-1017380`, log `/root/ops/deploy/runs/20261209T192504Z-baf3af3/deploy.log`. `main` 57c4bdc → baf3af3 (69 files; areas: agent docs js-deps migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 9 changed (the 57 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:baf3af3` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 50 ms (expected 1), schema now 20261209183828|165
Switch: snapshot `01a25c48-5c98-7895-b27a-c2845fdd6614` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-baf3af3.sqlite`; schema 20261209181121|164 → 20261209183828|165; sidecar code swapped (old: `/opt/orbit-agent.before-baf3af3`); down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261209183828|165, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 126s; 3 image+smoke+sidecar dir 267s; 2+3 wall time (parallel) 267s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 6s; total 301s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 57c4bdc
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261209183828_chat_voice_notes.sqlite.sql newest first; install the 57c4bdc binary and its proxy copy; /opt/orbit-agent.before-baf3af3 back; start; vm-health.conf.before-baf3af3 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-57c4bdc /usr/local/bin/orbit
# Only for a data problem (work after 19:29 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-baf3af3.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 9, 2026 fast deploy: 57c4bdc, Merge branch 'approval-card-answered-state': wiring test lists chat.AnswerApproval (no migration)

`deploy/fast-deploy.sh`, deploy id `20261209T184739Z-1002136`, log `/root/ops/deploy/runs/20261209T184739Z-57c4bdc/deploy.log`. `main` 25bddba → 57c4bdc (20 files; areas: docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 9 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:57c4bdc` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 64 ms (expected 0), schema now 20261209181121|164
Switch: snapshot `01a25c25-2eb6-7b0f-86b4-fc926a919b5b` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-57c4bdc.sqlite`; schema 20261209181121|164 → 20261209181121|164; sidecar code unchanged; down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261209181121|164, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 58s; 3 image+smoke+sidecar dir 208s; 2+3 wall time (parallel) 208s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 22s; 7 smoke 6s; total 239s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 25bddba
# = stop orbit-agent orbit; install the 25bddba binary and its proxy copy; start; vm-health.conf.before-57c4bdc back. The binary line alone:
install -m 755 /usr/local/bin/orbit-25bddba /usr/local/bin/orbit
# Only for a data problem (work after 18:51 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-57c4bdc.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 9, 2026 fast deploy: 25bddba, Merge branch 'channel-pins': pinned bar (web, iPhone), agent pin tools (pin_message, unpin_message, list_pins) (1 migration(s): 20261209181121_agent_pin_tools)

`deploy/fast-deploy.sh`, deploy id `20261209T182738Z-988060`, log `/root/ops/deploy/runs/20261209T182738Z-25bddba/deploy.log`. `main` 5082921 → 25bddba (31 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 11 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:25bddba` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 38 ms (expected 1), schema now 20261209181121|164
Switch: snapshot `01a25c13-70ec-70c9-8c14-fef73b395317` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-25bddba.sqlite`; schema 20261208133253|163 → 20261209181121|164; sidecar code swapped (old: `/opt/orbit-agent.before-25bddba`); down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261209181121|164, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 123s; 3 image+smoke+sidecar dir 244s; 2+3 wall time (parallel) 244s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 24s; 7 smoke 6s; total 279s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 5082921
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261209181121_agent_pin_tools.sqlite.sql newest first; install the 5082921 binary and its proxy copy; /opt/orbit-agent.before-25bddba back; start; vm-health.conf.before-25bddba back. The binary line alone:
install -m 755 /usr/local/bin/orbit-5082921 /usr/local/bin/orbit
# Only for a data problem (work after 18:31 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-25bddba.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 9, 2026 fast deploy: 5082921, Merge branch 'mcp-client-id-metadata': ORBIT_AGENT_MCP_CLIENT_METADATA_URL (no migration)

`deploy/fast-deploy.sh`, deploy id `20261209T155749Z-950874`, log `/root/ops/deploy/runs/20261209T155749Z-5082921/deploy.log`. `main` 20211ed → 5082921 (27 files; areas: agent desktop docs mobile server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 25 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:5082921` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 36 ms (expected 0), schema now 20261208133253|163
Switch: snapshot `01a25b8a-4262-7289-a655-55fdc37e5464` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-5082921.sqlite`; schema 20261208133253|163 → 20261208133253|163; sidecar code swapped (old: `/opt/orbit-agent.before-5082921`); down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208133253|163, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 124s; 3 image+smoke+sidecar dir 245s; 2+3 wall time (parallel) 245s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 8s; total 278s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 20211ed
# = stop orbit-agent orbit; install the 20211ed binary and its proxy copy; /opt/orbit-agent.before-5082921 back; start; vm-health.conf.before-5082921 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-20211ed /usr/local/bin/orbit
# Only for a data problem (work after 16:01 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-5082921.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

Env and gateway (MCP client ID metadata document): `/etc/orbit/orbit.env` got
`ORBIT_AGENT_MCP_CLIENT_METADATA_URL=https://orbit-app.easytomanage.com/api/v1/agent-integrations/oauth/client-metadata.json`
(backup `/etc/orbit/orbit.env.bak-20261209-cimd`). No gateway change: `orbit-app.easytomanage.com` (orbit-app-gateway, Cloudflare)
already passes every path to Orbit without the exe.dev login; the web host answers 401 there. The first try (77f34c7, name
`ORBIT_MCP_CLIENT_METADATA_URL`) stopped at the dry run ("unknown Orbit environment setting"); production unchanged, the env line was
removed at once and the setting renamed into the agent's `ORBIT_AGENT_` prefix. To undo: delete the env line and restart orbit (Orbit
then uses `<ORBIT_PUBLIC_ORIGIN>/api/v1/agent-integrations/oauth/client-metadata.json`, which is behind exe.dev, so CIMD fails there).

Live check (temp session for David, logged out 204): `GET https://orbit-app.easytomanage.com/api/v1/agent-integrations/oauth/client-metadata.json`
200 `application/json`, `Cache-Control: public, max-age=3600`. Test of `shopify_stores` (`https://mcp.shop.com/`, no credential): "Connected.
The server has 23 tools." (11 read-only on). Agent DM question → `agent_integration.call` success `search_catalog` "yoga mat" (3 results).
Connect: authorize URL on `accounts.shop.app` with `client_id` = the metadata URL, PKCE S256, `resource`, scope `personal_agent`;
Shop answers `403 invalid_client` ("Unexpected server error"), as for Claude's and MCPJam's documents: Shop allow-lists CIMD clients.

### December 9, 2026 fast deploy: 20211ed, Merge branch 'agent-activity-clean-ui': answers show only the answer, clean activity line, Always allow per GraphQL mutation (no migration)

`deploy/fast-deploy.sh`, deploy id `20261209T145202Z-912285`, log `/root/ops/deploy/runs/20261209T145202Z-20211ed/deploy.log`. `main` c865e58 → 20211ed (30 files; areas: agent docs mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 10 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:20211ed` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 31 ms (expected 0), schema now 20261208133253|163
Switch: snapshot `01a25b4d-eba0-79bb-ad76-7d1afb1d7c41` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-20211ed.sqlite`; schema 20261208133253|163 → 20261208133253|163; sidecar code swapped (old: `/opt/orbit-agent.before-20211ed`); down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208133253|163, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 4s; 2 checks 118s; 3 image+smoke+sidecar dir 236s; 2+3 wall time (parallel) 236s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 6s; total 270s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback c865e58
# = stop orbit-agent orbit; install the c865e58 binary and its proxy copy; /opt/orbit-agent.before-20211ed back; start; vm-health.conf.before-20211ed back. The binary line alone:
install -m 755 /usr/local/bin/orbit-c865e58 /usr/local/bin/orbit
# Only for a data problem (work after 14:56 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-20211ed.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 9, 2026 fast deploy: c865e58, Merge branch 'thread-memory-leak': stop the endless refetch loop after a thread reply (no migration)

`deploy/fast-deploy.sh`, deploy id `20261209T143325Z-905948`, log `/root/ops/deploy/runs/20261209T143325Z-c865e58/deploy.log`. `main` 5f8856a → c865e58 (4 files; areas: docs web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:c865e58` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 35 ms (expected 0), schema now 20261208133253|163
Switch: snapshot `01a25b3c-4e16-71ca-8768-91978b734ef2` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-c865e58.sqlite`; schema 20261208133253|163 → 20261208133253|163; sidecar code unchanged; down **19s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208133253|163, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 45s; 3 image+smoke+sidecar dir 202s; 2+3 wall time (parallel) 202s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 22s; 7 smoke 5s; total 230s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 5f8856a
# = stop orbit-agent orbit; install the 5f8856a binary and its proxy copy; start; vm-health.conf.before-c865e58 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-5f8856a /usr/local/bin/orbit
# Only for a data problem (work after 14:36 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-c865e58.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 9, 2026 fast deploy: 5f8856a, Merge branch 'upstream-go-release-check': Go 1.27.5 in the server image (security) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261209T141546Z-897908`, log `/root/ops/deploy/runs/20261209T141546Z-5f8856a/deploy.log`. `main` 65de646 → 5f8856a (2 files; areas: docs image).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:5f8856a` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 35 ms (expected 0), schema now 20261208133253|163
Switch: snapshot `01a25b29-326c-7f0d-a3fb-5ede9099b2cd` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-5f8856a.sqlite`; schema 20261208133253|163 → 20261208133253|163; sidecar code unchanged; down **65s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208133253|163, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 3s; 3 image+smoke+sidecar dir 9s; 2+3 wall time (parallel) 9s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 68s; 7 smoke 6s; total 83s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 65de646
# = stop orbit-agent orbit; install the 65de646 binary and its proxy copy; start; vm-health.conf.before-5f8856a back. The binary line alone:
install -m 755 /usr/local/bin/orbit-65de646 /usr/local/bin/orbit
# Only for a data problem (work after 14:15 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-5f8856a.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 65de646, Merge branch 'thread-agent-notifications': chat_message inbox items only for clients that ask (no migration)

`deploy/fast-deploy.sh`, deploy id `20261208T141936Z-703095`, log `/root/ops/deploy/runs/20261208T141937Z-65de646/deploy.log`. `main` 60373bd → 65de646 (9 files; areas: docs mobile other packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 18 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:65de646` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 30 ms (expected 0), schema now 20261208133253|163
Switch: snapshot `01a25609-b2f1-7ee3-a395-761800cfe9a7` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-65de646.sqlite`; schema 20261208133253|163 → 20261208133253|163; sidecar code unchanged; down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208133253|163, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 91s; 3 image+smoke+sidecar dir 227s; 2+3 wall time (parallel) 227s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 5s; total 257s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 60373bd
# = stop orbit-agent orbit; install the 60373bd binary and its proxy copy; start; vm-health.conf.before-65de646 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-60373bd /usr/local/bin/orbit
# Only for a data problem (work after 14:23 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-65de646.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 60373bd, Merge branch 'thread-agent-notifications': exact SQLite rollback of chat_inbox_messages (1 migration(s): 20261208133253_chat_inbox_messages)

`deploy/fast-deploy.sh`, deploy id `20261208T140921Z-696049`, log `/root/ops/deploy/runs/20261208T140921Z-60373bd/deploy.log`. `main` e62afc4 → 60373bd (31 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 7 changed + 18 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:60373bd` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 66 ms (expected 1), schema now 20261208133253|163
Switch: snapshot `01a25600-3c55-7328-a46c-4abba3bab96e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-60373bd.sqlite`; schema 20261208133038|162 → 20261208133253|163; sidecar code swapped (old: `/opt/orbit-agent.before-60373bd`); down **25s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208133253|163, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 120s; 3 image+smoke+sidecar dir 222s; 2+3 wall time (parallel) 222s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 28s; 7 smoke 5s; total 257s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback e62afc4
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261208133253_chat_inbox_messages.sqlite.sql newest first; install the e62afc4 binary and its proxy copy; /opt/orbit-agent.before-60373bd back; start; vm-health.conf.before-60373bd back. The binary line alone:
install -m 755 /usr/local/bin/orbit-e62afc4 /usr/local/bin/orbit
# Only for a data problem (work after 14:13 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-60373bd.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: e62afc4, Merge branch 'agent-drive-media-channel-posts': agents post in channels as themselves (post_in_channel); external agents download and upload whole Drive files (1 migration(s): 20261208133038_agent_post_in_channel)

`deploy/fast-deploy.sh`, deploy id `20261208T134816Z-662312`, log `/root/ops/deploy/runs/20261208T134816Z-e62afc4/deploy.log`. `main` 2b265fd → e62afc4 (24 files; areas: agent docs migrations migrations-postgres ops server).
Checks: go build; go vet + go test (SQLite) on 5 changed + 6 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:e62afc4` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 35 ms (expected 1), schema now 20261208133038|162
Switch: snapshot `01a255ed-64d4-79d0-bc24-c7c5874fc510` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-e62afc4.sqlite`; schema 20261208123834|161 → 20261208133038|162; sidecar code swapped (old: `/opt/orbit-agent.before-e62afc4`); down **24s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208133038|162, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 132s; 3 image+smoke+sidecar dir 252s; 2+3 wall time (parallel) 252s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 27s; 7 smoke 5s; total 286s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 2b265fd
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261208133038_agent_post_in_channel.sqlite.sql newest first; install the 2b265fd binary and its proxy copy; /opt/orbit-agent.before-e62afc4 back; start; vm-health.conf.before-e62afc4 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-2b265fd /usr/local/bin/orbit
# Only for a data problem (work after 13:52 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-e62afc4.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 2b265fd, Merge branch 'agent-self-triggers-heartbeat': heartbeat work days per person (default from the time zone, Sun–Thu in Israel and most Gulf states) (1 migration(s): 20261208123834_agent_work_days)

`deploy/fast-deploy.sh`, deploy id `20261208T130022Z-625748`, log `/root/ops/deploy/runs/20261208T130022Z-2b265fd/deploy.log`. `main` 4a0dad1 → 2b265fd (21 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 2 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:2b265fd` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 29 ms (expected 1), schema now 20261208123834|161
Switch: snapshot `01a255c1-a4ad-7e40-902f-b881d834f913` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-2b265fd.sqlite`; schema 20261208122218|160 → 20261208123834|161; sidecar code swapped (old: `/opt/orbit-agent.before-2b265fd`); down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208123834|161, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 6s; 2 checks 142s; 3 image+smoke+sidecar dir 254s; 2+3 wall time (parallel) 254s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 5s; total 290s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 4a0dad1
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261208123834_agent_work_days.sqlite.sql newest first; install the 4a0dad1 binary and its proxy copy; /opt/orbit-agent.before-2b265fd back; start; vm-health.conf.before-2b265fd back. The binary line alone:
install -m 755 /usr/local/bin/orbit-4a0dad1 /usr/local/bin/orbit
# Only for a data problem (work after 13:04 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-2b265fd.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 4a0dad1, Merge branch 'agent-to-agent-messages': wait for the quiet wake-up's ack in the sidecar test (1 migration(s): 20261208122218_agent_handover_depth)

`deploy/fast-deploy.sh`, deploy id `20261208T125327Z-610181`, log `/root/ops/deploy/runs/20261208T125327Z-4a0dad1/deploy.log`. `main` ae09be0 → 4a0dad1 (21 files; areas: agent docs migrations migrations-postgres ops server).
Checks: go build; go vet + go test (SQLite) on 3 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:4a0dad1` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 41 ms (expected 1), schema now 20261208122218|160
Switch: snapshot `01a255bb-f3fd-7912-a27d-69fcdad2a6b8` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-4a0dad1.sqlite`; schema 20261208115224|159 → 20261208122218|160; sidecar code swapped (old: `/opt/orbit-agent.before-4a0dad1`); down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208122218|160, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 190s; 3 image+smoke+sidecar dir 299s; 2+3 wall time (parallel) 299s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 5s; total 331s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback ae09be0
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261208122218_agent_handover_depth.sqlite.sql newest first; install the ae09be0 binary and its proxy copy; /opt/orbit-agent.before-4a0dad1 back; start; vm-health.conf.before-4a0dad1 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-ae09be0 /usr/local/bin/orbit
# Only for a data problem (work after 12:58 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-4a0dad1.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: ae09be0, Merge branch 'agent-self-triggers-heartbeat': personal PA and Team PA (roles, fallback, team beat, shared handled log, handover) (1 migration(s): 20261208115224_agent_team_pa)

`deploy/fast-deploy.sh`, deploy id `20261208T121821Z-571495`, log `/root/ops/deploy/runs/20261208T121821Z-ae09be0/deploy.log`. `main` e58bc90 → ae09be0 (35 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 2 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:ae09be0` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 44 ms (expected 1), schema now 20261208115224|159
Switch: snapshot `01a2559b-47e3-79c0-8c5b-e8896096d86e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-ae09be0.sqlite`; schema 20261208112810|158 → 20261208115224|159; sidecar code swapped (old: `/opt/orbit-agent.before-ae09be0`); down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208115224|159, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 143s; 3 image+smoke+sidecar dir 264s; 2+3 wall time (parallel) 264s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 24s; 7 smoke 5s; total 297s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback e58bc90
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261208115224_agent_team_pa.sqlite.sql newest first; install the e58bc90 binary and its proxy copy; /opt/orbit-agent.before-ae09be0 back; start; vm-health.conf.before-ae09be0 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-e58bc90 /usr/local/bin/orbit
# Only for a data problem (work after 12:22 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-ae09be0.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: e58bc90, Merge branch 'anthropic-proxy-forwarded-proto': Anthropic proxy calls carry x-forwarded-proto, readable model errors (no migration)

`deploy/fast-deploy.sh`, deploy id `20261208T120322Z-564789`, log `/root/ops/deploy/runs/20261208T120322Z-e58bc90/deploy.log`. `main` 7521033 → e58bc90 (8 files; areas: agent docs server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 2 direct dependents; web tsc 0, mobile tsc 0, agent tests 1. Image `orbit:e58bc90` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 38 ms (expected 0), schema now 20261208112810|158
Switch: snapshot `01a2558c-ab48-70d2-9377-0b0b5ac47fde` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-e58bc90.sqlite`; schema 20261208112810|158 → 20261208112810|158; sidecar code swapped (old: `/opt/orbit-agent.before-e58bc90`); down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208112810|158, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 104s; 3 image+smoke+sidecar dir 207s; 2+3 wall time (parallel) 207s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 22s; 7 smoke 6s; total 237s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 7521033
# = stop orbit-agent orbit; install the 7521033 binary and its proxy copy; /opt/orbit-agent.before-e58bc90 back; start; vm-health.conf.before-e58bc90 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-7521033 /usr/local/bin/orbit
# Only for a data problem (work after 12:06 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-e58bc90.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 7521033, Merge branch 'agent-self-triggers-heartbeat': heartbeat on by default for active users, two-stage heartbeat with a cheap check model (1 migration(s): 20261208112810_agent_heartbeat_auto)

`deploy/fast-deploy.sh`, deploy id `20261208T114449Z-542589`, log `/root/ops/deploy/runs/20261208T114449Z-7521033/deploy.log`. `main` 616a8ea → 7521033 (29 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 2 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:7521033` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 90 ms (expected 1), schema now 20261208112810|158
Switch: snapshot `01a2557c-874f-7625-8799-fdb03ddff946` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-7521033.sqlite`; schema 20261208104419|157 → 20261208112810|158; sidecar code swapped (old: `/opt/orbit-agent.before-7521033`); down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208112810|158, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 141s; 3 image+smoke+sidecar dir 261s; 2+3 wall time (parallel) 261s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 21s; 7 smoke 6s; total 291s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 616a8ea
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261208112810_agent_heartbeat_auto.sqlite.sql newest first; install the 616a8ea binary and its proxy copy; /opt/orbit-agent.before-7521033 back; start; vm-health.conf.before-7521033 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-616a8ea /usr/local/bin/orbit
# Only for a data problem (work after 11:49 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-7521033.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 616a8ea, Merge branch 'agent-self-triggers-heartbeat': post a wake-up's message before reporting it (1 migration(s): 20261208104419_agent_proactive)

`deploy/fast-deploy.sh`, deploy id `20261208T112307Z-531938`, log `/root/ops/deploy/runs/20261208T112307Z-616a8ea/deploy.log`. `main` fa77bdb → 616a8ea (33 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 3 changed + 2 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:616a8ea` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 62 ms (expected 1), schema now 20261208104419|157
Switch: snapshot `01a25567-eff7-7c15-8531-c05b98dad671` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-616a8ea.sqlite`; schema 20261208081835|156 → 20261208104419|157; sidecar code swapped (old: `/opt/orbit-agent.before-616a8ea`); down **21s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208104419|157, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 1s; 2 checks 118s; 3 image+smoke+sidecar dir 215s; 2+3 wall time (parallel) 215s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 23s; 7 smoke 6s; total 246s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback fa77bdb
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261208104419_agent_proactive.sqlite.sql newest first; install the fa77bdb binary and its proxy copy; /opt/orbit-agent.before-616a8ea back; start; vm-health.conf.before-616a8ea back. The binary line alone:
install -m 755 /usr/local/bin/orbit-fa77bdb /usr/local/bin/orbit
# Only for a data problem (work after 11:26 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-616a8ea.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: fa77bdb, Merge branch 'agents-member-view': member view of Agentic → Agents (what it does, can it run for you, Connect, Message), no private channel names for members (1 migration(s): 20261208081835_agent_summary)

`deploy/fast-deploy.sh`, deploy id `20261208T083022Z-479606`, log `/root/ops/deploy/runs/20261208T083022Z-fa77bdb/deploy.log`. `main` 33c6dcd → fa77bdb (17 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 3 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:fa77bdb` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 57 ms (expected 1), schema now 20261208081835|156
Switch: snapshot `01a254ca-842f-7384-81b0-841f00b028b5` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-fa77bdb.sqlite`; schema 20261208073515|155 → 20261208081835|156; sidecar code swapped (old: `/opt/orbit-agent.before-fa77bdb`); down **29s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208081835|156, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 146s; 3 image+smoke+sidecar dir 262s; 2+3 wall time (parallel) 262s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 31s; 7 smoke 6s; total 302s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 33c6dcd
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261208081835_agent_summary.sqlite.sql newest first; install the 33c6dcd binary and its proxy copy; /opt/orbit-agent.before-fa77bdb back; start; vm-health.conf.before-fa77bdb back. The binary line alone:
install -m 755 /usr/local/bin/orbit-33c6dcd /usr/local/bin/orbit
# Only for a data problem (work after 08:34 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-fa77bdb.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 33c6dcd, Merge branch 'agent-answer-notifications': alerts no longer replace each other silently (APNs collapse id, web renotify) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261208T080702Z-458136`, log `/root/ops/deploy/runs/20261208T080702Z-33c6dcd/deploy.log`. `main` 86da3f2 → 33c6dcd (5 files; areas: docs server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 2 direct dependents; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:33c6dcd` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 32 ms (expected 0), schema now 20261208073515|155
Switch: snapshot `01a254b4-8afc-73db-b60f-c268d8bd0d21` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-33c6dcd.sqlite`; schema 20261208073515|155 → 20261208073515|155; sidecar code unchanged; down **22s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208073515|155, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 112s; 3 image+smoke+sidecar dir 223s; 2+3 wall time (parallel) 223s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 24s; 7 smoke 6s; total 255s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 86da3f2
# = stop orbit-agent orbit; install the 86da3f2 binary and its proxy copy; start; vm-health.conf.before-33c6dcd back. The binary line alone:
install -m 755 /usr/local/bin/orbit-86da3f2 /usr/local/bin/orbit
# Only for a data problem (work after 08:10 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-33c6dcd.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 86da3f2, Merge branch 'donna-code-sandbox': Code sandbox switch for the default agent (1 migration(s): 20261208073515_agent_default_sandbox)

`deploy/fast-deploy.sh`, deploy id `20261208T075508Z-444810`, log `/root/ops/deploy/runs/20261208T075508Z-86da3f2/deploy.log`. `main` f81b3c1 → 86da3f2 (22 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 3 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:86da3f2` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 1 migration(s) in 39 ms (expected 1), schema now 20261208073515|155
Switch: snapshot `01a254aa-3f98-7b1a-840f-4f51a7021e14` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-86da3f2.sqlite`; schema 20261207132343|154 → 20261208073515|155; sidecar code swapped (old: `/opt/orbit-agent.before-86da3f2`); down **23s**.
Smoke: web host ready, app host ready, revision = main, schema 20261208073515|155, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 3s; 2 checks 144s; 3 image+smoke+sidecar dir 261s; 2+3 wall time (parallel) 261s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 26s; 7 smoke 6s; total 296s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback f81b3c1
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261208073515_agent_default_sandbox.sqlite.sql newest first; install the f81b3c1 binary and its proxy copy; /opt/orbit-agent.before-86da3f2 back; start; vm-health.conf.before-86da3f2 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-f81b3c1 /usr/local/bin/orbit
# Only for a data problem (work after 07:59 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-86da3f2.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: f81b3c1, Merge branch 'agentic-workspace-layout': collapsible Agentic → Workspace tab, instruction preview and editor (no migration)

`deploy/fast-deploy.sh`, deploy id `20261208T073759Z-434868`, log `/root/ops/deploy/runs/20261208T073759Z-f81b3c1/deploy.log`. `main` 63e1134 → f81b3c1 (19 files; areas: docs mobile packages web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:f81b3c1` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 30 ms (expected 0), schema now 20261207132343|154
Switch: snapshot `01a25499-82d2-7e1f-b41c-de32c9d23c8a` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-f81b3c1.sqlite`; schema 20261207132343|154 → 20261207132343|154; sidecar code unchanged; down **18s**.
Smoke: web host ready, app host ready, revision = main, schema 20261207132343|154, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 56s; 3 image+smoke+sidecar dir 196s; 2+3 wall time (parallel) 196s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 21s; 7 smoke 6s; total 223s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 63e1134
# = stop orbit-agent orbit; install the 63e1134 binary and its proxy copy; start; vm-health.conf.before-f81b3c1 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-63e1134 /usr/local/bin/orbit
# Only for a data problem (work after 07:41 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-f81b3c1.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 63e1134, Merge branch 'cross-workspace-task-links': upstream e61a1d3e (task links open in their workspace) (no migration)

`deploy/fast-deploy.sh`, deploy id `20261208T071828Z-423391`, log `/root/ops/deploy/runs/20261208T071828Z-63e1134/deploy.log`. `main` 393f3fd → 63e1134 (7 files; areas: docs web).
Checks: go build; go vet + go test (SQLite) on none changed; web tsc 1, mobile tsc 0, agent tests 0. Image `orbit:63e1134` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 26 ms (expected 0), schema now 20261207132343|154
Switch: snapshot `01a25487-6d5c-70c6-8391-924cd1092df9` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-63e1134.sqlite`; schema 20261207132343|154 → 20261207132343|154; sidecar code unchanged; down **20s**.
Smoke: web host ready, app host ready, revision = main, schema 20261207132343|154, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 0s; 2 checks 44s; 3 image+smoke+sidecar dir 182s; 2+3 wall time (parallel) 182s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 23s; 7 smoke 6s; total 211s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 393f3fd
# = stop orbit-agent orbit; install the 393f3fd binary and its proxy copy; start; vm-health.conf.before-63e1134 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-393f3fd /usr/local/bin/orbit
# Only for a data problem (work after 07:21 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-63e1134.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 8, 2026 fast deploy: 393f3fd, Merge branch 'upstream-1208-nobrainers': upstream 73c64203, 743fc2ef, b1d05f4f, 48182b10 (no migration)

`deploy/fast-deploy.sh`, deploy id `20261208T060259Z-402249`, log `/root/ops/deploy/runs/20261208T060259Z-393f3fd/deploy.log`. `main` b130c05 → 393f3fd (7 files; areas: docs mobile server web).
Checks: go build; go vet + go test (SQLite) on 1 changed + 6 direct dependents; web tsc 1, mobile tsc 1, agent tests 0. Image `orbit:393f3fd` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 31 ms (expected 0), schema now 20261207132343|154
Switch: snapshot `01a25443-4b5b-7925-b100-cc8eac40e06e` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-393f3fd.sqlite`; schema 20261207132343|154 → 20261207132343|154; sidecar code unchanged; down **23s**.
Smoke: web host ready, app host ready, revision = main, schema 20261207132343|154, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 136s; 3 image+smoke+sidecar dir 243s; 2+3 wall time (parallel) 243s; 4 online database copy 1s; 5 migration dry run 0s; 6 switch 25s; 7 smoke 6s; total 277s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback b130c05
# = stop orbit-agent orbit; install the b130c05 binary and its proxy copy; start; vm-health.conf.before-393f3fd back. The binary line alone:
install -m 755 /usr/local/bin/orbit-b130c05 /usr/local/bin/orbit
# Only for a data problem (work after 06:07 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-393f3fd.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 7, 2026 fast deploy: b130c05, style(agent): gofmt the sign-in flow test (no migration)

`deploy/fast-deploy.sh`, deploy id `20261207T173528Z-301621`, log `/root/ops/deploy/runs/20261207T173528Z-b130c05/deploy.log`. `main` 358e574 → b130c05 (62 files; areas: agent docs js-deps mobile packages server web).
Checks: go build; go vet + go test (SQLite) on 2 changed + 10 direct dependents; web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:b130c05` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 29 ms (expected 0), schema now 20261207132343|154
Switch: snapshot `01a25196-4313-75ef-a6ec-83e55563af71` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-b130c05.sqlite`; schema 20261207132343|154 → 20261207132343|154; sidecar code swapped (old: `/opt/orbit-agent.before-b130c05`); down **34s**.
Smoke: web host ready, app host ready, revision = main, schema 20261207132343|154, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 109s; 3 image+smoke+sidecar dir 201s; 2+3 wall time (parallel) 201s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 36s; 7 smoke 6s; total 245s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback 358e574
# = stop orbit-agent orbit; install the 358e574 binary and its proxy copy; /opt/orbit-agent.before-b130c05 back; start; vm-health.conf.before-b130c05 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-358e574 /usr/local/bin/orbit
# Only for a data problem (work after 17:38 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-b130c05.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 10, 2026 iPhone build 28: voice notes, pinned bar, cleaner agent answers (TestFlight internal; server unchanged)

Built from `main` at `2c5a1e23` (coordinator Jean a249c63d; user approved 2026-12-10, one day before the 2026-12-11 slot).
New native module `expo-audio` (~58.0.12) for voice notes, with its config plugin; `NSMicrophoneUsageDescription` (same
text in the image picker, speech recognition and expo-audio plugins) now names voice notes. No background audio, no new
entitlement or app group; no prompt in the non-interactive build. Checks: mobile `tsc` clean, `bun test src` 441 pass /
0 fail, iOS bundle export OK (needs `--clear`: the shared Metro cache held a DOM entry from another worktree). No device
check on the VM. EAS usage before: 5 of 15 iOS; after: 6 of 15, 0 cost.

Changes since build 27 (`ced8c81a`): voice notes in chat (record, check, send; player and transcript); pinned bar and Unpin
in the pins list; agent answers show only the answer, cleaner activity/approval cards, an answered approval shows on every
device; MCP sign-in card in the thread; text boxes grow up to a cap; one push per thread reply and agent answer;
Settings → Agentic: collapsible Workspace tab with instruction editor, member view of Agents, Code sandbox switch, Team
PA, heartbeat (on by default, per agent, work days), follow-ups in Routines; doc editor uses the Appearance font.

EAS build `e4d63127-09a4-445e-bf3c-0b76615ea978`, build number 28 (version 1.0.0, ~7 min). Submission
`afd75153-c018-461d-b1ee-6e22cc860ad2` (~13 min in the queue; eas.json restored, temporary `AuthKey.p8` deleted). ASC
build `be396b0c-304f-4bbc-a662-d7107cb13171`: `VALID` ~3 min after, internal state `IN_BETA_TESTING`; "What to Test" set.
Scripts: `/root/ops/iphone-build28/`.

### December 7, 2026 iPhone build 27: chat tables scroll sideways on iOS, "Open full table" (TestFlight internal; server unchanged)

Built from `main` at `ced8c81a` (merge of `mobile-card-table-scroll`, `d4475a0f`; coordinator Jean a249c63d). Bug (user,
build 25/26 on an iPhone): agent card tables and Markdown tables were cut and did not scroll sideways. Root cause: on iOS
`RCTScrollViewComponentView` refuses to scroll (`touchesShouldCancelInContentView` → `_shouldDisableScrollInteraction`)
while an ancestor view is the JS responder, and the message row's long-press `Pressable` takes the responder on every
touch. Yoga (yoga-layout 3, legacy errata) gave the real 9-column table a 600 px content in a 300 px frame, so the layout
was right. Fix in `SideScroll`: the table content claims the touch inside the ScrollView; the fade is a `more` state that
no longer re-renders the rows on each scroll event; wide tables get "Open full table" (page sheet, both directions).
Mobile only: no web or server change, no deploy. Checks: mobile `tsc` clean, `bun test src` 427 pass / 0 fail, iOS
bundle export OK; no device check on the VM. EAS usage before: 4 of 15 iOS; after: 5 of 15, 0 cost.

EAS build `a475859d-9521-481e-a892-d9a74fad0365`, build number 27 (version 1.0.0, ~7 min). Submission
`85784c87-ec74-4c47-9688-72abd5ad92b8` (~47 min in the queue; eas.json restored, temporary `AuthKey.p8` deleted). ASC
build `261121f0-77c5-4962-beef-4adb29c3140e`: `VALID`, internal state `IN_BETA_TESTING`. Scripts: `/root/ops/iphone-build27/`.

### December 7, 2026 iPhone build 26: MCP Apps in the iPhone app (TestFlight internal; server Go 358e574, unchanged)

Built from `main` at `4951e7cf` (= production `358e574` + its record + the merge of `mobile-mcp-apps`, `1eae78b9`; the
user said yes on 2026-12-07; coordinator Jean a249c63d). An `mcp_app` block now runs its app in the iPhone app:
`react-native-webview` 14.0.1 (new native module, Expo SDK 58 version, no config plugin) loads the server's
`…/mcp-apps/{view}/frame` with the bearer token in the request header only, a private data store (`incognito`, no cache),
the frame's own CSP (`sandbox allow-scripts`, opaque origin); the bridge moved to `packages/api/src/mcpAppBridge.ts`
(shared with web, now sends `platform: mobile`). The page loads once and never navigates; messages count only from the
app's document; writes ask in a native dialog ("Allow once" after 0.6 s). Android and load errors keep the note with
"Open in browser". Design: `.ai/agent-design.md`, I9 "iPhone". No server change (one Go comment path only: same binary,
no deploy). Checks at `1eae78b9`: mobile `tsc` clean, `bun test src` 426 pass / 0 fail (8 new), `packages/api` 96 pass
(bridge 10 + platform check), web `tsc -b` clean, iOS bundle export OK; the demo's plain and official-SDK (ext-apps 2.0.4)
apps ran through the page script and the shared bridge as a top page with the frame CSP in headless Chromium (WebKit
needs system libraries the VM lacks; no device check yet). EAS usage before: Free plan, 3 of 15 iOS; after: 4 of 15, 0 cost.

EAS build `153d83ce-8a0e-4eb9-b6d8-efbc7a52023a`, build number 26 (version 1.0.0, commit `4951e7cf`, ~7 min).
Submission `395acffb-7d71-4397-97c5-417c13ed3379` with the App Manager ASC key (~36 min in the submission queue; eas.json
changed only for the run and restored; the temporary `AuthKey.p8` deleted). ASC build
`c4043ff4-07e6-4e53-b385-2695e2b1b819`: `VALID` ~3 min after the submission, internal state `IN_BETA_TESTING`, external
`READY_FOR_BETA_SUBMISSION` (not submitted). Scripts and logs: `/root/ops/iphone-build26/`.

### December 7, 2026 fast deploy: 358e574, Merge branch 'notifications-after-go': push sent/skipped log lines (no migration)

`deploy/fast-deploy.sh`, deploy id `20261207T143455Z-254216`, log `/root/ops/deploy/runs/20261207T143455Z-358e574/deploy.log`. `main` c7b6503 → 358e574 (5 files; areas: docs ops server).
Checks: go build; go vet + go test (SQLite) on 1 changed + 1 direct dependents; web tsc 0, mobile tsc 0, agent tests 0. Image `orbit:358e574` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 0 migration(s) in 30 ms (expected 0), schema now 20261207132343|154
Switch: snapshot `01a250f0-67b4-78d1-92f9-7f79c2403dc4` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-358e574.sqlite`; schema 20261207132343|154 → 20261207132343|154; sidecar code unchanged; down **23s**.
Smoke: web host ready, app host ready, revision = main, schema 20261207132343|154, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 20s; 3 image+smoke+sidecar dir 164s; 2+3 wall time (parallel) 164s; 4 online database copy 0s; 5 migration dry run 0s; 6 switch 26s; 7 smoke 6s; total 198s.

Rollback:

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback c7b6503
# = stop orbit-agent orbit; install the c7b6503 binary and its proxy copy; start; vm-health.conf.before-358e574 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-c7b6503 /usr/local/bin/orbit
# Only for a data problem (work after 14:37 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-358e574.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 7, 2026 fast deploy: c7b6503, agent: Donna's DMs post only the text (no "On behalf of"); rollback SQL for 3 migrations; what's new (3 migration(s): 20261207115438_agent_workspace_model_access 20261207122823_agent_ask_choice 20261207132343_agent_relays)

`deploy/fast-deploy.sh`, deploy id `20261207T135305Z-241997`, log `/root/ops/deploy/runs/20261207T135305Z-c7b6503/deploy.log`. `main` f21acbb → c7b6503 (78 files; areas: agent docs migrations migrations-postgres mobile ops packages server web).
Checks: go build; go vet + go test (SQLite) on 8 changed (the 49 dependents are over the cap); web tsc 1, mobile tsc 1, agent tests 1. Image `orbit:c7b6503` + `deploy/smoke.sh` PASS.
Dry run on an online copy (unshare -n): applied 3 migration(s) in 101 ms (expected 3), schema now 20261207132343|154
Switch: snapshot `01a250cb-33bf-7820-b3f2-9460b3e55e59` verified, plain copy `/var/backups/orbit/pre-migration/orbit-before-c7b6503.sqlite`; schema 20261207082007|151 → 20261207132343|154; sidecar code swapped (old: `/opt/orbit-agent.before-c7b6503`); down **26s**.
Smoke: web host ready, app host ready, revision = main, schema 20261207132343|154, orbit journal 0 ERROR, sidecar /health, jean-bridge no new failures, OIDC discovery (app host), orbit-hooks OAuth metadata, push/badge 401 (app host), push/badge 401 (local), services active, orbit 0 restarts. Step times: 1 preconditions 2s; 2 checks 117s; 3 image+smoke+sidecar dir 235s; 2+3 wall time (parallel) 235s; 4 online database copy 0s; 5 migration dry run 1s; 6 switch 28s; 7 smoke 6s; total 272s.

Rollback (the rollback SQL files drop the new tables and columns: their data is lost):

```sh
sudo /root/ops/deploy/fast-deploy.sh --rollback f21acbb
# = stop orbit-agent orbit; plain copy, scripts/rollback/20261207132343_agent_relays.sqlite.sql scripts/rollback/20261207122823_agent_ask_choice.sqlite.sql scripts/rollback/20261207115438_agent_workspace_model_access.sqlite.sql newest first; install the f21acbb binary and its proxy copy; /opt/orbit-agent.before-c7b6503 back; start; vm-health.conf.before-c7b6503 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-f21acbb /usr/local/bin/orbit
# Only for a data problem (work after 13:57 UTC is lost), Orbit stopped: copy /var/backups/orbit/pre-migration/orbit-before-c7b6503.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode 600; remove -wal and -shm).
```

### December 7, 2026 upgrade: batch-1207: Donna approval modes and "Always allow", MCP Apps in chat, Auth URL on the app host (2 migrations; Go)

`main` from `8df0c6e0` (production Go `6cddef70` + docs; tag `pre-batch-1207`) to `f21acbbb` (standing approval; the user
also said yes on 2026-12-07 that these migrations end the quick Rust rollback; coordinator Jean a249c63d). Merges `--no-ff`:
`iphone-app-signin-loop` (`27a73fd0`; Apps settings and OIDC discovery give the Auth URL on `ORBIT_PUBLIC_APP_URL`) as
`895812f9`; `agent-approval-modes-go` (`5d05c682`; modes "Ask for everything" / "Ask only for risky actions", "Always allow"
rules, `GET/PUT …/agent/approvals`, rules routes, audit `agent_approval.*`, agent sessions may not post/edit/forward chat
messages; web, iPhone, sidecar text; migration `20261207081621`) as `785a6667`; `mcp-apps-host-go` (`c1c167b2`; MCP Apps
`ui://` in chat, frame route with its own CSP, app call route; migration `20261207082007`) as `b2bbf8d6`, 2 conflicts
resolved: `integrations.go` (keep `toolAction.policy` + `actionOf(…, by)`), web `MessageBody.tsx` (approval card and app
cards both); and the overlap: an app's write now goes through `Approve` with the action's policy (the caller's mode and
rules; the `approval_required` answer carries `always_allow`/`risky`), with a new step in `mcp_apps_flow_test.go` (the rule
lets the next app call run; another member is still asked). What's new 2026-12-07: 3 lines (approvals, apps in chat, Auth
URL) as `f21acbbb`. Sidecar: `src` only (package files unchanged).

Checks on the merged main: `go build ./server/...`, `go vet` clean, `gofmt -l server` empty; `go test ./server/...` SQLite
82 packages ok / 0 failed; Postgres 79 ok + 3 failed only on lost connections (the `orbit-dev-pg` container restarted at
12:45, "recovery mode"), the 3 (`chat`, `databases`, `importpeople`) rerun alone: ok, so 82/82 (3 `orbit_test_*` of the run
dropped). Web `tsc -b` clean, web build ok, web tests 1870 pass / 4 fail under load (`PullOverlay`, `PullListPage`,
`TaskTextFields`; alone 60/60 pass). Mobile `tsc` clean, 416 pass / 0 fail. `packages/api` tsc + 85 pass / 0 fail.
`apps/agent` typecheck clean, 171 tests: 130 pass / 1 fail / 40 skipped (the prompt test timed out at 27.9 s under load;
alone pass in 24.9 s). Browser on a test instance of the merged binary (`orbit:f21acbb`'s `/orbit`, development mode, mock
model): `scripts/mcp-apps-demo/e2e.mjs` 26/26 checks in 2 runs (3 earlier runs during the test load hung the page before
the app card came live; not seen at normal load, see note); approval scripts (`/tmp/aam/shots-go{1,2}.mjs` copies): Always
allow → `agent_approval.rule_created` + `auto_allowed`, mode `risky_only` runs a routine without a question and still asks
for a delete (no Always allow offered). Logs: `/root/ops/batch-1207/`, e2e `/root/ops/batch-1207/e2e/`.

Deploy id `20261207T122934Z-174284` (keep-alive loop). `orbit:f21acbb` (image id
`sha256:12fc44a9fcfa1fee46951a0bfe6abeeb103004ed1f068d7eeece8c4a7cdbf084`, label = the full commit, ~3 min, 191 MB).
`deploy/smoke.sh` PASS. Hot dry run on a production copy inside `unshare -n` (`dryrun.sh`): 2 migrations applied, binary
start + both 0.15 s (sqlite3 CLI alone: 0.053 s + 0.023 s), other tables' counts and old checksums unchanged, integrity ok,
0 FK rows, the new binary serves; rollback rehearsal with a row in each new table and column: `orbit-6cddef7` refuses the
migrated copy (exit 1), `rollback-schema.sql` (`.bail on`) 0.25 s, schema = source, counts unchanged, `6cddef7` migrates 0
and serves; a second rollback run fails at once and changes nothing; the new binary migrates again to the same schema.

Switch (`/root/ops/batch-1207/switch.sh f21acbb`): stop 13:10:03 UTC; snapshot `01a250a0-2c5c-713f-9620-b7112688d4f1` with
`orbit-6cddef7`, verified, `backup-rehearsal.sh` passed; plain copy `/var/backups/orbit/pre-migration/orbit-before-f21acbb.sqlite`
(quick_check ok); stopped dry run on it as above (DRY RUN COMPLETE); config check; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-f21acbb.tgz`, old code `/opt/orbit-agent.before-f21acbb`, new code dir
(`npm ci --omit=dev`, prepared before the window) in; `migrate run` 13:10:57: applied 2, schema 20261207082007 (151); ready
13:10:58 (**55 s down**). Egress proxy: new copy, active. `vm-health.conf`: `PROD_TAG=f21acbb`, `ROLLBACK_TAG=6cddef7`,
`ROLLBACK_BACKUP=01a250a0-…`.

Verified: `orbit`, `orbit-agent`, sandbox egress, `jean-bridge` active, 0 restarts; `/orbit-build.json` revision `f21acbbb…` =
`main`; installed binary = proxy copy = the image's `/orbit`; journal `iPhone push (APNs) is on`, `orbit listening`, 0
WARN/ERROR lines after the start. Sidecar `/health` `{"ok":true,"mock":false,"sandbox":true}`, 0 error lines. `jean-bridge`:
4 `orbit wait failed` lines only inside the down window (13:10:04–13:10:49). **Signed in as David Dusi** (temporary session
rows live, socat TLS hop, read-only `ui-check.ts`, every API write aborted (1 blocked: a `tasks/query` read)): home,
`auth/me` 200; Settings → Agentic → You: Approvals card with both modes ("Ask for everything" on), "Always asks" (8),
"Your Always allow rules" (none), `GET …/agent/approvals` 200; Settings → Apps → Product Development: Auth URL row =
`https://orbit-app.easytomanage.com/oauth/authorize`; a channel renders; 0 API 5xx; logout 204 (both sessions revoked; the
first run's selector was wrong, rerun with a new session); token, pem and socat removed. Screenshots:
`/root/.local/share/com.jean.desktop/pasted-images/batch-1207/`. `vm-health`: disk FAIL (88 %, 9.7 GiB free), known
`r2-backup` FAIL, `script-login` = temporary deploy sessions (revoked), nginx WARN 25 lines / 0 5xx, `git-owner` (chowned).

Note: MCP Apps e2e: under heavy VM load (Go + web tests at once) the thread page hung (main thread busy, no iframe yet) in 3
runs when it was open before the app message came live; 3 runs at lower load passed 26/26. No MCP App integration exists on
production. Watch for it if people report a frozen thread with an app card.

Rollback, Go to Go (back to `6cddef7`; rehearsed on a production copy): the schema step drops the 2 migrations' tables and
columns (approval modes, Always allow rules, the rule offers on open questions, MCP App views) and their `schema_migrations`
rows; messages with an `mcp_app` block stay.

```sh
sudo bash /root/ops/batch-1207/rollback.sh f21acbb
# = stop orbit-agent orbit; copy the DB to /var/backups/orbit/pre-migration/orbit-at-rollback-f21acbb.sqlite;
#   cat /root/ops/batch-1207/rollback-schema.sql | sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite (.bail on; schema back
#   to 20261206185312, 149); install the 6cddef7 binary and its proxy copy; sidecar code from /opt/orbit-agent.before-f21acbb;
#   start orbit, orbit-agent; restart orbit-sandbox-egress; vm-health.conf.before-f21acbb back. The binary line alone:
install -m 755 /usr/local/bin/orbit-6cddef7 /usr/local/bin/orbit
# Only for a data problem (work after 13:10 UTC is lost), Orbit stopped: copy
#   /var/backups/orbit/pre-migration/orbit-before-f21acbb.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode as before;
#   remove -wal and -shm), then install orbit-6cddef7 as above.
```

Rollback to Rust (`b171c16`) is no longer quick: Rust does not know these 2 migrations. It needs the manual database step
first (the Go-to-Go rollback above, or at least `rollback-schema.sql` with Orbit stopped, so the schema is 20261206185312
again), and then `/root/ops/go-cutover/rollback.sh 6cddef7` (Rust binary, job-kind guard). The user accepted this on 2026-12-07.

### December 7, 2026 iPhone build 25: who can use each agent, image viewer swipe and "3 / 12" (TestFlight internal; server Go 6cddef7)

Built from `main` at `b02329d0` (= production `6cddef70`, the Go server, plus its record commit, docs only) after the Go
cutover was recorded (the user said yes to build 25 on 2026-12-07; coordinator Jean a249c63d). Mobile changes since build 24
(`git log 91a9a8089..HEAD -- apps/mobile`, 2 commits): `5bb398f0` "Who can use this agent" access list on internal and external
agent cards (agents not open to you are kept for names but left out of pickers; a DM with such an agent stays readable and
takes no new message), and `7349c51d` swipe through a conversation's images in the image viewer with a "3 / 12" counter. The
freeze, upload and agent card table fixes were already in build 24. The Go server has the access fields
(`agent_unavailable` in the members list, the agent profile access list). Checks at `b02329d0`: mobile `tsc` clean, `bun test
src` 416 pass / 0 fail. No new native module; `app.json`/`eas.json`/`package.json`/entitlements unchanged since build 24, so
`eas build --non-interactive --no-wait` from the main checkout. EAS usage before the build: Free plan, 2 of 15 iOS builds this
month, no overage; after: 3 of 15, 0 cost.

EAS build `0ef3fec2-aef4-4707-b8c9-08f47284ff7b`, build number 25 (version 1.0.0, commit `b02329d0`, ~6 min).
Submission `aeb28084-aef0-4faa-9902-218bfa40bae3` with the App Manager ASC key (~3 min in the submission queue; eas.json
changed only for the run and restored; the temporary `AuthKey.p8` deleted). ASC build
`e2f8cd85-92ab-4b48-a38a-dcec25936ca0`: `VALID` ~3 min after the submission, internal state `IN_BETA_TESTING`, external
`READY_FOR_BETA_SUBMISSION` (not submitted, not in the external group). Scripts and logs: `/root/ops/iphone-build25/`.

### December 7, 2026 upgrade: Go cutover: production runs the Go server (go-port S10), plus picture viewer arrow keys (no migration, no env change)

`main` from `78132b56` (production `b171c16f` + its record; tag `pre-go-cutover`) to `6cddef70`. User decision 2026-12-07 in
Orbit ("switch asap and worst case we roll back"); gate: soak run on a production copy CLEAN
(`/root/ops/go-port/soak/results/2026-12-07.md`); coordinator Jean a249c63d. Merges (no conflicts): `image-viewer-arrow-keys`
(`7349c51d`, web + mobile only: Left/Right, Previous/Next and swipe go through a conversation's pictures, "3 / 12") `--no-ff`
as `da21b269`; `go-port` (`bb138140` = `f35c098d` + the first soak result line) `--no-ff` as `34351bab`; cutover commit
`6cddef70`: `git mv -f Dockerfile.go Dockerfile` (the Rust Dockerfile is gone; the Rust sources stay one week for a Rust
rebuild) + What's new 2026-12-07 (picture viewer; the 2026-11-21 entry drops out). The server is now the Go binary
(`server/cmd/orbit`, web embedded); same schema, same env file, same systemd units, same `/orbit` path in the image.

Checks on the merged main: `go build ./server/...`, `go vet` clean, `gofmt -l server` empty; `go test ./server/...`
SQLite 82 packages ok / 0 failed, Postgres (dev 15432) 82 ok / 0 failed (0 `orbit_t_*` left). Web `tsc -b` clean; web tests
1863 pass / 1 fail (`TaskTextFields.test.tsx` "GitHub issue title is read-only" timed out under load; alone 6/6 pass; the
known 2 TaskList failures passed this time). Mobile `tsc` clean, 416 pass / 0 fail. `apps/agent` typecheck clean, 171 tests:
131 pass / 0 fail / 40 skipped (as S9). Harness `diffh routes`, Rust `orbit-b171c16` vs the image's Go `/orbit`, one fresh
Rust-made DB, `unshare -n`: 609 probed, 606 same, 3 differ (the accepted plain-text file routes), 0 not ported; Go 149
migrations = Rust's. Logs: `/root/ops/go-cutover/`.

Deploy id `20261207T105400Z-96721` (keep-alive loop). `orbit:6cddef7` (image id
`sha256:c49503b6b167bc57d5871ea4435b82eb35cc6e2317400aa973700462353fe907`, label = the full commit): **2 min 34 s** (web
130 s), **191 MB** (Rust 298 MB). `deploy/smoke.sh` PASS. `/orbit egress-proxy --help` from the image works. Hot dry run on
a production copy inside `unshare -n` (Go, production env): config valid, applied 0 migrations, schema unchanged
(20261206185312, 149), quick_check ok.

Switch (`/root/ops/go-cutover/switch.sh 6cddef7`): stop 11:24:34 UTC (the Rust stop waited 30 s: "background services did
not drain within 30 seconds"); snapshot `01a25040-0bdf-7601-b081-19a7372343a7` with `/usr/local/bin/orbit-b171c16`, verified,
`backup-rehearsal.sh` passed; plain copy `/var/backups/orbit/pre-migration/orbit-before-go-6cddef7.sqlite` (quick_check ok);
sidecar data `/var/backups/orbit-agent/orbit-agent-before-6cddef7.tgz`, code `/opt/orbit-agent.before-6cddef7`, new `src`
(What's new; package files unchanged; the 2026-12-06 app-host line was missing in the installed copy, now there); stopped dry
run 0 migrations; Go `config check` passed; ready 11:25:38 (**64 s down**). Sandbox egress proxy: the Go binary, restarted,
active. `/usr/local/bin/orbit-b171c16` (Rust) kept. `vm-health.conf`: `PROD_TAG=6cddef7`, `ROLLBACK_TAG=b171c16`,
`ROLLBACK_BACKUP=01a25040-…`.

Verified: `orbit`, `orbit-agent`, sandbox egress, `jean-bridge` active, 0 restarts; `/orbit-build.json` revision
`6cddef70…` = `main`; installed binary = proxy copy = the image's `/orbit`; schema 20261206185312 (149). Journal: `iPhone push
(APNs) is on`, `orbit listening`, 0 warnings. Admin → Storage (now with network, real R2): `checking` false, `files_to_move` 0,
`move_error` null; Wellrox's own bucket `wellrox-files` the same; journal has no S3/bucket line. **Signed in as David Dusi**
(temporary session row live, socat TLS hop, read-only `ui-check.ts`, every API write aborted (1 blocked: page visit)): home,
`auth/me` 200, a channel with pictures: viewer "19 / 19", ArrowLeft → "18 / 19", picture loaded; a doc, a task (GEN-34), a
Drive folder, Settings → Agentic, Settings → API & MCP render; their GETs 200; 0 API 5xx; logout 204, session revoked, token,
pem and socat removed. Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/go-cutover/`. Donna sidecar: `/health`
200 (`sandbox: true`), its long poll of `/api/internal/agent/inputs` renews (new connection to :8000), 0 error lines.
`jean-bridge`: 3 `orbit wait failed` lines only inside the down window (11:25:04–11:25:34), none after; new connection to
:8080. App host `https://orbit-app.easytomanage.com/health/ready` 200; native `POST /api/v1/auth/login` (fake email, wrong
password) 401 `invalid_credentials`; OIDC discovery on the app host 200, issuer `https://orbit.easytomanage.com`; on
orbit-hooks 404 from the gateway's allow list (not passed to Orbit, as before; Go itself answers 200 with the same issuer);
orbit-hooks `/.well-known/oauth-authorization-server` 200, `POST /mcp` without a token 401; `/api/v1/push/badge` without auth
401 (app host and local). `vm-health`: nginx WARN = 22 "Connection refused" lines in the switch window, 0 5xx; known
`r2-backup` FAIL; `script-login` = temporary deploy sessions (revoked); `git-owner` (chowned after).

Watch 11:25:38–11:44 UTC (18 min, one sample a minute, `watch.sh` → `watch.log`): 0 restarts, all 4 services active;
orbit memory (cgroup) 40–65 MiB, RSS 92–117 MiB (Rust before: cgroup 216 MiB after 3 h, RSS 73 MiB); CPU 33 s in 18 min
(~1.8 s/min incl. start; Rust ~1.3 s/min); 0 new nginx error lines; jobs since the switch: `file.preview.backfill`,
`drive.maintenance` succeeded, 0 failed/dead; 7 schedule kinds as before. Journal: 0 ERROR; 6 WARN = `GET /api/v1/image`
502 (external preview picture unavailable; Rust gave 23 of the same in its last 3 h): not a regression. Note: Orbit logs
JSON, so `journalctl -p warning` shows 0: count `"level":"WARN"` lines instead. APNs pushes sent ("APNs took the iPhone
push", 5). `jean-bridge` delivered a real DM to the coordinator at 11:41 (status running → idle), no error after the window.
Sidecar 0 error lines. Result: **no rollback**. After the watch: `backup.scheduled` on Go 12:08:41 succeeded (1 attempt): it
listed the R2 bucket and made no snapshot (daily schedule, last snapshot 11:25 = the switch's); `GET /api/v1/admin/backups`
(second temporary session, logout 204) 200, 16 snapshots, all `location: s3`. notion.cleanup succeeded. Not seen yet: the
first snapshot Go writes (due ~2026-12-08 11:25) and the weekly integrity check on production (14:08 today; the S4c FTS fix).

Rollback to Rust `b171c16` (no schema step: Go applied no migration; data written by Go stays valid). **Since batch-1207
(2026-12-07 13:10 UTC, 2 migrations) this needs the manual database step of batch-1207 first (its `rollback-schema.sql`, see
there).**

```sh
sudo bash /root/ops/go-cutover/rollback.sh 6cddef7
# = stop orbit-agent orbit; delete queued/running jobs of kinds Rust does not know (Rust's 16 kinds); install the b171c16
#   binary and its proxy copy; sidecar src from /opt/orbit-agent.before-6cddef7; start orbit, orbit-agent; restart
#   orbit-sandbox-egress; vm-health.conf.before-6cddef7 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-b171c16 /usr/local/bin/orbit
# Only for a data problem (work after 11:24 UTC is lost), Orbit stopped: copy
#   /var/backups/orbit/pre-migration/orbit-before-go-6cddef7.sqlite over /var/lib/orbit/orbit.sqlite (owner orbit, mode as
#   before; remove -wal and -shm), then the rollback above. Keep orbit-b171c16 and orbit:b171c16 until 2026-12-14.
```

### December 7, 2026 upgrade: Slack-style webhook lone-mark fix (upstream ef3cbaad port), code only (no migration, no env change)

`main` from `2b47a781` (production `b1933fe8` + its record commit) to `b171c16f` (standing approval of 2026-12-04; user approved
the upstream item on 2026-12-07; coordinator Jean a249c63d). `slack-webhook-marker-fix` (`779ea755`, 1 commit) merged `--no-ff`
as `b171c16f`. Fix: `restore_tokens` (`apps/server/src/repositories/chat/slack.rs`) copied the text before a private-use start
mark (U+E000) with no end mark, then copied it again: a Slack-style webhook text with such a stray mark showed that text twice.
Now the rest is kept from the mark, as in upstream's Go `restoreTokens` (ef3cbaad). Unit test with upstream's cases
(`slack::tests::a_lone_token_mark_keeps_the_text_once`). The `go-port` branch already has the fix and the tests (from upstream):
no commit there. Small fix: no What's new line. No env, nginx, gateway or sidecar change (`ORBIT_PUBLIC_APP_URL` stays set).

Checks on the merged main (`CARGO_PROFILE_DEV_DEBUG=0`, via `orbit-build`): lib tests server 407 passed / 1 ignored (406 + the
new test); `it` suites chat_apps, public_hooks_url, support_api: SQLite 21 passed / 0 failed, Postgres the same (my 2 `orbit_t_*`
databases dropped). Clippy `-p orbit-platform -p orbit-server --all-targets`: 0 errors, the same 21 warnings as b1933fe, none in
`slack.rs`. No web/agent/mobile diff: no web build. `target/` deleted. Logs: `/root/ops/slack-marker/`.

Deploy id `20261207T072156Z-4183902` (keep-alive loop). `orbit:b171c16` (image id
`sha256:4e1f8c471298de670c1b84e698109ce15e8bde20bd2161421a236902cd14654b`, label = the full commit): release compile 18 min 21 s.
`deploy/smoke.sh` passed. Hot dry run on a copy of production: applied 0 migrations, schema unchanged (20261206185312, 149),
quick_check ok.

Switch (`/root/ops/slack-marker/switch.sh b171c16`): stop 08:31:40 UTC; snapshot `01a24fa1-c377-7274-ac75-1c8a09676f5d` with
`/usr/local/bin/orbit-b1933fe`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-b171c16.sqlite`; stopped dry run 0 migrations; ready 08:32:41 (61 s down).
Sidecar not touched. Sandbox egress proxy: new binary, restarted. `vm-health.conf`: `PROD_TAG=b171c16`, `ROLLBACK_TAG=b1933fe`,
`ROLLBACK_BACKUP=01a24fa1-…`.

Verified: `orbit`, `orbit-agent`, sandbox egress, `jean-bridge` active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `b171c16f…` = `main`; installed binary =
proxy copy = the image's `/orbit`; production schema 20261206185312 (149), quick_check ok. Journal since 08:32: 0 errors.
**Signed in as David Dusi** (1 temporary session row inserted live, socat TLS hop on 127.0.0.1:8443, read-only `ui-check.ts`, every
API write aborted, 0 writes tried): `/chat` and the first conversation render, conversations GET 200 (22), messages GET 200,
`/chat/threads` renders; 2 GETs `/api/v1/image` answered 502 (`image_unavailable`, an external preview image: the old binary
gave the same 81 times in 14 days, last at 08:14, so not from this deploy); `POST /auth/logout` 204, session revoked, token,
pem and socat removed. Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/slack-marker-deploy/`. `vm-health`: as
after b1933fe (nginx WARN = switch window, 0 5xx; known `r2-backup` FAIL; `script-login` = temporary sessions of the deploys,
revoked; `git-owner`), plus `disk` FAIL 86 % (10.9 GiB free) before `orbit-deploy cleanup --apply`.

Rollback to `b1933fe` (no schema step):

```sh
sudo bash /root/ops/slack-marker/rollback.sh b171c16
# = stop orbit-agent orbit; install the b1933fe binary and its proxy copy; start orbit, orbit-agent; restart
#   orbit-sandbox-egress; vm-health.conf.before-b171c16 back. The binary line alone:
install -m 755 /usr/local/bin/orbit-b1933fe /usr/local/bin/orbit
```

### December 6, 2026 upgrade: Go schema bridge (Go port S0), 2 migrations, Rust server only

`main` from `a319ab14` (tag `pre-go-bridge-merge`; production `e1622cbf` + its record commits) to `b1933fe8` (standing approval of
2026-12-04; coordinator Jean a249c63d). `go-schema-bridge` (`50980a4a`, 1 commit) merged `--no-ff` as `b1933fe8` (no conflicts).
Migrations `20261206185311_go_bridge_upstream_tables` (56 upstream tables: mail, importers, sign-in providers, identities,
APNs/FCM devices, custom pages, alerts, used_trials; 86 indexes, 12 triggers, FTS5 `mail_search` with 4 shadow tables, seed row
`mail_certificate`) and `20261206185312_go_bridge_shared_columns` (24 columns in shared tables with upstream's fill rules,
trigger `member_project_grants_fill_workspace`, `workspace_exports_one_active` now per (workspace, requester, mode)). The Rust
server does not read them; it now also writes `notifications.github_actor_login`, and blob cleanup counts the 3 `mail_*` file
tables. Nothing visible: no What's new line. No env, nginx, gateway or sidecar change (`ORBIT_PUBLIC_APP_URL` stays set). Go
is NOT on production. Details: `.ai/go-port.md`.

Checks on the merged main (no web/agent/mobile diff: web tests not run, web build only): platform `database` 56, `backup` 23,
`files` 25, `integrity` 4 passed on SQLite and on Postgres; server, 22 suites of `it` (notifications_api, github_notifications,
github_comments, github_connect, github_pulls, github_reviews, export_api, workspace_export_api, workspaces_api,
workspace_roles_api, attachments_api, page_files_api, push_api, push_devices_api, support_api, account_api, profiles_api,
storage_api, workspace_storage_api, public_api, openapi_contract, guest_access): SQLite 330 passed / 0 failed; Postgres the same
(my 74 `orbit_t_*` databases dropped); lib tests platform 74 + server 406 passed / 1 ignored. Clippy `-p orbit-platform -p
orbit-server --all-targets`: 0 errors, the same 21 warnings as e1622cb, none in the changed files. `target/` deleted. Logs:
`/root/ops/go-bridge/`.

Deploy id `20261206T200821Z-3684675` (keep-alive loop). `orbit:b1933fe` (image id
`sha256:fc8e4a5c4a83b2239c04287ffabcdc5aaf7f636afc6a67917cb8f7f8d0c0e971`, label = the full commit): release compile 19 min 7 s.
`deploy/smoke.sh` passed. Dry run on a full copy of production (`dryrun.sh`, 26 MB, 212 tables, 32857 rows): applied 2 migrations
in 0.27 s with the binary start (alone with the sqlite3 CLI: part 1 0.037 s, part 2 0.154 s); second run applied 0; schema
20261206185312 (149 rows); counts of all other tables and old checksums unchanged; 60 new tables, 86 indexes, 12 triggers, 1 seed
row; 24 new columns, 0 removed; changed objects outside the new tables = exactly the 10 altered tables + 2 new indexes + the
export index + the grants trigger; fill rules ok (4/4 workspaces `trial_started_at = created_at`, 1 owner with a user trial, 1/1
`files_s3_*` copied; production has 0 GitHub notices and 0 exports); integrity ok, 0 FK rows; new binary serves (netns).
**Rollback rehearsal** (`rollback-schema.sql`, `.bail on`, 24 `DROP COLUMN` after their 2 indexes, the export index restored, the
trigger, 56 `DROP TABLE`, the 2 `schema_migrations` rows): with a value in `users.pronouns`, e1622cb refused the migrated copy
(exit 1); rollback 0.91 s; schema (every `sqlite_master` row and SQL text) and columns equal to the source; counts unchanged;
e1622cb applied 0 and served (ready 200, 0 errors); integrity ok, 0 FK rows; migrating again gave the same schema. The
stopped dry run in the window gave the same (2 migrations 0.235 s, rollback 0.76 s).

Switch (`/root/ops/go-bridge/switch.sh b1933fe`): stop 21:33:11 UTC; snapshot `01a24d46-e45b-710a-9cae-2279278ffea1` with
`/usr/local/bin/orbit-e1622cb`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-b1933fe.sqlite`; stopped dry run + rollback rehearsal passed; ready 21:34:14
(63 s down; the 2 migrations ran at start). Sidecar not touched. Sandbox egress proxy: new binary, restarted. `vm-health.conf`:
`PROD_TAG=b1933fe`, `ROLLBACK_TAG=e1622cb`, `ROLLBACK_BACKUP=01a24d46-…`.

Verified: `orbit`, `orbit-agent`, sandbox egress, `jean-bridge` active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `b1933fe8…` = `main`; installed binary =
proxy copy = the image's `/orbit`; production schema 20261206185312 (149), quick_check ok, 0 FK rows. Journal since 21:34: 0
errors, 2 start-up warnings ("allowed origin without a port", also at the 16:13 restart: not from this deploy). **Signed in as
David Dusi** (2 temporary session rows inserted live, socat TLS hop on 127.0.0.1:8443, read-only `ui-check.ts`, every API write
aborted; `POST tasks/query` allowed = a list read): `/tasks` lists tasks (query 200), `/activity` + notifications GET 200 (43),
`/settings/export` + exports GET 200, `/profile/github`; in Slate `/settings/github`, the project pulls page (shows "upgrade the
GitHub App": Slate's app `NeedsRecreate`, as before), notifications 200; 0 API GETs with 5xx; `POST /auth/logout` 204, both
sessions revoked, token, pem and socat removed. Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/go-bridge-deploy/`.
`vm-health`: the same as after e1622cb (nginx WARN = switch window, 0 5xx; known `r2-backup` FAIL; `script-login` = temporary
sessions of today's deploys, revoked; `git-owner` = older root files in `.git`).

Rollback to `e1622cb` (schema step first: e1622cb refuses the bridge versions; lost: only data in the bridge tables/columns,
which the Rust server does not read):

```sh
sudo bash /root/ops/go-bridge/rollback.sh b1933fe
# = stop orbit-agent orbit; plain copy orbit-before-rollback-to-e1622cb.sqlite; rollback-schema.sql piped by root to
#   sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite; install -m 755 /usr/local/bin/orbit-e1622cb /usr/local/bin/orbit;
#   also the proxy copy; start orbit, orbit-agent; restart orbit-sandbox-egress; vm-health.conf.before-b1933fe back
# Only for a data problem (work after 21:33 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then this binary line (no schema step):
install -m 755 /usr/local/bin/orbit-e1622cb /usr/local/bin/orbit
```

### December 6, 2026 upgrade: "Sign in with Orbit" from the phone app host, code only (no migration, no env change)

`main` from `4fb5d0ab` (tag `pre-app-host-merge`; production `5a95843e` + its record commit) to `e1622cbf` (standing approval of
2026-12-04; coordinator Jean a249c63d). `app-oauth-login-origin` (`563765fe`, 1 commit) merged `--no-ff` as `e1622cbf` (no
conflicts). With `ORBIT_PUBLIC_APP_URL` set, the app host accepts only the browser login (password + two-factor, no passkey;
`passkeys_enabled` false there), its session cookie counts only on `/oauth/authorize`, `/oauth/authorize` without a session
sends the login to the app host (in Orbit's frame: on to the public origin), the frame CSP allows the app host; `iss` stays
`ORBIT_PUBLIC_ORIGIN`. Without the setting every new path is off (test `without_an_app_host_browser_sign_in_stays_on_the_public_origin`).
This deploy does NOT set it (it needs the owner's GitHub App callback first). No What's new line: nothing visible changes
until `enable.sh`; add the line then. No env, nginx, gateway or sidecar change (no `apps/agent` diff since 5a95843).

Checks on the merged main: web `tsc -b` + build ok; `bun test src` 1857 pass / 4 fail / 1 error: the 2 known TaskList bulk
tests (fail alone too, as before) and 2 load flakes (`TaskTextFields` "GitHub issue title read-only", `PullListPage` "connect
prompt": 10/10 pass alone); no web source change in the merge. Server, 13 suites of `it` (apps_api, oauth_api, two_factor_api,
app_smoke, account_api, member_suspension, email_api, github_connect, mcp_api, public_api, openapi_contract, guest_access,
public_hooks_url): SQLite 209 passed / 0 failed; Postgres the same (my 22 `orbit_t_*` databases dropped; 26 older ones of
other runs kept); lib tests platform 74 + server 406 passed / 1 ignored. Clippy `-p orbit-platform -p orbit-server
--all-targets`: 0 errors, the same 21 warnings as 5a95843 (lib 18, `it` 2, lib test 1), none in the changed files. `target/`
deleted. Logs: `/root/ops/app-host/`.

Deploy id `20261206T150725Z-3534651` (keep-alive loop). `orbit:e1622cb` (image id
`sha256:d83bb7f6ef601e4a3d00b66bdf23255a72a62936f7644422017097260d34c23e`, label = the full commit): Orbit crates 19 min 29 s.
`deploy/smoke.sh` passed. Hot dry run on a copy (`dryrun.sh`): schema 20261206073755 (147 rows), applied 0 migrations, schema
unchanged, quick_check ok; the stopped dry run in the window the same.

Switch (`/root/ops/app-host/switch.sh e1622cb`; it refuses to run if `ORBIT_PUBLIC_APP_URL` is in `orbit.env`): stop 16:09:42 UTC;
snapshot `01a24c1e-b40f-704a-9679-079267c9b65a` with `/usr/local/bin/orbit-5a95843`, verified, `backup-rehearsal.sh` passed;
plain copy `/var/backups/orbit/pre-migration/orbit-before-e1622cb.sqlite`; ready 16:10:31 (49 s down). Sidecar not touched.
Sandbox egress proxy: new binary, restarted. `vm-health.conf`: `PROD_TAG=e1622cb`, `ROLLBACK_TAG=5a95843`, `ROLLBACK_BACKUP=01a24c1e-…`.

Verified: `orbit`, `orbit-agent`, nginx, sandbox egress, app gateway, `jean-bridge` active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `e1622cbf…`; installed binary = proxy copy =
the image's `/orbit`. Journal since 16:10:10: 0 warnings, 0 errors. Same answers as before the switch (taken at 15:20 on 5a95843):
`https://orbit-app.easytomanage.com/oauth/authorize?…client_id=orbit-app-01a19660-…` without a session → 303 to
`https://orbit.easytomanage.com/login?return_to=…`; with `Sec-Fetch-Dest: iframe` → 200 (framed `login_required`);
`/api/v1/auth/options` `passkeys_enabled: true` on both hosts; native `POST /api/v1/auth/login` on the app host (no Origin,
fake email, wrong password) → 401; the same with `Origin: https://orbit-app.easytomanage.com` → 403 (as before: no app host set).
OIDC discovery `issuer` = `https://orbit.easytomanage.com`. MCP on orbit-hooks unchanged: `/.well-known/oauth-authorization-server`
issuer `https://orbit-hooks.easytomanage.com`, authorize on `orbit.easytomanage.com`, token/register/revoke on orbit-hooks;
protected resource `…/mcp`; `POST /mcp` without a token 401. **Signed in as David Dusi** (temporary session row inserted live,
socat TLS hop on 127.0.0.1:8443, read-only `ui-check.ts`, every API write aborted (`tasks/query`, by the app)): bearer and
cookie `GET /api/v1/auth/me` on the app host 200; signed-out `/login` on the public origin shows email, password, Sign in and
the passkey button; with the cookie `/tasks` loads, `auth/me` 200, revision ok; `POST /auth/logout` 204, session revoked (bearer
then 401), token, pem and socat removed. Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/app-host-deploy/`.
`vm-health`: nginx WARN = the switch window (11 connection-refused lines, 0 other lines, 0 5xx), the known `r2-backup` FAIL,
`script-login` = the temporary sessions (revoked), `git-owner` = older root files in `.git` (mine chowned back).

Turn on later (NOT run; after the owner's steps 1 and 2 in the "Phone app host" bullet at the top):
`sudo bash /root/ops/app-host/enable.sh --owner-steps-done` = back up `orbit.env` to `/etc/orbit/orbit.env.before-app-host`, add
`ORBIT_PUBLIC_APP_URL=https://orbit-app.easytomanage.com`, `orbit config check`, `systemctl restart orbit`, readiness on both
hosts, then the app host's `/oauth/authorize` without a session must answer 303 to `https://orbit-app.easytomanage.com/login?…`,
`passkeys_enabled` false there and true on the public origin; on any failure it restores the backup and restarts. Undo:
`sudo bash /root/ops/app-host/disable.sh` (restores the backup, keeps the enabled file as `orbit.env.app-host-enabled`, restarts,
checks the redirect is back on the public origin). Step 3 (owner): "Sign in with Orbit" on the iPhone.

Rollback to `5a95843` (no schema step: no migration; nothing is lost). If `enable.sh` ran, run `disable.sh` first:

```sh
sudo bash /root/ops/app-host/rollback.sh e1622cb
# = stop orbit-agent orbit; install -m 755 /usr/local/bin/orbit-5a95843 /usr/local/bin/orbit; also the proxy copy;
#   start orbit, orbit-agent; restart orbit-sandbox-egress; vm-health.conf.before-e1622cb back
# Only for a data problem (work after 16:09 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary line.
```

### December 6, 2026 upgrade: support replies through Cloudflare Email Service SMTP + secret paths redacted in logs (no migration)

`main` from `76c43103` (production `c9615ba7` + its record commit) to `5a95843e` (standing approval of 2026-12-04; coordinator Jean
a249c63d). First `4338e5b1` on main: security fix (Medium): the request log span and the timeout/failure logs of
`crates/platform/src/http/mod.rs` wrote the full path, so the support hook secret reached the journal. New
`crates/platform/src/http/log_path.rs` `redact_path` (logs only; routing, responses and problem `instance` unchanged) writes
`[redacted]` for the secret segment of `/api/v1/hooks/support/{mailbox_id}/{secret}`, `/api/v1/hooks/chat/{webhook_id}/{secret}`,
`/api/v1/hooks/chat/{webhook_id}/responses/{token}`, `/api/v1/public/drive/shares/{token}[/…]`, `/api/v1/push/devices/{token}`
and the web page `/s/{token}`; 2 unit tests. Logs never had the query string (`uri().path()` only; invitation, recovery and
OAuth tokens are in queries or bodies). Other hooks checked: chat events `/hooks/chat/{id}/messages` (no secret in the path),
external agent / LogicPair push (outbound only), Discord/GitHub/Stripe webhooks (signed headers). Then tag
`pre-helpdesk-merge` (= `4338e5b1`), `helpdesk-info-mailbox` (`4e8c368d`, 1 commit) merged `--no-ff` as `0624d3de` (no
conflicts): support replies through Cloudflare Email Service SMTP (`smtp.mx.cloudflare.net:465` TLS, user `api_token`), the
`250` answer's Message-ID saved for threading, Cloudflare error texts, web "Reply server" preset buttons, `docs/support.md`.
Then `5a95843e`: What's new `## 2026-12-06` (1 more line; 8 entries kept). No env, nginx or gateway change. Sidecar: `src` only.

Journal before the fix (not changed: no vacuum, no edit): 2 lines of 2026-11-19 (13:11 and 13:34, "support email made a
ticket") hold the `info@wellrox.com` mailbox's inbound secret in the span path. The 4 `/hooks/chat/…` lines in 30 days are
`/messages` (no secret). The hooks gateway logs MCP routes only; the main nginx log has no hook paths. Open: rotate the inbound
URL (Make new URL) together with the Cloudflare Email Worker (owner step), or let the journal age out.

Checks on the merged main: web `tsc -b` + build ok, lint 0 errors (61 warnings), `bun test src` 1858 pass / 3 fail (the 2 known
TaskList bulk tests, and `TaskTextFields` under load: 6/6 alone); `apps/agent` tsc ok, `node --test` 131 pass / 0 fail / 40
skipped. Server, 8 suites of `it` (support_api 13, chat_apps 6, public_hooks_url 2, webhooks_api 6, drive_shares_api 4,
external_agents 19, public_api 39, openapi_contract 19): SQLite 108 passed / 0 failed; Postgres the same (my 5 `orbit_t_*`
databases dropped; 27 older ones of other runs kept); lib tests platform 72 (incl. the 2 `log_path` tests) + server 406 (incl.
9 `outbound`) passed / 1 ignored. Clippy `-p orbit-platform -p orbit-server --all-targets`: 0 errors, 21 warnings (lib 18, `it`
2, lib test 1), none in the changed files; not fixed. `target/` deleted. Logs: `/root/ops/helpdesk-cf/`.
Test instance (the image's binary, seeded DB, port 4748 in a netns, `seeded.sh`): a fake support hook and a fake chat hook got
404; with `RUST_LOG=orbit_platform::http=debug` the "http request" lines show `…/hooks/support/<id>/[redacted]` and
`…/hooks/chat/<id>/[redacted]`, 0 lines with the fake secret; Project settings → Support email: "Reply server:" with
Microsoft 365 (pressed) and Cloudflare Email Service; a click fills `smtp.mx.cloudflare.net`, 465, TLS (465), `api_token`
(nothing saved; every write blocked).

Deploy id `20261206T121301Z-3467036` (keep-alive loop; the old agent-access keep-alive loop, which only logged "lock not held",
stopped). `orbit:5a95843` (image id `sha256:01265722274c5619ef24d892491f145b3aaa260968e9a539202629dea5e95c61`, label = the full
commit): Orbit crates 18 min 55 s. `deploy/smoke.sh` passed. Hot dry run on a copy (`dryrun.sh`): schema 20261206073755 (147
rows), applied 0 migrations, schema unchanged, quick_check ok; the stopped dry run in the window the same.

Switch (`/root/ops/helpdesk-cf/switch.sh 5a95843`): stop 13:06:04 UTC (the stop took 30 s); snapshot
`01a24b76-9f4b-7786-856e-2c2cbff1c769` with `/usr/local/bin/orbit-c9615ba`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-5a95843.sqlite`; sidecar data `/var/backups/orbit-agent/orbit-agent-before-5a95843.tgz`,
old code `/opt/orbit-agent.before-5a95843`; ready 13:07:01 (57 s down). Sandbox egress proxy: new binary, restarted.
`vm-health.conf`: `PROD_TAG=5a95843`, `ROLLBACK_TAG=c9615ba`, `ROLLBACK_BACKUP=01a24b76-…`.

Verified: `orbit`, `orbit-agent`, nginx, sandbox egress, hooks gateway, `jean-bridge` active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `5a95843e…`; installed binary = proxy copy =
the image's `/orbit`; `/opt/orbit-agent/src` = `main`. Journal since 13:06:30: 0 errors, only the known startup WARN lines. Jean
bridge: 2 "orbit wait failed" lines in the window, then a live connection to 127.0.0.1:8080. Fake support hook from outside
(`POST https://orbit-hooks.easytomanage.com/api/v1/hooks/support/<new UUID v7>/<43 random chars>`): Orbit's
`support_mailbox_not_found` 404; the journal has 0 lines with the fake secret or id (production logs at `info`: a 404 writes no
line; the redacted form shows in lines written inside a request, as in the test instance). **Signed in as David Dusi**
(temporary session row inserted live, socat TLS hop on 127.0.0.1:8443, read-only `ui-check.ts prod`, every API write aborted
(`tasks/query`, by the app), `POST /auth/logout` 204, session revoked, token, pem and socat removed): revision ok; Support
project → Project settings → Support email shows "Reply server:" with Microsoft 365 (pressed, the saved host) and Cloudflare
Email Service; a click fills the 4 fields; not saved (the mailbox row still has `smtp.office365.com`, updated 2026-11-19).
Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/helpdesk-cf-deploy/`. `vm-health`: nginx WARN = the switch window
(12 connection-refused lines, 0 other lines, 0 5xx), the known `r2-backup` FAIL, `script-login` = the temporary sessions (revoked),
`git-owner` = older root files in `.git` (mine chowned back). Not done: a real reply through Cloudflare (needs the owner's
Cloudflare onboarding and API token).

Rollback to `c9615ba` (no schema step: no migration; nothing is lost):

```sh
sudo bash /root/ops/helpdesk-cf/rollback.sh 5a95843
# = stop orbit-agent orbit; install -m 755 /usr/local/bin/orbit-c9615ba /usr/local/bin/orbit; also the proxy copy;
#   /opt/orbit-agent.before-5a95843 back; start orbit, orbit-agent; restart orbit-sandbox-egress; vm-health.conf.before-5a95843 back
# Only for a data problem (work after 13:06 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-5a95843.tgz
```

### December 6, 2026 upgrade: "Who can use this agent" access list for internal and external agents (1 migration)

`main` from `91a9a808` (tag `pre-agent-access-merge`; production `b8e6e32f` + 2 docs commits) to `c9615ba7` (standing approval of
2026-12-04; coordinator Jean a249c63d). `agent-access-list` (`5bb398f0`, 1 commit) merged `--no-ff` as `fc242f18` (no conflicts).
Then `c9615ba7`: What's new `## 2026-12-06` (1 line: Settings → Agentic → Agents, choose who can use each agent; 8 entries kept) and
`bun.lock` (it lacked `@orbit/database` in the mobile workspace; `bun install` added it, no package changes). Feature: on each agent's
card (internal and external, not the default agent) "Who can use this agent": Everyone in the workspace / Only selected people; the
server refuses DMs, mentions, the inputs queue, task assign/comment runs, routines and card clicks for people not on the list;
members API flag `agent_unavailable`; web and iPhone UI (the iPhone part comes with its next build). Migration (SQLite + Postgres)
`20261206073755_agent_access_list`: `agent_profiles.selected_users_only` (0 = Everyone) + table `agent_profile_users`. Sidecar: `src`
only (whats-new.md), no `npm ci`. No env, nginx or gateway change. Donna's About Orbit text does not yet describe the access list.

Checks on the merged main: web `tsc -b` + build ok, lint 0 errors (61 warnings), `bun test src` 1858 pass / 3 fail (the 2 known
TaskList bulk tests, and `TaskTextFields` under load: 6/6 alone); mobile `tsc` ok, `bun test src` 416 pass / 0 fail, iOS `expo export`
ok (private `TMPDIR`); `packages/api` tsc ok, 83 pass; `apps/agent` tsc ok, `node --test` (Node 24) 131 pass / 0 fail / 40 skipped.
Server, 14 suites of `it` (agent_profiles, agent_task_runs, external_agents, agent_api, chat_api, chat_live, scheduled_api,
routine_scripts, guest_access, private_projects, public_api, workspace_roles_api, openapi_contract, member_suspension): SQLite 231
passed / 0 failed / 1 ignored; Postgres the same (my 41 `orbit_t_*` databases dropped after; 27 older ones of other runs kept); lib
tests platform 70 + server 404 passed / 1 ignored. Clippy `-p orbit-server --all-targets`: 0 errors, 21 warnings (lib 18, `it` 2, lib
test 1); none in the branch's lines (`git blame`: older commits); not fixed. `target/` deleted. Logs: `/root/ops/agent-access/`.

Deploy id `20261206T085900Z-3389696` (taken before the merge; keep-alive loop). `orbit:c9615ba` (image id
`sha256:5d4563ef5b97027a1c74cd2d2949d644f16268ef5b04dcbe6301206a54fa81cb`, label = the full commit): `cargo chef cook` layer CACHED,
Orbit crates 18 min 34 s, web 2.6 min, ~19 min in all. `deploy/smoke.sh` passed. Hot dry run on a copy (`/root/ops/agent-access/dryrun.sh`;
netns, S3 cleared, copy deleted after): source schema 20261204090642 (146 rows), 211 tables, 32,535 rows, 9 agents (5 external, 1
deleted), 26 MB; applied 1 then 0 (0.04 s with binary start; the migration alone with the `sqlite3` CLI 0.017 s), schema
20261206073755 (147 rows), 1 new table (0 rows), **agents Everyone: 9 of 9**, every other schema object, the counts of all other tables
and the old checksums unchanged, integrity_check ok, 0 foreign-key rows, the new binary serves (0 errors). Rollback rehearsal with one
agent on Only selected people and one people row: b8e6e32 refuses (exit 1), `rollback-schema.sql` (`.bail on`; 0.04 s), schema equal
to the source, counts unchanged, b8e6e32 migrates 0 and serves, migrate again equal. The stopped dry run in the switch window gave the
same results (0.04 s; CLI 0.020 s; rollback 0.04 s; 9 of 9 Everyone).

Switch (`/root/ops/agent-access/switch.sh c9615ba`): stop 10:03:39 UTC (the stop took 20 s); snapshot
`01a24acf-73d8-7308-9653-f3f416d1382e` with `/usr/local/bin/orbit-b8e6e32`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-c9615ba.sqlite`; stopped dry run passed; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-c9615ba.tgz` (with `pi.sqlite`), old code `/opt/orbit-agent.before-c9615ba`; ready
10:04:33 (54 s down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=c9615ba`,
`ROLLBACK_TAG=b8e6e32`, `ROLLBACK_BACKUP=01a24acf-…`.

Verified: `orbit`, `orbit-agent`, nginx, sandbox egress, `jean-bridge` active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `c9615ba7…`; installed binary = `orbit-c9615ba` =
proxy copy = the image's `/orbit`; `/opt/orbit-agent/src` = `main`; schema 20261206073755 (147 rows), quick_check ok, 9 agents with
`selected_users_only` 0, `agent_profile_users` 0 rows; sidecar `/health` ok (`mock: false`). Journal since 10:04: 0 errors, only the
known startup WARN lines. Jean bridge: 3 "orbit wait failed: ECONNREFUSED" lines in the window (10:03:59-10:04:29), none after; a
new connection to 127.0.0.1:8080 (long poll) from 10:04:44. **Signed in as David Dusi** (temporary session row inserted live, socat TLS
hop on 127.0.0.1:8443, read-only Playwright `ui-check.ts`, every API write aborted (`tasks/query` and a mark-read, both by the app),
`POST /auth/logout` 204, session revoked, token, pem and socat removed): revision ok; `GET members` 200, 14 rows, all
`agent_unavailable: false`; Settings → Agentic → Agents: Jean's card says "Everyone can use it", its Edit dialog shows "Who can use
this agent" with "Everyone in the workspace" pressed (Escape, nothing saved); David's DMs with Jean and Arthur open, `GET messages` 200,
the composer shows, no "agent unavailable" notice (no message sent). 0 console errors besides the 2 aborted writes. Screenshots:
`/root/.local/share/com.jean.desktop/pasted-images/agent-access-deploy/`. `vm-health`: nginx WARN = the switch window (33
connection-refused lines 10:03:48-10:04:32, 0 other lines, 0 5xx), the known `r2-backup` FAIL, `script-login` = the temporary session
(revoked), `git-owner` = older root files in `.git` (mine chowned back). Not done: an agent set to Only selected people on production
(a write; checked on the copy and in the tests), the iPhone app (comes with its next build).

Rollback to `b8e6e32` (schema step first: b8e6e32 refuses unknown migrations; lost: every agent's access list, so all agents are open
to everyone in their workspace again):

```sh
sudo bash /root/ops/agent-access/rollback.sh c9615ba
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-b8e6e32.sqlite;
#   cat /root/ops/agent-access/rollback-schema.sql | sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite; then:
install -m 755 /usr/local/bin/orbit-b8e6e32 /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-c9615ba back (pi.sqlite needs no change); start orbit, orbit-agent;
#   restart orbit-sandbox-egress; vm-health.conf.before-c9615ba back
# Only for a data problem (work after 10:03 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-c9615ba.tgz
```

### December 4, 2026 iPhone build 24: API & MCP page, task fields, webhooks, time tracking, workspace switch and upload fixes (TestFlight internal; server b8e6e32)

Built from `main` at `edd8b0f0` (= the b8e6e32 deployment below plus its record commit, docs only) after that deploy was
verified (the user said yes to build 24 on 2026-12-04). It brings: the iPhone freeze after a workspace switch from the drawer
(nested sheet Modals), attaching photos and files in chat (the picker opens after the sheet has gone), agent card table
widths, Settings → API & MCP (old API tokens link redirects), Settings → Task fields, project Fields, task field values,
Settings → Webhooks, and time tracking on tasks (server since aba34a8). Mobile checks are in the batch 1204 section (mobile
`tsc` clean, `bun test src` 415 pass, iOS `expo export` ok). No new native module; `app.json`/`eas.json`/entitlements
unchanged since build 23, so `eas build --non-interactive --no-wait` from the main checkout. EAS usage before the build: Free
plan, 1 of 15 iOS builds this month, no overage; after: 2 of 15, 0 cost.

EAS build `0f8c45c1-1514-4d71-9b3d-8a3060f4a7f1`, build number 24 (version 1.0.0, commit `edd8b0f0`, ~7 min).
Submission `c5372dbb-6506-4aa2-9377-7254f238bdb7` with the App Manager ASC key (~22 min in the submission queue;
eas.json changed only for the run and restored; the temporary `AuthKey.p8` deleted). ASC build
`fc68dd21-73c7-47b2-8408-bb49c7edb7e1`: `VALID` ~2 min after the submission, internal state `IN_BETA_TESTING`, external
`READY_FOR_BETA_SUBMISSION` (not submitted, not in the external group). Scripts and logs: `/root/ops/iphone-build24/`.

### December 4, 2026 upgrade: batch 1204: API & MCP page, custom task fields, webhooks, Drive images for agents, iPhone fixes, cargo-chef image build (4 migrations)

`main` from `98c6f273` (tag `pre-batch-1204-merge`; production `aba34a89` + 1 docs commit) to `b8e6e32f` (standing approval of
2026-12-04; coordinator Jean a249c63d). Merged `--no-ff` in this order: `mobile-workspace-switch-freeze` (`ff3d7995`) as
`ef48e682`; `mobile-upload-fix` (`64118ece`) as `9eb8fc78` (conflict in `ui/BottomSheet.tsx`: both wait for the Modal's iOS
`onDismiss`, so one handler reports the nested-modal dismissal AND runs `onClosed`; both lessons kept);
`mobile-agent-card-layout` (`f7eab2fc`) as `bf72457f`; `api-mcp-settings-page` (`5677b893`) as `96057db4`;
`drive-read-images` (`7fe9cd90`) as `3bccd66a`. From `task-fields-webhooks` only its own 3 commits were cherry-picked (`-x`; its
`2640833c` is a rebased copy of main's time tracking `dd3f763c`): `0060799e` as `0ba00c28` (conflict: mobile `settings-nav.test.ts`,
"Task fields" added to the API & MCP lists), `28d5eed5` as `57782575` (conflicts: `drawerAreas.ts`, `settings-nav.test.ts`, web
`App.tsx` and `settingsNav.ts`: the API & MCP redirect kept, Webhooks added), `e4126972` as `c6434998` (conflicts: the "Manage
webhooks" checkbox moved into the token dialogs of web `ApiMcpPage.tsx` and mobile `settings/api.tsx`, `api-tokens.tsx` stays a
redirect, `docs/public-api.md` both sentences). `build-cache` (`476a6dad`) merged last as `1d505a6b` (conflict in `deploy/README.md`:
the 8 GiB history kept with the cargo-chef text). Then `133325dd` (What's new `## 2026-12-04`, 2 lines added, 4 in total; 8 entries)
and `b8e6e32f` (Donna's About Orbit names Settings → Task fields and Webhooks: `prompt.test.ts` failed without it).
`openapi.json` from the merged server is byte-identical to the merged file (459 paths / 609 operations = the contract counts, 732
schemas); `api:generate` changed nothing. Migrations (SQLite + Postgres), all newer than production's last:
`20261204084600_task_custom_fields` (3 tables), `20261204084601_hidden_task_properties` (`workspaces` column),
`20261204084602_time_tracking_backfill` (data: a Time tracking field for each workspace with logged time, shown in each project with
logged time), `20261204090642_webhooks` (3 tables). New token scope `webhooks:manage` (personal tokens of owners/admins). Webhook
deliveries go to public https addresses only (`PublicResolver`, no redirects); the app key (`ORBIT_APP_KEY_FILE`) is set. Sidecar: `src`
only (whats-new.md, prompt.ts, tools.ts), no `npm ci`. No env, nginx or gateway change.

Checks on the merged main: web `tsc -b` + build ok, lint 0 errors (61 warnings), `bun test src` 1858 pass / 3 fail (the 2 known
TaskList bulk tests, and `TaskTextFields` under load: 6/6 alone); mobile `tsc` ok, `bun test src` 415 pass / 0 fail, iOS `expo export`
ok (with `--clear`: Metro's cache named another worktree's DOM entry); `packages/api` tsc ok, 83 pass; `packages/editor` 25 pass;
`packages/database` 388 pass; `apps/agent` tsc ok, `node --test` (Node 24) 131 pass / 0 fail / 40 skipped. Server, 51 suites of `it`
(task_fields_tokens, webhooks_api, time_entries_api, the task suites, label_rules_api, views_api, private_projects, comments,
api_agent_tools, api_tokens_backends, oauth_api, mcp_api, mcp_drive_api, drive_api, agent_drive, external_agents, public_api,
openapi_contract, guest_access, app_smoke, workspaces/roles/export, chat_api, agent_api, realtime, home_layout_api, apps_api and the
databases suites): SQLite 676 passed / 0 failed / 1 ignored; Postgres the same (my 76 `orbit_t_*` databases dropped after); lib tests
platform 70 + server 404 passed / 1 ignored (5 `mcp_drive` tests). The drive-read-images server tests ran here for the first time: pass.
Clippy `-p orbit-server --all-targets`: 0 errors, 22 warnings (some in the cherry-picked fields code; not fixed). `target/` deleted.
Logs: `/root/ops/batch-1204/`.

Deploy id `20261204T195254Z-2983450` (taken before the merge; keep-alive loop). `orbit:b8e6e32` (manifest
`sha256:bf5216ce02aca3f0f24eeb88f5a5f738503eb5c1d8bb93886141884a791af0f4`, label = the full commit), first build with the
cargo-chef Dockerfile: the dependency layer (`cargo chef cook`) came from the BuildKit cache, the Rust compile of Orbit's crates took
19 min 18 s (`CARGO_BUILD_JOBS=4`, thin local LTO off; 0 `memory.events` high/max), web 1.5 min, about 22 min in all after the
shared build lock (it waited ~15 min for the Postgres tests); BuildKit state 12.2 GB (the new 12 GB GC cap). `deploy/smoke.sh`
passed. Hot dry run on a copy (`/root/ops/batch-1204/dryrun.sh`; netns, S3 cleared, copy deleted after): source schema
20261203201108 (142 rows), 205 tables, 31,961 rows, 226 tasks, 0 time entries, 25 MB; applied 4 then 0 (0.10 s with binary start;
each migration alone with the `sqlite3` CLI 0.008-0.018 s), schema 20261204090642 (146 rows), 6 new tables with 7 indexes, the new
`workspaces.hidden_task_properties` (`'[]'`), every other schema object, the counts of all other tables and the old checksums
unchanged, integrity_check ok, 0 foreign-key rows, the new binary serves (0 errors). **Backfill on the production copy: 0 fields, 0
project rows** (production has no logged time). Backfill on a second copy with 4 seeded time entries in 2 workspaces / 3 projects: 2
"Time tracking" fields (UUID v7 ids), 3 project rows. Rollback rehearsal with a row in every new table, a hidden property and a dead
`webhook.deliver` job: aba34a8 refuses (exit 1), `rollback-schema.sql` (`.bail on`; 0.04 s), schema equal to the source, counts
unchanged, aba34a8 migrates 0 and serves, migrate again equal. MCP on a migrated copy (`mcp-check.sh`, netns with only a Unix-socket
bridge to the local S3 container `dri-s3`; copy-only session, storage pointed at it, a PNG and an SVG uploaded, a tasks:write +
drive:read token): `tools/list` 61 tools with `drive_read`, `log_time`, `list_time_entries`, `list_task_fields`,
`set_task_field_value`, `update_task_field`; `drive_read` of the PNG = text + image content (`image/png`, bytes equal), of the SVG
= `format: svg` with the source text; uploads removed from `dri-s3` after. The stopped dry run in the switch window gave the same
results (0.06 s; 0.008-0.018 s; backfill 0/0).

Switch (`/root/ops/batch-1204/switch.sh b8e6e32`): stop 21:32:26 UTC (the stop took 30 s); snapshot
`01a242f9-7eaa-7704-ae19-51c237a09d08` with `/usr/local/bin/orbit-aba34a8`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-b8e6e32.sqlite`; stopped dry run passed; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-b8e6e32.tgz` (with `pi.sqlite`), old code `/opt/orbit-agent.before-b8e6e32`; ready
21:33:47 (81 s down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=b8e6e32`,
`ROLLBACK_TAG=aba34a8`, `ROLLBACK_BACKUP=01a242f9-…`.

Verified: `orbit`, `orbit-agent`, nginx, sandbox egress active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `b8e6e32f…`; installed binary =
`orbit-b8e6e32` = proxy copy = the image's `/orbit`; `/opt/orbit-agent/src` = `main`; schema 20261204090642 (146 rows), quick_check
ok, `task_fields`/`project_task_fields`/`webhook_subscriptions` 0 rows; sidecar `/health` ok (`mock: false`, sandbox true). Journal
since 21:33: 0 errors, only the known startup WARN lines. **Signed in as David Dusi** (temporary session rows inserted live, socat TLS
hop on 127.0.0.1:8443, read-only Playwright `ui-check.ts`, every API write aborted (none was tried), `POST /auth/logout` 204, both
sessions revoked, token, pem and socat removed): `/`, Tasks, Docs, Chat, Drive, Settings, Agentic render; Settings → API & MCP renders
(MCP server, Connect a client, API tokens with Create token, Connected apps; the script's text locator gave a false FAIL, the
screenshot shows the cards) and `/settings/api-tokens` lands on `/settings/api`; Settings → Task fields (Built-in properties, Task
fields) and Settings → Webhooks (Add webhook; nothing created) render; GEN-20's project settings show the Fields card; GEN-20 loads,
`GET …/time-entries` 200 (no time is logged on production, so there was no logged time to see), `GET` task-fields, project fields, task
fields and webhooks 200 (empty). 0 console errors. Latency (median of 15 GETs each through the hop, `auth/me`, projects, 50 tasks, one
task): before on aba34a8 48.2 / 48.6 / 55.9 / 51.3 ms, after 48.0 / 48.4 / 55.5 / 48.0 ms: no slowdown from `lto=off` seen. Screenshots:
`/root/.local/share/com.jean.desktop/pasted-images/batch-1204-deploy/`. `vm-health`: nginx WARN = the switch window (24 connection-refused lines 21:32:57-21:33:46, 0 other
lines, 0 5xx), the known `r2-backup` FAIL, `script-login` = the temporary sessions (all revoked), `git-owner` = 337 older root files in
`.git` (mine chowned back), docker WARN = `dri-s3` of the drive-read-images session. Not done: a webhook or field created on production
(writes), MCP on production itself (checked on the copy), the iPhone app (comes with build 24).

Rollback to `aba34a8` (schema step first: aba34a8 refuses unknown migrations; lost: every custom task field and its values, project
field lists, hidden built-in properties, every webhook and its delivery log, queued webhook jobs; the `task.field_changed` and
`webhook.*` audit events stay; tokens keep a `webhooks:manage` name that aba34a8 ignores):

```sh
sudo bash /root/ops/batch-1204/rollback.sh b8e6e32
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-aba34a8.sqlite;
#   cat /root/ops/batch-1204/rollback-schema.sql | sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite; then:
install -m 755 /usr/local/bin/orbit-aba34a8 /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-b8e6e32 back (pi.sqlite needs no change); start orbit, orbit-agent;
#   restart orbit-sandbox-egress; vm-health.conf.before-b8e6e32 back
# Only for a data problem (work after 21:32 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-b8e6e32.tgz
```

### December 4, 2026 upgrade: time tracking on tasks (1 migration)

`main` from `84a7b445` (tag `pre-time-tracking-merge`; production `042c07c9` + 3 docs commits) to `aba34a89` (approved by the
user on 2026-12-04 in Orbit, "a"): `time-tracking` (`dd3f763c`, one commit on `d1701fdf`; upstream #33) merged `--no-ff` as
`80a11c4d`, then `aba34a89` (What's new `## 2026-12-04`, 2 lines; the oldest entry dropped, 8 kept). Conflicts with wave 3a:
`openapi_contract.rs` 438 paths / 576 operations (base 398/524, wave 3a +36/+44, branch +4/+8), the external agents' tool list
(`list_time_entries`, `log_time` and `query_database`), the scope tables of `docs/mcp.md` and `docs/public-api.md` (both sides),
`sdk.gen.ts` regenerated from the merged server (`openapi.json` byte-identical to the auto-merge; 706 schemas, none lost).
Migration (SQLite + Postgres), newer than production's last: `20261203201108_task_time_entries` (new table
`task_time_entries` + 4 indexes; `user_id`/`created_by` `ON DELETE RESTRICT` to users: no app code hard-deletes users).
New permission `time.manage` (owners and admins; custom roles; the old binary drops unknown names, 0 custom roles on prod).
MCP `list_time_entries`/`log_time` are for tokens and external agents; Donna's sidecar has no time tool. Sidecar: `src` only
(whats-new.md), no `npm ci`. No env, nginx or gateway change.

Checks on the merged main: web `tsc -b` + build ok, lint 0 errors (61 warnings), `bun test src` 1842 pass / 3 fail (the 2
known TaskList bulk tests, and `TaskTextFields` "a GitHub issue title is read-only" under load: 6/6 pass alone); mobile `tsc`
ok, `bun test src` 402 pass / 0 fail, iOS `expo export` ok; `packages/api` tsc ok, 75 pass; `packages/editor` 25 pass;
`packages/database` 388 pass; `apps/agent` tsc ok, `node --test` (Node 24) 131 pass / 0 fail / 40 skipped. Server, 39 suites of
`it` (time_entries_api, tasks_api, task_trash_api, task_followers_api, task_collab_api, task_doc_links, recurring_tasks_api,
github_comments, agent_task_runs, support_api, email_api, api_agent_tools, mcp_api, mcp_drive_api, external_agents, public_api,
openapi_contract, guest_access, workspaces_api, workspace_export_api, workspace_roles_api, export_api, chat_api, agent_api,
realtime, databases and the 14 database_* suites): SQLite 524 passed / 0 failed / 1 ignored; Postgres the same; lib unit
tests 394 passed / 0 failed / 1 ignored. Clippy `-p orbit-server --all-targets`: 0 errors, 19 warnings, none on merged lines.
`target/` deleted after. Logs: `/root/ops/time-tracking/`. The first deploy lock (`20261204T073419Z-2543077`) expired while the
tests waited for disk (production untouched); new lock below.

Deploy id `20261204T113829Z-2779047`. `orbit:aba34a8` (manifest
`sha256:2d53e4937fe88d4a7545d163cf1d938724f504d3b74d4c3974b801507ccd2262`, label = the full commit; compile 39 min at 8 GiB,
0 `max` events); `deploy/smoke.sh` passed. Hot dry run on a copy (`/root/ops/time-tracking/dryrun.sh`; netns, S3 cleared, copy
deleted after): source schema 20261203164523 (141 rows), 204 tables, 32,204 rows, 226 tasks, 418 comments, 25 MB; applied 1
then 0 (0.04 s with binary start; the migration alone with the `sqlite3` CLI 0.008 s), schema 20261203201108 (142 rows), new
table empty with 4 indexes, every other schema object, the counts of all other tables and the old checksums unchanged,
integrity_check ok, 0 foreign-key rows, the new binary serves (0 errors). Rollback rehearsal with a time entry linked to a
comment: 042c07c refuses (exit 1), `rollback-schema.sql` (`.bail on`), schema equal to the source, counts unchanged, 042c07c
migrates 0 and serves, migrate again equal. MCP on a migrated copy (`mcp-check.sh`, netns, a copy-only session made a tasks
read/write token there): `tools/list` 50 tools with `log_time` and `list_time_entries`. The stopped dry run in the switch
window gave the same results (0.04 s, 0.008 s).

Switch (`/root/ops/time-tracking/switch.sh aba34a8`): stopped 13:10:02 UTC; snapshot
`01a2412d-89a9-70f4-b5f5-6c89ef054deb` with `/usr/local/bin/orbit-042c07c`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-aba34a8.sqlite`; stopped dry run passed; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-aba34a8.tgz` (with `pi.sqlite`), old code `/opt/orbit-agent.before-aba34a8`;
ready 13:11:13 (71 s down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=aba34a8`,
`ROLLBACK_TAG=042c07c`, `ROLLBACK_BACKUP=01a2412d-…`.

Verified: `orbit`, `orbit-agent`, nginx, sandbox egress active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `aba34a89…`; installed binary =
`orbit-aba34a8` = proxy copy = the image's `/orbit`; `/opt/orbit-agent/src` = `main`; schema 20261203201108 (142 rows),
quick_check ok, `task_time_entries` 0 rows; sidecar `/health` ok (`mock: false`, sandbox true). Journal since 13:11: 0 errors,
only the known startup WARN lines. **Signed in as David Dusi** (temporary session row inserted live, socat TLS hop on
127.0.0.1:8443, read-only Playwright `ui-check.ts`, every API write aborted (none was tried), `POST /auth/logout` 204, session
revoked, token, pem and socat removed): `/`, Tasks, Docs, Chat, Drive, Settings, Agentic render; task GEN-20 shows the Time
property with "Log time", `GET …/time-entries` 200 (empty, 0 minutes), the Log time dialog opens (Duration, Date, Person,
Note, Billable; Escape, no save); Settings → Roles → Add role lists "Manage time entries" (`time.manage`; Escape, no save).
0 console errors. Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/time-tracking-deploy/`. `vm-health`: nginx
WARN = the switch window only (24 connection-refused lines 13:10:33-13:11:13, 0 other lines, 0 5xx), the known `r2-backup`
FAIL, `script-login` = the temporary sessions of wave 3a and this check (all revoked), `git-owner` = older root files in
`.git` (mine chowned back), docker WARN = `dri-s3` of the drive-read-images session. Not done: time logged on production (a
write), MCP `tools/list` on production itself (needs a token: checked on the copy), the iPhone app (time comes with its next
build).

Rollback to `042c07c` (schema step first: 042c07c refuses the unknown migration; lost: every logged time entry; comments
written with `/spend` stay; the `time_entry.*` audit events stay):

```sh
sudo bash /root/ops/time-tracking/rollback.sh aba34a8
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-042c07c.sqlite;
#   cat /root/ops/time-tracking/rollback-schema.sql | sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite; then:
install -m 755 /usr/local/bin/orbit-042c07c /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-aba34a8 back (pi.sqlite needs no change); start orbit, orbit-agent;
#   restart orbit-sandbox-egress; vm-health.conf.before-aba34a8 back
# Only for a data problem (work after 13:10 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-aba34a8.tgz
```

### December 3, 2026 iPhone build 23: Docs databases (read-only), hide and delete DMs, waves 1-2 iPhone parts (TestFlight internal; server 042c07c)

Built from `main` at `fd09a039` (= the 042c07c deployment above plus its notes commit, docs only) after that deploy was
verified (approved by the user on 2026-12-03, "3a"). The first iPhone build since build 22 (`97bdf6b4`): it brings the
iPhone parts of wave 1 (Settings → Roles), wave 2 (agent presence, the Apps card, appearance) and wave 3a (read-only
database pages and database block cards, "Hide conversation" and "Delete for everyone" in DM menus). Mobile checks are in
the wave 3a section (mobile `tsc` clean, `bun test src` 389 pass, iOS `expo export` ok). New JS packages only
(`@orbit/database` (workspace), `@pierre/diffs`, `katex`), no new native module, `app.json`/`eas.json`/entitlements unchanged
since build 22, so `eas build --non-interactive --no-wait` from the main checkout. EAS usage before the build: Free plan,
0 of 15 iOS builds this month, no overage.

EAS build `9c7127dd-6617-441c-b8f8-5e7dd08a9fb0`, build number 23 (version 1.0.0, commit `fd09a039`, ~5 min).
Submission `214ab273-44c8-4dc4-841d-a1dd97b1d4e3` with the App Manager ASC key (~11 min in the submission queue;
eas.json changed only for the run and restored; the temporary `AuthKey.p8` deleted). ASC build
`9b9278c8-55b6-4435-9478-383f31d515b0`: `VALID` ~2 min after the submission, internal state `IN_BETA_TESTING`, external
`READY_FOR_BETA_SUBMISSION` (not submitted, not in the external group). Scripts and logs: `/root/ops/iphone-build23/`.

### December 3, 2026 upgrade: wave 3a: hide and delete DMs, files in agent chat messages, Docs databases (2 migrations)

`main` from `d1701fdf` (tag `pre-wave3a-merge`; production `6038156d` + its notes commit) to `042c07c9` (three local
`--no-ff` merges, approved by the user on 2026-12-03, "1a, 3a"; all three branches were cut from `d1701fdf`):
`delete-dm-of-deleted-user` (`5ad2b0e4`) as `b0b4b4f6`; `agent-message-files` (`603a54f0`) as `93a59c0b`; `databases`
(`03c77d24`, `a787a5d6`; upstream #28) as `d5844587`, conflicts: `TOOL_CATALOG` size 62 + `send_chat_files` + 3 database
tools = 66 (also the `tool_catalog()` count unit test, which auto-merged at 65), `openapi_contract.rs` 434 paths / 568
operations, `sdk.gen.ts` regenerated (the merged `openapi.json` is byte-identical to `orbit openapi` of the merged server;
699 schemas = the union of the branches, no name lost); then `042c07c9` (What's new `## 2026-12-03`, 3 more lines).
Migrations (SQLite + Postgres), both newer than production's last: `20261203163918_chat_member_hidden`
(`chat_members.hidden` + a partial index), `20261203164523_page_databases` (upstream 0086/0088/0090/0091/0092: `pages.kind`
and `pages.property_text`, the trigger `pages_kind_immutable`, 6 new tables, `database_views` rebuilt inside the
migration, `page_search` FTS dropped and refilled with a third column `props`). Sidecar: `src` only (agent.ts, drive.ts,
prompt.ts, tools.ts, whats-new.md); `package.json`/lock unchanged, no `npm ci`. No env, nginx or gateway change. The collab
converter version changed (`blocknote-schema.json` has the database blocks): each doc rebuilds its collab state once when
it is first opened (automatic, as in wave 2; no manual step).

Checks on the merged main (before the build): web `tsc -b` + build ok, lint 0 errors (61 warnings), `bun test src` 1831
pass / 3 fail (the 2 known date-dependent TaskList bulk tests, and `TaskTextFields` "a GitHub issue title is read-only",
a 21 s timeout under load: 6/6 pass alone); mobile `tsc` ok, `bun test src` 389 pass / 0 fail, iOS `expo export` ok;
`packages/api` tsc ok, 75 pass; `packages/editor` tsc ok, 25 pass; `packages/database` tsc ok, 388 pass; `apps/agent` tsc ok,
`node --test` (Node 24) 131 pass / 0 fail / 40 skipped. Server, 46 suites of `it` (external_agents, chat_api, chat_live,
chat_apps, chat_media, mcp_api, mcp_drive_api, drive_api, guest_access, openapi_contract, workspaces_api, public_api,
app_smoke, agent_profiles, agent_api, agent_drive, backup_items_api, pages_api, page_comments_api, page_drive_files_api,
page_files_api, page_options_api, page_versions_api, collab_api, collab_convert, collab_reconcile, doc_markdown_writes,
markdown_import, markdown_merge, export_markdown, export_api, task_collab_api, teamspaces_api, databases and the 14
database_* suites): SQLite 571 passed / 0 failed / 1 ignored; Postgres the same; lib unit tests (agent, collab, databases,
chat) 149 passed / 0 failed. Clippy `-p orbit-server --all-targets`: 0 errors; 8 new style warnings in the ported
databases code (`rollups.rs`, `formula/check.rs`, `database_routes/agent.rs`), the rest on older lines. Logs:
`/root/ops/wave3a-deploy/`.

Deploy id `20261203T200714Z-2054456`. `orbit:042c07c` (manifest
`sha256:8d2bb2898c9e6ec603b38a1ba03f4ed99c4c21eccb1d3270a08b0715816f1d46`, label = the full commit; compile 89 min: the
BuildKit container thrashed at its 6 GiB limit for about an hour, raised live to 8 GiB, peak 7.2 GiB, 0 OOM;
`deploy/README.md` updated); `deploy/smoke.sh` passed. Hot dry run on a copy (`/root/ops/wave3a-deploy/dryrun.sh`; netns,
S3 cleared, copy deleted after): source schema 20261202205453 (139 rows), 191 tables, 30,766 rows, 91 pages; applied 2
then 0 (0.09 s with binary start; alone with the `sqlite3` CLI `20261203163918` 0.013 s, `20261203164523` 0.061 s on the
24 MB copy), schema 20261203164523 (141 rows), 6 new tables empty, 3 new columns (all `kind` = page, `hidden` 0), search
index 91 of 91 rows with the same content and the same hits for a search word, every other schema object and the counts
of all other tables and the old checksums unchanged, integrity_check ok, 0 foreign-key rows, the new binary serves (0
errors). Rollback rehearsal with data (a database page with a property, a view and a row with a value; a hidden DM
member): 6038156 refuses (exit 1), `rollback-schema.sql` (`.bail on`: a failed statement rolls the whole file back,
tested), schema equal to the source, counts unchanged, search 93 of 93, 6038156 migrates 0 and serves, migrate again equal.
The stopped dry run in the switch window gave the same results (0.011 s and 0.057 s).

Switch (`/root/ops/wave3a-deploy/switch.sh 042c07c`): stopped 23:19:39 UTC; snapshot
`01a23e35-237b-7465-800d-39be7080c970` with `/usr/local/bin/orbit-6038156`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-042c07c.sqlite`; stopped dry run passed; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-042c07c.tgz` (with `pi.sqlite`), old code `/opt/orbit-agent.before-042c07c`;
ready 23:20:38 (59 s down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=042c07c`,
`ROLLBACK_TAG=6038156`, `ROLLBACK_BACKUP=01a23e35-…`.

Verified: `orbit`, `orbit-agent`, nginx, sandbox egress active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `042c07c9…`; installed binary =
`orbit-042c07c` = proxy copy; `/opt/orbit-agent/src` = `main`; schema 20261203164523 (141 rows), quick_check ok,
`page_search` 91 = `page_search_rows`; sidecar `/health` ok (`mock: false`, sandbox true), `/models` default `gpt-6.2-sol`; the
installed sidecar's tool list has 66 tools with `send_chat_files` and `read_database` (`sidecar-tools.ts`, import only; the
old code had 62). Journal of `orbit`, `orbit-agent`, egress since 23:20: 0 errors, only the 2 known startup WARN lines.
**Signed in as David Dusi** (temporary session rows inserted live, `__Host-orbit_session` through a socat TLS hop on
127.0.0.1:8443, read-only Playwright `ui-check.ts`, every API write aborted (only `POST …/pages/<id>/visit` was tried),
`POST /auth/logout` 204, both sessions revoked, token, pem and socat removed; the first run failed on my selector, which
opened the #general row menu instead of the DM header): `/`, Tasks, Docs, Chat, Drive, Settings, Agentic render; the DM
with Donna: header … menu shows "Hide conversation" and no "Delete for everyone" (not clicked); "Editorial Playbook" (no
database) opens with its 18 headings, `kind` page; Docs → Private "+" shows New page and New database (not clicked);
Settings → Agentic → Agents → Shmulik's card opens as before (Drive read and write boxes; closed without saving);
`GET …/agents` lists 66 tools with `send_chat_files` and `read_database`. 1 console error kind = the aborted visit POST.
Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/wave3a-deploy/`. `vm-health`: nginx WARN = the switch window
only (35 connection-refused lines 23:20:00-23:20:38, 0 other lines, 0 5xx), the known `r2-backup` FAIL, `script-login` =
the temporary sessions of wave 2 and this check (all revoked), `git-owner` = Jean's `refs/jean` and the other sessions'
worktree folders (my root git work chowned back to exedev). Not done: Donna's `send_chat_files` live (it posts in a
chat), a database created on production, a DM hidden or deleted on production, the iPhone app (database pages and the DM
menu come with build 23).

Rollback to `6038156` (schema step first: 6038156 refuses the 2 unknown migrations; lost: hidden-DM flags (those DMs show
again) and every database's properties, views, linked views, values, templates and relations; database pages and their
rows stay as plain pages; `page_search` goes back to title + body, rebuilt from `pages`):

```sh
sudo bash /root/ops/wave3a-deploy/rollback.sh 042c07c
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-6038156.sqlite;
#   cat /root/ops/wave3a-deploy/rollback-schema.sql | sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite; then:
install -m 755 /usr/local/bin/orbit-6038156 /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-042c07c back (pi.sqlite needs no change); start orbit, orbit-agent;
#   restart orbit-sandbox-egress; vm-health.conf.before-042c07c back
# Only for a data problem (work after 23:19 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-042c07c.tgz
```

### December 3, 2026 upgrade: wave 2: agent presence, external agents' docs and Drive, image proxy and chat length limit, docs editor, web appearance, apps (3 migrations; creator backfill)

`main` from `02fb1e34` (tag `pre-wave2-merge`; production `a07409aa` + its notes commit) to `6038156d` (six local `--no-ff`
merges, approved by the user on 2026-12-03, "1a, 2a, 3b"; all six branches were cut from origin/main `ba0e2285`, before
wave 1): `agent-presence` (`597a4f7f`) as `85e7530d` (the iPhone keeps main's `data/chat-presence.ts`; the branch's duplicate
store was dropped); `external-agent-docs-drive` (`64e995a1`) as `b2894199`; `image-proxy-chat-limit` (`38502754`) as
`7a6e4572`; `docs-editor` (15 commits, head `b1387871`) as `2a1f70e5`; `web-appearance-settings` (4 commits, head `844367e7`)
as `bc7f83b4` (its px-to-rem rule re-run on 16 web files from main); `apps-improvements` (`f26208f4`) as `7c7a718e`; then
`cafebe40` (rem on the Apps card), `3df249e6` (Admin → Limits help in InfoTips; `sdk.gen.ts` regenerated) and `6038156d`
(What's new `## 2026-12-03`, 4 lines). Contract 398 paths / 524 operations. Migrations (SQLite + Postgres), all newer than
production's last: `20261202180217_agent_usage_limits` (new table), `20261202205452_chat_message_max_chars.destructive` (the
SQLite `CHECK (length(body) <= 4000)` of `chat_messages` and `scheduled_messages` edited in place to 40000 through
`writable_schema`, no table rebuild; `instance_settings.chat_message_max_chars` 20000), `20261202205453_image_proxy_fetches`
(`instance_settings.image_proxy_fetches` 32). Sidecar: `src` only (agent.ts, mock.ts, orbit.ts, prompt.ts, whats-new.md);
`package.json`/lock unchanged, no `npm ci`. No env, nginx or gateway change. The collab converter version changed
(docs-editor): each doc rebuilds its collab state once when it is first opened.

Checks on the merged main (before the build): web `tsc -b` + build ok, lint 0 errors (58 warnings), `bun test src` 1779
pass / 2 fail (the 2 known date-dependent TaskList bulk tests); mobile `tsc` ok, `bun test src` 387 pass / 0 fail, iOS
`expo export` ok; `packages/api` tsc ok, 75 pass; `packages/editor` tsc ok, 25 pass; `apps/agent` tsc ok, `node --test`
(Node 24) 131 pass / 0 fail / 40 skipped (sandbox broker tests need a test broker). Server, 30 suites of `it`
(external_agents, chat_api, chat_live, chat_apps, agent_sandbox, agent_profiles, agent_api, agent_drive, oauth_api, mcp_api,
mcp_drive_api, drive_api, home_layout_api, apps_api, scheduled_api, email_api, workspaces_api, openapi_contract, public_api,
billing_api, export_markdown, markdown_import, markdown_merge, page_files_api, pages_api, collab_api, collab_convert,
collab_reconcile, doc_markdown_writes, job_limits_api): SQLite 492 passed / 0 failed / 1 ignored; Postgres the same. Clippy
`-p orbit-server --all-targets`: 0 errors, 9 warnings, all on lines older than the merges. Logs: `/root/ops/wave2/`.

Deploy id `20261203T152054Z-1828396`. `orbit:6038156` (manifest
`sha256:84cc8c7ede11db4b6910f2a776f550e81acb6c2c69824242e977732af65d862f`, label = the full commit; built 15:21 to 16:24 UTC,
BuildKit 6 GiB, 0 OOM); `deploy/smoke.sh` passed. Hot dry run on a copy (`/root/ops/wave2/dryrun.sh`; netns, S3 cleared,
copy deleted after): source schema 20261202143046 (136 rows), 197 tables, 30,530 rows, 2,466 chat messages (longest 3,868
characters); applied 3 then 0 (0.33 s with binary start; `20261202205452` alone 0.016 s on the 24 MB copy), schema
20261202205453 (139 rows), new table empty, 2 new columns 20000|32, both CHECKs at 40000, every other schema object
(indexes, triggers, FTS) and the counts of all other tables and the old checksums unchanged, integrity_check ok, 0
foreign-key rows, new binary serves (0 errors), a 5,000-character body is accepted. Rollback rehearsal with a row in
`agent_usage_limits` and changed limits: a07409a refuses (exit 1), `rollback-schema.sql`, schema equal to the source, counts
unchanged, a07409a serves, migrate again equal. With a message longer than 4,000 characters the rollback keeps the 40000
CHECK of that table (nothing is cut), a07409a migrates 0, the new binary migrates again. The stopped dry run in the switch
window gave the same results (0.013 s for `20261202205452`).

Switch (`/root/ops/wave2/switch.sh`): **first attempt** stopped 16:29:37 UTC, backup `01a23cbd-e498-7237-9de5-4912eeaa7b84`
made and verified, the stopped dry run passed, then the backfill step failed (my script ran its SQL as user `orbit`, which
cannot read `/root/custom-roles-test/`); the ERR trap started a07409a again at 16:30:40 (63 s down, no data changed, schema
136 rows, 0 grants). Fixed (root pipes a copy of the SQL, `/root/ops/wave2/backfill-creators.sql`, into `sqlite3` as
`orbit`), tested on a copy (1 row), run again: stopped 16:31:10; snapshot `01a23cbf-50f0-72c8-98f9-3397b9ba4718` with
`/usr/local/bin/orbit-a07409a`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-6038156.sqlite`; stopped dry run passed; **creator backfill on production**
(approved 1a, after the backups): `member_project_grants` 0 → 1 (`projects.manage` for rachel@wellrox.com on "Rachel’s
Product Requests", Wellrox), 0 foreign-key rows; sidecar data `/var/backups/orbit-agent/orbit-agent-before-6038156.tgz` (with
`pi.sqlite`), old code `/opt/orbit-agent.before-6038156`; ready 16:32:16 (66 s down; 129 s in the two windows). Sandbox
egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=6038156`, `ROLLBACK_TAG=a07409a`,
`ROLLBACK_BACKUP=01a23cbf-…`.

Verified: `orbit`, `orbit-agent`, nginx, sandbox egress active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `6038156d…`; installed binary =
`orbit-6038156` = proxy copy; `/opt/orbit-agent/src` = `main`; schema 20261202205453 (139 rows), quick_check ok,
`instance_settings` 20000|32; sidecar `/health` ok (`mock: false`, sandbox true), `/models` default `gpt-6.2-sol` (10
models). Journal of `orbit`, `orbit-agent`, egress since 16:32:10: 0 errors, only the 2 known startup WARN lines. **Signed in
as David Dusi** (temporary session row inserted live, `__Host-orbit_session` through a socat TLS hop on 127.0.0.1:8443,
read-only Playwright `ui-check.ts`, every API write aborted (only `POST …/pages/<id>/visit` was tried), `POST /auth/logout`
204, session revoked, token, pem and socat removed): `/`, Tasks, Docs, Chat, Drive, Settings, Agentic, Settings → Import
render; Admin → Limits shows chat message length 20000 and outside images 32; "Editorial Playbook" shows its 18 headings;
Profile → Appearance shows Font and Text size; the live socket's `hello` lists Donna as online and her DM shows online marks;
Settings → Agentic → Agents → Shmulik's card has Drive read and write boxes (not ticked; closed without saving); Home with the
Apps card (the home-layout GET **stubbed** to add `apps` after the real GET returned 200; the card lists the real apps
Product Development and Creators). 1 console error kind = the aborted visit POST. Screenshots:
`/root/.local/share/com.jean.desktop/pasted-images/wave2-deploy/`. `vm-health`: nginx FAIL = the two switch windows only (147
connection-refused lines, 0 other lines, 0 5xx), the known `r2-backup` FAIL, `script-login` = the temporary sessions of wave
1 and this check (both revoked), `docker` WARN = another session's `orbit-eadd-rustfs`, `git-owner` (my root git work;
chowned back to exedev). Not done: the iPhone app (presence, Apps card and appearance come with its next build), an
image-proxy fetch of a real outside image on production. Scripts and logs: `/root/ops/wave2/`.

Rollback to `a07409a` (schema step first: a07409a refuses the 3 unknown migrations; lost: agents' usage-limit rows and the
Admin → Limits chat length and image values; the backfilled grant stays, a07409a has the table):

```sh
sudo bash /root/ops/wave2/rollback.sh
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-a07409a.sqlite;
#   sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/wave2/rollback-schema.sql; then:
install -m 755 /usr/local/bin/orbit-a07409a /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-6038156 back (pi.sqlite needs no change); start orbit, orbit-agent;
#   restart orbit-sandbox-egress; vm-health.conf.before-6038156 back
# Only for a data problem (work after 16:31 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-6038156.tgz
```

### December 2, 2026 upgrade: wave 1: custom roles, GitHub pull request review, Pi 1.7.0, mobile gaps, rich agent messages (5 migrations)

`main` from `8abc8dd6` (tag `pre-wave1-merge`; production `9cd30a49` + its notes commit) to `a07409aa` (five local `--no-ff`
merges, approved by the user on 2026-12-02): `upstream-small-fixes` (11 commits, head `4235b219`: one first-load loader,
shared list pager for Sessions, task source URL, emoji shortcodes, return to the page after sign-in, Postgres `sslmode`,
`orbit db`, S3 credential errors keep serving, per-kind pending sign-in caps, no uploads to locked docs) as `42f6a3c4`;
`roles-pr-review` (22 commits, head `f5773641`: custom workspace roles, Settings → Roles, project grants, `projects.manage`
for members, project creators; GitHub pull request review with per-member GitHub connections and PR inbox notices) as
`ec56ad0e`; `agent-models-select-all` (2 commits, head `c50b8d82`: Pi 1.7.0, `gpt-6.2-sol` default, Select all / Clear all
in the agent editor) as `387756a4`; `mobile-gaps` (8 commits, head `086c6c27`, iPhone only) as `07b459e8`;
`agent-rich-messages` (3 commits, head `55fb0353`: GFM tables with 1+ dashes per separator cell on web and iPhone, iPhone
chat Markdown like the web, display-only cards from external agents) as `a07409aa`. Migrations (SQLite + Postgres):
`20261122200100_custom_workspace_roles`, `20261122200200_project_role_grants`, `20261122200300_project_created_by`,
`20261122200400_member_project_grants`, `20261123100025_github_pull_review` (rebuilds `notifications` for 3 GitHub kinds).
All 5 versions are **older** than production's last (`20261202143046`): Orbit's runner (`crates/platform/src/db/migrate.rs`)
applies every catalog version missing from `schema_migrations`, and refuses only applied versions it does not know; proved on
the copy below. Sidecar `package.json`/lock changed (Pi `@earendil-works/*` 1.4.0 → 1.7.0, `typebox`): new code in
`/opt/orbit-agent.new-a07409a` with `npm ci --omit=dev` (97 packages, `/opt/orbit-node/bin/node` + `npm-cli.js`) before the
window. Pi's `pi.sqlite` schema is unchanged (pi-durable SQLite migrations file identical, version 2), so the old sidecar
reads the data after a rollback. What's new `## 2026-12-02`: 2 lines (Members' project rights, Settings → Roles) came with
the merge. No env (`AGENT_MODEL` unset, so the new default applies), nginx or gateway change.

Deploy id `20261202T191805Z-1186437`. `orbit:a07409a` (image
`sha256:9b3cc3d6fb9c879ebdc71fd447a2421dda97b91ea2af8332d12e53a402929321`, label = the full commit; built 19:18 to 19:59 UTC,
BuildKit 6 GiB, 0 OOM); `deploy/smoke.sh` passed. Hot dry run on a copy (`/root/ops/wave1/dryrun.sh`; netns, S3 cleared,
copy deleted after): source schema 20261202143046 (131 rows), 192 tables, 29,679 rows; applied 5 then 0, schema
20261202143046 (136 rows), the 5 new tables empty and 5 new columns present, counts of all 192 tables (incl. the rebuilt
`notifications`) and the old checksums unchanged, integrity_check ok, 0 foreign-key rows, new binary serves (0 errors).
Rollback rehearsal with rows in every new table and column: 9cd30a4 refuses (exit 1), `rollback-schema.sql` (=
`scripts/rollback/20261123100025_github_pull_review.sqlite.sql` + `rollback-schema-roles.sql`), schema equal to the source,
counts unchanged, 9cd30a4 serves, migrate again equal. **Optional creator backfill**
(`/root/custom-roles-test/backfill-creators.sql`) on the copy only: 1 row (`projects.manage` for rachel@wellrox.com on
"Rachel’s Product Requests", Wellrox); a second run adds 0; 0 foreign-key rows. **Not run on production** (waits for the
user). The stopped dry run in the switch window gave the same results (without serve).

Switch (`/root/ops/wave1/switch.sh`): stopped 19:59:44 UTC (`orbit-agent` took to 20:00:14 to stop); snapshot
`01a23857-e5cc-7676-a8ac-a228bcb5afdb` with `/usr/local/bin/orbit-9cd30a4`, verified, `backup-rehearsal.sh` passed; plain
copy `/var/backups/orbit/pre-migration/orbit-before-a07409a.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-a07409a.tgz`, old code `/opt/orbit-agent.before-a07409a`; ready 20:00:46 (62 s
down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=a07409a`, `ROLLBACK_TAG=9cd30a4`,
`ROLLBACK_BACKUP=01a23857-…`.

Verified: `orbit`, `orbit-agent`, nginx, sandbox egress active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `a07409aa…`; running binary =
`orbit-a07409a` = proxy copy; `/opt/orbit-agent/src` = `main`, Pi 1.7.0; schema 20261202143046 (136 rows, the 5 versions
present), quick_check ok; sidecar `/health` ok (`mock: false`, sandbox true), `/models` default `gpt-6.2-sol` (10 models
listed, `gpt-6.2-sol` among them); `/auth/me` and `…/roles` with no session 401; web `/` 200. Journal of `orbit`,
`orbit-agent`, egress since 20:00:40: 0 errors, only the 2 known startup WARN lines. **Signed in as David Dusi**
(temporary session row inserted live, `__Host-orbit_session` through a socat TLS hop on 127.0.0.1:8443, read-only
Playwright `ui-check.ts`, every API write aborted (none tried), `POST /auth/logout` 204, session revoked, token, pem and
socat removed): `/`, Tasks, Docs, Chat, Drive, Settings, Agentic render; Settings → Roles shows Roles and Project access
(`GET …/roles` 200, no roles yet), also dark; Members (14) shows the pager, Next page enabled, page 2 has Previous page; a
real Shmulik DM message (`01a237c1-…`, separator `|---|--:|--:|--:|`) renders as a table with right-aligned number
columns (desktop and 390 px phone), no raw separator text; 0 console errors. Screenshots:
`/root/.local/share/com.jean.desktop/pasted-images/wave1-deploy/`. `vm-health`: all OK except nginx = the switch window
only (70 connection-refused lines at 20:00, 0 5xx), the known `r2-backup` FAIL (monitoring token, open since 2026-11-25),
and `git-owner` (root-owned files from the merges and other sessions; chowned back to exedev after). Not done: the
Postgres suite for this merge, a GitHub PR review flow on production (no member connected), the iPhone app (next build).
Scripts and logs: `/root/ops/wave1/`.

Rollback to `9cd30a4` (schema step first: 9cd30a4 refuses the 5 unknown migrations; lost: custom roles and their grants,
member project grants, project creators, members' GitHub connections and pull request notices):

```sh
sudo bash /root/ops/wave1/rollback.sh
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-9cd30a4.sqlite;
#   sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/wave1/rollback-schema.sql; then:
install -m 755 /usr/local/bin/orbit-9cd30a4 /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-a07409a back (Pi 1.4.0; pi.sqlite needs no change); start orbit, orbit-agent;
#   restart orbit-sandbox-egress; vm-health.conf.before-a07409a back
# Only for a data problem (work after 19:59 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-a07409a.tgz
```

### December 2, 2026 upgrade: LogicPair routine trigger as an external agent's push signature (1 migration)

`main` from `ba0e2285` to `9cd30a49` (one commit on `main`). An external agent's card has a push signature choice: Orbit's
(Slack-style `v0`, as before) or **LogicPair routine trigger**: `X-LP-Timestamp` (ms), `Idempotency-Key` (= `event_id`) and
`X-LP-Signature` (hex HMAC-SHA256 of `JSON.stringify([ts, "POST", path, key])` + body) with the event signing secret pasted
from LogicPair's Tenant Console. A LogicPair 2xx sets `delivered_at` but does not acknowledge the input (the routine reads
it with `wait_for_messages`). Migration `20261202143046_external_agent_push_format` (additive: `agent_profiles.push_format`
TEXT NOT NULL DEFAULT 'orbit', CHECK orbit/logicpair). No env, nginx or gateway change. What's new `## 2026-12-02` (1 line;
oldest entry dropped to keep 8); sidecar `src` copied (`package.json`/lock unchanged).

Checks before the deploy: `orbit-build cargo test -p orbit-server --lib --test it -- external_agents chat_apps public_hooks`
21/21 and the lib tests (LogicPair signature equals LogicPair's Node example) on SQLite; the Postgres migration SQL in a
rolled-back transaction on `orbit-dev-pg`; web and `packages/api` `tsc` clean. Not done: the Postgres suite, a browser check
of the card.

Deploy id `20261202T153522Z-1027094`. `orbit:9cd30a4` (image
`sha256:f57e10a5ff0be38203289410fe6c2df80e2bee9d2d1c955f175f8a00e7e74c28`, label = the full commit; built 15:35 to 16:36
UTC, mostly waiting for the build lock); `deploy/smoke.sh` passed. Hot dry run on a copy (netns, S3 cleared, copy deleted
after): applied 1 then 0, schema 20261202143046 (131 rows), `push_format` = orbit on all 8 agent rows, counts of all 192
tables and the old checksums unchanged, integrity_check ok, 0 foreign-key rows, new binary serves; rollback rehearsal:
46101ff refuses (exit 1), `rollback-schema.sql`, schema equal to the source, 46101ff serves, migrate again equal. The
stopped dry run in the switch window again (without serve).

Switch (`/root/ops/logicpair-push/switch.sh`): stopped 16:37:28 UTC; snapshot `01a2379e-75d1-742b-99bf-238ee17c9304` with
`/usr/local/bin/orbit-46101ff`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-9cd30a4.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-9cd30a4.tgz`, old code `/opt/orbit-agent.before-9cd30a4`; ready 16:38:12 (44 s
down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=9cd30a4`, `ROLLBACK_TAG=46101ff`,
`ROLLBACK_BACKUP=01a2379e-…`.

Verified (signed out; no sign-in, token or test data on production): `orbit`, `orbit-agent`, nginx, sandbox egress active,
0 restarts; readiness local and `https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision
`9cd30a49…`; running binary = `orbit-9cd30a4` = proxy copy; `/opt/orbit-agent/src` = `main`; schema 20261202143046 (131
rows), `push_format` orbit ×8, quick_check ok; `/auth/me` 401, `…/push-secret` with no session 401; journal of `orbit`,
`orbit-agent`, egress since 16:38: 0 errors. `vm-health`: all OK except nginx = the switch window only (69
connection-refused lines at 16:37–16:38, 0 5xx) and the known `r2-backup` FAIL (monitoring token, open since 2026-11-25).
Not done: a signed-in push to LogicPair (needs the user's routine URL and secret on the card). Scripts and logs:
`/root/ops/logicpair-push/`.

Rollback to `46101ff` (schema step first: 46101ff refuses the unknown migration; lost: each agent's push format, and a
pasted LogicPair secret then signs Orbit-style pushes until rotated):

```sh
sudo bash /root/ops/logicpair-push/rollback.sh
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-46101ff.sqlite;
#   sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/logicpair-push/rollback-schema.sql; then:
install -m 755 /usr/local/bin/orbit-46101ff /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-9cd30a4 back; start orbit, orbit-agent; restart orbit-sandbox-egress;
#   vm-health.conf.before-9cd30a4 back
# Only for a data problem (work after 16:37 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
```

### November 25, 2026 iPhone build 22: link cards, task keys, Appearance fonts and colors (TestFlight internal; server 46101ff)

Built from `main` at `97bdf6b4` (= the 46101ff deployment below plus its notes commit, docs only) after that deploy was
verified. The iPhone changes and the mobile checks are in that section (mobile `tsc` clean, `bun test src` 359 pass).
New JS packages only (5 `@expo-google-fonts/*`), no new native module, `app.json`/`eas.json` unchanged, so
`eas build --non-interactive --no-wait` from the main checkout.

EAS build `b483f247-70d3-4104-a243-1fbaf49c21e0`, build number 22 (version 1.0.0, commit `97bdf6b4`, ~4 min).
Submission `acef02c9-0257-4ef6-8550-b1e3676223e0` with the App Manager ASC key (~38 min in the submission queue;
eas.json changed only for the run and restored; the temporary `AuthKey.p8` deleted). ASC build
`3f687db7-af1e-47b0-b885-cccae18306fd`: `VALID` ~3 min after the submission, internal state `IN_BETA_TESTING`, external
`READY_FOR_BETA_SUBMISSION` (not submitted, not in the external group). Scripts and logs: `/root/ops/iphone-build22/`.

### November 25, 2026 upgrade: view_id on GET /tasks and MCP, iPhone link cards and Appearance (web + agent text; no migration)

`main` from `4f605cec` to `46101ff0` (two `--no-ff` merges, both clean: `mobile-task-links` (1 commit, `291e76ad`) as
`9bf86983`, then `upstream-1125` (13 commits, head `81db4053`, already containing `291e76ad`) as `46101ff0`). Server:
public API `GET /workspaces/{id}/tasks?view_id=` and the MCP task list take a saved view (#162; a missing or foreign
view answers the same 404). Web: the (i) help opens on tap. iPhone (next build): typed task keys link to their task,
link cards for tasks, pages and URLs, Appearance Font / Text size / Per app colors (5 `@expo-google-fonts/*` JS packages,
no new native module), card title help as a tooltip, iOS switch and badge fixes, hidden tabs no longer re-render. Build:
all server integration tests in one `it` binary, dev profile with less debug info, `RUST_MIN_STACK` 8 MiB for tests.
What's new `## 2026-11-25` (3 lines) and aboutOrbit came with the merge; sidecar `src` copied (`package.json`/lock
unchanged). No env, nginx, gateway or schema change.

Checks on the merged `main` (after `bun install --frozen-lockfile` and agent `npm ci`): mobile `tsc` clean, `bun test src`
359 pass; web `tsc` clean; agent `tsc` clean, `npm test` 131 pass, 0 fail (40 skipped: sandbox tests need a test broker);
`orbit-build cargo test -p orbit-server --test it -- public_api:: mcp_api::` 57/57 on SQLite and 57/57 on Postgres.
`target` (2.4 GB) removed after.

Deploy id `20261125T145754Z-1928791`. `orbit:46101ff` (image
`sha256:04fdcbaf8b6389fb4b64eb62b4b5c16e8d5a95cad90e8347d4bc2f95dcdfd5aa`, label = the full commit; built 14:59 to 15:38
UTC after the merges); `deploy/smoke.sh` passed. The binary carries revision `46101ff0…`. Hot dry run on a copy: applied
0, schema unchanged, quick_check ok.

Switch (`/root/ops/upstream-1125/switch.sh`): stopped 16:00:11 UTC; snapshot `01a2136f-9b87-736d-9361-2f22ec5d9da3`
with `/usr/local/bin/orbit-26e0714`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-46101ff.sqlite`; new binary on a copy: applied 0, schema unchanged; sidecar
data `/var/backups/orbit-agent/orbit-agent-before-46101ff.tgz`, old code `/opt/orbit-agent.before-46101ff`; ready 16:00:33
(22 s down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=46101ff`,
`ROLLBACK_TAG=26e0714`, `ROLLBACK_BACKUP=01a2136f-…`.

Verified (signed out; no sign-in, token or test data on production): `orbit`, `orbit-agent`, nginx, sandbox egress active,
0 restarts; readiness local and `https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision
`46101ff0…`; running binary = `orbit-46101ff` = proxy copy; `/opt/orbit-agent/src` = `main`; schema 20261123132531 (130
rows), quick_check ok; sidecar `/health` ok (`mock: false`); `/auth/me` 401; web `/` 200. `GET
/api/public/v1/workspaces/{ws}/tasks?view_id=…` with a real or random workspace, a real or random view, no token or a bad
token: 8 times the same 401 body (no hint that a view exists); the signed-in 404 for a missing and a foreign view is
covered by the `public_api` tests above. Journal of `orbit`, `orbit-agent`, egress since 16:00:10: 0 errors, only the 2
known startup WARN lines. `vm-health`: all OK except nginx = the switch window only (76 connection-refused lines at
16:00, 0 5xx) and **`r2-backup` FAIL "list failed Unauthorized"**: the read-only monitoring token in
`/root/ops/r2-backup.env` (unchanged since 2026-11-23, OK at the 26e0714 deploy) is refused by R2; not from this deploy
(the check is a curl with its own token). Orbit's hourly `backup.scheduled` job succeeds (15:08 UTC). Open Ops item:
check or renew that token. Scripts and logs: `/root/ops/upstream-1125/`.

Rollback to `26e0714` (same schema, so only the binary, the proxy copy and sidecar code):

```sh
sudo bash /root/ops/upstream-1125/rollback.sh
# = stop orbit-agent orbit; then:
install -m 755 /usr/local/bin/orbit-26e0714 /usr/local/bin/orbit
# also the proxy copy /usr/local/lib/orbit-sandbox/orbit; /opt/orbit-agent.before-46101ff back; start orbit, orbit-agent;
#   restart orbit-sandbox-egress; vm-health.conf.before-46101ff back
# Only for a data problem (work after 16:00 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
```

### November 23, 2026 upgrade: helpdesk forwards need own-domain proof (server only; no migration)

`main` from `d910e08b` to `26e0714d` (fast-forward, 2 commits, branch `helpdesk-requester-fix` rebased on `d910e08b` with no
conflict): `InboundEmail::requester()` takes the customer from a forward of the support domain (forwarded `From:` block or
`Reply-To`) only when the topmost `Authentication-Results` is Cloudflare Email Routing's (`mx.cloudflare.net`) with
`dmarc=pass header.from=<support domain>` or `dkim=pass header.d=<support domain>`; without it `From` stays the requester
and the email is stored as Unverified sender (`unverified_for`). Scope: requester() only; no Graph send, mailbox, DNS, env,
nginx, gateway or sidecar change (no mailbox is connected on production, so no visible change today). No what's new or
aboutOrbit entry (nothing new for people); sidecar not copied, `orbit-agent` only restarted by the switch.

Checks after the rebase: `cargo test -p orbit-server --lib support::` 26/26; `--test support_api` 12/12 on SQLite and
12/12 on Postgres.

Deploy id `20261123T192648Z-1101990`. `orbit:26e0714` (image
`sha256:1c3ae74d5a5fb01001919ba1558017a3c5f6ffd12e4a5bccdc375abbb18ea0e6`, label = the full commit; built 19:43 to 20:16
UTC after the merge); `deploy/smoke.sh` passed. Built-binary check (#167): the binary carries revision `26e0714d…` and the
new `header.from=` parser string (0 in `orbit-80223ab`). Hot dry run on a copy: applied 0, schema unchanged, quick_check ok.

Switch (`/root/ops/helpdesk-requester-fix/switch.sh`): stopped 20:23:05 UTC; snapshot `01a20a13-96d3-777d-bcae-a67519169a58`
with `/usr/local/bin/orbit-80223ab`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-26e0714.sqlite`; new binary on a copy: applied 0, schema unchanged; ready
20:23:21 (16 s down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=26e0714`,
`ROLLBACK_TAG=80223ab`, `ROLLBACK_BACKUP=01a20a13-…`.

Verified (signed out; no sign-in, token or test data on production): `orbit`, `orbit-agent`, nginx, sandbox egress active,
0 restarts; readiness local and `https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision
`26e0714d…`; running binary = `orbit-26e0714` = proxy copy; schema 20261123132531 (130 rows), quick_check ok; sidecar
`/health` ok (`mock: false`); `/auth/me` 401; journal of `orbit`, `orbit-agent`, egress since 20:23: 0 errors, only the 2
known startup WARN lines (allowed origin without a port; also at the 18:46 start). `vm-health`: all OK except nginx = the
switch window only (80 connection-refused lines at 20:23, 0 5xx). Changelog not posted (rule #263: no script sign-in on
production; text `/root/ops/helpdesk-requester-fix/changelog.md`). Worktree `target` removed after the tests. Scripts and
logs: `/root/ops/helpdesk-requester-fix/`.

Rollback to `80223ab` (same schema, no sidecar change, so only the binary and the proxy copy; tickets filed meanwhile keep
their requester and Unverified flag):

```sh
sudo bash /root/ops/helpdesk-requester-fix/rollback.sh
# = stop orbit-agent orbit; then:
install -m 755 /usr/local/bin/orbit-80223ab /usr/local/bin/orbit
# also the proxy copy /usr/local/lib/orbit-sandbox/orbit; start orbit, orbit-agent; restart orbit-sandbox-egress;
#   vm-health.conf.before-26e0714 back
# Only for a data problem (work after 20:23 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary lines.
```

### November 23, 2026 upgrade: MCP tool list filter and Turn all on/off (web + agent text; no migration)

`main` from `5f13bf5b` to `80223ab7` (fast-forward, 2 commits, branch `mcp-tools-all-on`): each MCP service's tool list
(Settings → Agentic → Workspace → Connected services → Edit) has a filter box (name, title, description) and Turn all on /
Turn all off; with a filter they change only the shown tools ("Turn on N shown"), hidden tools keep their state; one
`enabled_tools` save per click. Web in the binary; mobile `AgentTools` change comes with the next iPhone build. No migration,
env, server, gateway or nginx change. aboutOrbit: 1 sentence in the Agent tools item; what's new: 1 line in `## 2026-11-23`
(the Manage and permanent-delete lines merged, so still 4 lines). Agent `prompt.test.ts` 5 pass, `tsc` clean. Sidecar `src`
copied (`package.json`/lock unchanged).

Deploy id `20261123T173659Z-1047826`. `orbit:80223ab` (image
`sha256:2f4a58dc21c97035075401881eba4ec40819f0b5e974ce4b08798c3e1dc02b50`, label = the full commit; built 17:37 to 18:35
UTC); `deploy/smoke.sh` passed. Hot dry run on a copy: applied 0, schema unchanged, quick_check ok. Signed-in check ONLY on
an isolated copy (rule #263; netns, production mode, S3 cleared, local test session, copy deleted after; `pre/run.sh` +
`ui-check.ts`, 14/14 pass): revision `80223ab7…`; Creators-Wellrox shows the filter, "17 of 47 on", Turn all on/off;
filter "youtube" → "Turn on 13 shown" turns on exactly those 13 (26 of 47), hidden tools unchanged; "Turn off 13 shown"
back; Turn all on 47, Turn all off 0 (writes in the copy only); logout 204; 0 server WARN/ERROR; console errors only the
known copy kinds (logo 500, avatar 404). Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/mcp-tools-all-on/prod-{tool-list,filtered-turned-on}.png`.

Switch (`/root/ops/mcp-tools-all-on/switch.sh`): stopped 18:45:58 UTC; snapshot `01a209ba-ab9c-77cc-85dc-8b0fc92b4bbb`
with `/usr/local/bin/orbit-c01f6ee`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-80223ab.sqlite`; new binary on a copy: applied 0, schema unchanged; sidecar
data `/var/backups/orbit-agent/orbit-agent-before-80223ab.tgz`, old code `/opt/orbit-agent.before-80223ab`; ready 18:46:20
(22 s down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=80223ab`,
`ROLLBACK_TAG=c01f6ee`, `ROLLBACK_BACKUP=01a209ba-…`.

Verified (signed out; no sign-in, token or test data on production): `orbit`, `orbit-agent`, nginx, sandbox egress active,
0 restarts; readiness local and `https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision
`80223ab7…`; schema 20261123132531 (130 rows), quick_check ok; proxy binary = orbit binary; `/opt/orbit-agent/src` = `main`;
sidecar `/health` ok (`mock: false`); `/auth/me` 401; journal of `orbit` and `orbit-agent` since 18:46:15: 0 warnings or
errors. `vm-health`: all OK except nginx = the switch window only (connection refused 18:45-18:46, 0 5xx). Changelog not
posted (rule #263: no script sign-in on production; text `/root/ops/mcp-tools-all-on/changelog.md`). Build-session test
server (:18931) and Vite (:18932) stopped, `/tmp/mcp-tools-all-on` deleted. Scripts and logs: `/root/ops/mcp-tools-all-on/`.

Rollback to `c01f6ee` (same schema, so only the binary, the proxy copy and sidecar code; the tool lists keep the
`enabled_tools` saved with the new buttons):

```sh
sudo bash /root/ops/mcp-tools-all-on/rollback.sh
# = stop orbit-agent orbit; install /usr/local/bin/orbit-c01f6ee as orbit and the proxy copy; /opt/orbit-agent.before-80223ab
#   back; start orbit, orbit-agent; restart orbit-sandbox-egress; vm-health.conf.before-80223ab back
```

### November 23, 2026 upgrade: egress cards keep their request, Allow all, typed yes (1 migration)

`main` from `8af1af6f` to `c01f6eef`: fast-forward to `egress-card-fix` (2 commits, rebased on `8af1af6f` with no conflict).
"Approve" on a sandbox internet access card did nothing when a later call asked the same host (the request's `call_id` was
moved). New table `agent_egress_request_calls` (every call that asked links to its request; backfill from `call_id` and the
egress log), `agent_sandbox_calls.hosts` (`sandbox_shell` optional `hosts` list, one card for all), answer `all` (Allow
all), a driver's plain typed "yes" is an Allow once when exactly one request of the latest run waits. Migration
`20261123132531_egress_request_calls` (additive: 1 table, 1 index, 1 nullable column). No env, nginx or gateway change. Web
in the binary; mobile `EgressCard` change comes with the next iPhone build (no mobile web on this server). What's new: 1 line
added to `## 2026-11-23` (4 lines). Sidecar `src` copied (`package.json`/lock unchanged).

Checks after the rebase: `cargo test -p orbit-server --test agent_sandbox` 33/33 on SQLite and on Postgres; sidecar `npm
test` 131 pass, 0 fail (40 skipped); `packages/api` `agentSandbox.test.ts` 8/8; web and agent `tsc` clean. (Build session
before: mobile tsc + 349 tests, web lint.)

Deploy id `20261123T162049Z-996007`. `orbit:c01f6ee` (image
`sha256:e3159dcb188e1bd2bde1e4e2a83604c1b3eda7d7b59e1939426ddf570977b296`, label = the full commit; built 16:33 to 17:09
UTC before the merge, reused after it); `deploy/smoke.sh` passed. Hot dry run on a copy (netns, S3 cleared, copy deleted
after): applied 1 then 0, schema 20261123132531 (130 rows), 7 link rows (4 `call_id`, 3 from the egress log), counts of all
191 other tables and the old checksums unchanged, integrity_check ok, 0 foreign-key rows, new binary serves; rollback
rehearsal: ec3caf5 refuses (exit 1), `rollback-schema.sql`, schema equal to the source, ec3caf5 serves, migrate again equal.
The stopped dry run in the switch window again (without serve).

Switch (`/root/ops/egress-card-fix/switch.sh`): stopped 17:10:20 UTC; snapshot `01a20963-1ee5-73fe-b8c1-ea6e7cf3d5b3` with
`/usr/local/bin/orbit-ec3caf5`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-c01f6ee.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-c01f6ee.tgz`, old code `/opt/orbit-agent.before-c01f6ee`; ready 17:10:48 (28 s
down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=c01f6ee`, `ROLLBACK_TAG=ec3caf5`,
`ROLLBACK_BACKUP=01a20963-…`.

Verified (signed out; no sign-in, token or test data on production): `orbit`, `orbit-agent`, nginx, sandbox egress active,
0 restarts; readiness (6 checks) local and `https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision
`c01f6eef…`; schema 20261123132531 (130 rows), table `agent_egress_request_calls` with 7 rows, column `hosts`, quick_check
ok; proxy binary = orbit binary; `/opt/orbit-agent/src` = `main`; sidecar `/health` ok (`mock: false`); egress routes
answer as before the switch with no session (`GET …/agents/egress-requests?conversation_id=…` 401, `…/sandbox` 401, the
POST routes 422 on an empty body, never 404 or 5xx); `verify-production.sh` readiness, `/auth/me` 401, HSTS ok; journal of
`orbit` and `orbit-agent` since 17:10:40: 0 warnings or errors. Not done: a signed-in check of the card buttons (no agent
has `sandbox_shell` ticked on production). Scripts and logs: `/root/ops/egress-card-fix/`.

Rollback to `ec3caf5` (schema step first: ec3caf5 refuses the unknown migration; lost: the extra call links and hosts lists):

```sh
sudo bash /root/ops/egress-card-fix/rollback.sh
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-ec3caf5.sqlite;
#   sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/egress-card-fix/rollback-schema.sql; then:
install -m 755 /usr/local/bin/orbit-ec3caf5 /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-c01f6ee back; start orbit, orbit-agent; restart orbit-sandbox-egress;
#   vm-health.conf.before-c01f6ee back
# Only for a data problem (work after 17:10 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
```

### November 23, 2026 upgrade: MCP integrations read large tool lists and results (server only; no migration)

`main` from `85acdfd9` to `ec3caf51` (fast-forward, 1 commit, branch `mcp-large-answers`): Orbit as an MCP client reads
`tools/list` up to 16 MiB and `tools/call` results up to 32 MiB (all other outbound calls stay at 1 MiB); a tool
`inputSchema` over 8 KiB is kept as its top-level arguments. Cause: Higgsfield's `tools/list` is over 1 MiB, so Test failed
and no tools were kept (`agent_integrations` row `higgsfield`: OAuth connected, no tools). Server only: no migration, env,
web, mobile, gateway or nginx change; `apps/agent` unchanged, so no aboutOrbit or what's-new edit.

Deploy id `20261123T140734Z-931296`. `orbit:ec3caf5` (image
`sha256:87b8fc75d88b6a945455bd370c6d756b660543391ad72a96d62ce7d29e73ee6f`, label = the full commit; waited ~35 min for the
build lock behind other worktrees' builds, built 14:50 to 15:11 UTC); `deploy/smoke.sh` passed. Hot dry run on a copy:
applied 0, schema unchanged, quick_check ok. Signed-in check ONLY on an isolated copy (rule #263: no script sign-ins on
production; copy of the production DB in a netns, production mode, S3 settings cleared, local test session in the copy, copy
deleted after; `pre/run.sh` + `ui-check.ts`, all pass): revision `ec3caf51…`; 10 pages render (incl. `/settings/agentic`);
logout 204; 0 server WARN/ERROR; console errors only the known copy kinds (logo 500, avatars 404, chat file 500, R2
thumbnails: no network). Screenshot `/root/.local/share/com.jean.desktop/pasted-images/mcp-large-answers-deploy/`.

Switch (`/root/ops/mcp-large-answers/switch.sh`): stopped 15:17:14 UTC; snapshot `01a208fb-938f-755c-b3fe-9af03899a120`
with `/usr/local/bin/orbit-2d7312b`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-ec3caf5.sqlite`; new binary on a copy: applied 0, schema unchanged; sidecar
data `/var/backups/orbit-agent/orbit-agent-before-ec3caf5.tgz`, old code `/opt/orbit-agent.before-ec3caf5`; ready 15:17:36
(22 s down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=ec3caf5`,
`ROLLBACK_TAG=2d7312b`, `ROLLBACK_BACKUP=01a208fb-…`.

Verified (signed out; no sign-in, token or test data on production): `orbit`, `orbit-agent`, nginx, sandbox egress active,
0 restarts; readiness local and `https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision
`ec3caf51…`; schema 20261121152429 (129 rows), quick_check ok; proxy binary = orbit binary; `/opt/orbit-agent/src` = `main`;
sidecar `/health` ok (`mock: false`); MCP `tools/list` with no token 401; `verify-production.sh` readiness, `/auth/me` 401,
HSTS ok; `deploy/verify-spa.ts` signed out through a local TLS hop ok (through Cloudflare on `orbit-app` it fails only on
Cloudflare's injected `beacon.min.js`, blocked by the CSP: not from this deploy); journal of `orbit` and `orbit-agent` since
15:17:30: 0 warnings or errors, real MCP client sessions served. `vm-health`: nginx WARN = the switch window only (connection
refused, 0 5xx). The Higgsfield path itself is checked by the owner: Settings → Agentic → Higgsfield Reconnect + Test.
Scripts and logs: `/root/ops/mcp-large-answers/`.

Rollback to `2d7312b` (same schema, so only the binary, the proxy copy and sidecar code; with 2d7312b, Higgsfield's Test
fails again):

```sh
sudo bash /root/ops/mcp-large-answers/rollback.sh
# = stop orbit-agent orbit; install /usr/local/bin/orbit-2d7312b as orbit and the proxy copy; /opt/orbit-agent.before-ec3caf5
#   back; start orbit, orbit-agent; restart orbit-sandbox-egress; vm-health.conf.before-ec3caf5 back
```

### November 23, 2026 upgrade: API/MCP agent tools and the Manage scopes (group 3; no migration)

`main` from `fbf2ba94` to `2d7312b0`: fast-forward to `api-agent-tools` (11 commits, port of coollabsio/orbit `3860dd71`,
`c1467e24`, `c9a1aa2f`, `e0991fee`, `00f614a9`, spec `374e1022`): 71 more MCP tools (23 → 94 without Drive) and 76 more REST
operations under `/api/public/v1/workspaces/{id}/…` for API tokens and OAuth clients (relations, activity, task and doc
trash and restore, milestones, cycles, labels, bulk, views, notifications, files up to 1 MiB, doc comments, versions, search,
favorites, due dates), new scopes `tasks:manage` and `docs:manage` (Manage level in Settings → API tokens and on the consent
page; never for service accounts or agents), permanent `delete_task` needs `tasks:manage` (MCP and REST). Existing tokens
and connections gain no delete and no access change; external agents, profiles, the sandbox and Donna gain nothing. No
migration, no env, gateway or nginx change. aboutOrbit: the API tokens line names Manage. What's new: entry `## 2026-11-23`
(3 lines, the date is the deploy date); the oldest entry (2026-11-14) left, 8 entries. Build report:
`/root/.local/share/com.jean.desktop/agents/feature-builder/group3-report.md` (open findings 8 to 15 there).

Checks on merged `main` (web built with `ORBIT_BUILD_REVISION=2d7312b0…`, tests compiled with the same value, no debug
info): SQLite `api_agent_tools` 16, `mcp_api` 19, `public_api` 34, `external_agents` 12 pass; agent `prompt.test.ts` 5 pass,
agent `tsc` clean. `target/` removed after.

Deploy id `20261123T092313Z-688407`. `orbit:2d7312b` (image
`sha256:ae1b42b78a7df63063dd3cea39c49e4a24c6e3da7f9e7392c20468f83597bacb`, label = the full commit; 09:23 to 10:00 UTC);
`deploy/smoke.sh` passed. Hot dry run on a copy: applied 0, schema unchanged, quick_check ok. Signed-in check ONLY on an
isolated copy (migrated copy of the production DB in a netns, S3 settings cleared, local test session in the copy, copy
deleted after; `pre/run.sh` + `ui-check.ts`, all pass): revision `2d7312b0…`; 9 pages render; token form shows Manage for
Tasks and Docs; two tokens made in the copy: MCP `tools/list` 76 tools (Write) and 94 (Write + Manage, 18 more;
`delete_milestone`, `delete_label`, `set_doc_lock` only with Manage); `list_teamspaces`, `list_task_trash`,
`list_doc_trash` and the REST `tasks/trash`, `teamspaces`, `docs/trash` answer 200; no token 401; both revoked. Console
errors only the known copy kinds (logo 500, avatars 404, a chat file 500: files in S3). Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/group3-api-tools/`.

Switch (`/root/ops/api-agent-tools/switch.sh`): stopped 10:10:00 UTC; snapshot `01a207e2-4b40-758a-a3ee-aaf3628aadf6` with
`/usr/local/bin/orbit-b7fb575`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-2d7312b.sqlite`; the new binary on a copy: applied 0, schema unchanged,
quick_check ok; sidecar data `/var/backups/orbit-agent/orbit-agent-before-2d7312b.tgz`, old code
`/opt/orbit-agent.before-2d7312b`; ready 10:10:25 (25 s down). Sandbox egress proxy: new binary copied, restarted.
`vm-health.conf`: `PROD_TAG=2d7312b`, `ROLLBACK_TAG=b7fb575`, `ROLLBACK_BACKUP=01a207e2-…`.

Verified (all signed out; no person signed in on production, no token, webhook or test data made there): `orbit`,
`orbit-agent`, nginx, oidc gateway, sandbox socket and egress active, 0 restarts; readiness local and
`https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `2d7312b0…`; schema 20261121152429
(129 rows), quick_check ok; proxy binary = orbit binary; `/opt/orbit-agent/src` = `main`; sidecar `/health` ok
(`mock: false`); new REST routes with no token 401 (404/405 before), MCP `tools/list` with no token or a wrong token 401
with the `WWW-Authenticate` resource metadata (`/root/ops/api-agent-tools/routes-{before,after}.log`); `deploy/verify-spa.ts`
signed out through a local TLS hop ok, `/api/v1/auth/me` 401 with HSTS; journal 10:10:25 to 10:15:50: only the 2 known
"allowed origin without a port" start warnings. `vm-health`: nginx FAIL = the switch window only (50 connection refused at
10:10, 0 5xx). Production DB writes by the deploy: none from the checks; the backup reads the DB; the start ran its usual
`file.preview.backfill` job (10:10:25). Root-owned files of the merge given back to exedev. Scripts and logs:
`/root/ops/api-agent-tools/`.

Rollback to `b7fb575` (same schema, so only the binary, the proxy copy and sidecar code; b7fb575 drops the unknown
`tasks:manage`/`docs:manage` names when it reads a token, so a Manage token made after the switch keeps only Read/Write):

```sh
sudo bash /root/ops/api-agent-tools/rollback.sh
# = stop orbit-agent orbit; then:
install -m 755 /usr/local/bin/orbit-b7fb575 /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-2d7312b back; start orbit, orbit-agent; restart orbit-sandbox-egress;
#   vm-health.conf.before-2d7312b back
```

### November 22, 2026 upgrade: project icons (1 migration)

`main` from `d13ba42c` to `b7fb575b`: fast-forward to `project-icons` (8 commits, port of coollabsio/orbit `03fd0cfc`,
issue #146): project icon image (table `project_icons`, `GET`/`PUT`/`DELETE …/projects/{id}/icon`, `icon_url` on projects),
shown in place of the color dot on web and mobile (the iPhone app needs its next build), blob reference count, storage list
and private project rules. Migration `20261121152429_project_icons` (additive: 1 table, 1 index). No env change. aboutOrbit:
new line "Project icon". What's new: entry `## 2026-11-22` (1 line); the oldest entry (2026-11-13) left, 8 entries. Branch
checks (by the branch agent): icon tests SQLite and Postgres, openapi, tasks, private projects, mcp, workspaces, platform
pass; e2e 23/23. Known and not a blocker: `guest_access` fails in its second assert (7 helpdesk and chat report operations
without fixtures).

Deploy id `20261122T172948Z-359329`. `orbit:b7fb575` (image
`sha256:164ddbd560019915c5ee5613233f276e1b0bf40836593f1836a0593ffe06ea20`, label = the full commit; 17:30 to 18:09 UTC);
`deploy/smoke.sh` passed. Built bundle of that image on a migrated copy of the production DB (production mode, netns, S3
settings cleared, local test session): 11 pages render, upload and Remove through the UI work, 0 page errors; its console
errors (logos, avatars, chat files that the copy does not have, and the probe's 404) are the same kinds as with 78f8c7d on the
same copy. Dry run on a hot copy: applied 1 then 0, schema 20261121152429 (129 rows), row counts of all 190 other tables and
the old checksums unchanged, integrity_check ok, 0 foreign-key rows; new binary serves. Rollback rehearsal on the copy with
one icon row: 78f8c7d refuses (exit 1), `rollback-schema.sql`, schema equal to the source, 78f8c7d starts and is ready,
migrate again equal. Both again (without serve) on the copy of the stopped database.

Switch (`/root/ops/project-icons/switch.sh`): stopped 18:13:16 UTC; snapshot `01a20476-5f01-7326-8d5f-249a92e1a53c` with
`/usr/local/bin/orbit-78f8c7d`, verified (in the S3 bucket); plain copy
`/var/backups/orbit/pre-migration/orbit-before-b7fb575.sqlite` (integrity ok); sidecar data
`/var/backups/orbit-agent/orbit-agent-before-b7fb575.tgz`, old code `/opt/orbit-agent.before-b7fb575`; ready 18:13:45 (29 s
down). Sandbox egress proxy: new binary copied, restarted. `vm-health.conf`: `PROD_TAG=b7fb575`, `ROLLBACK_TAG=78f8c7d`,
`ROLLBACK_BACKUP=01a20476-…`.

Verified: `orbit`, `orbit-agent`, nginx, app/hooks/oidc gateways, oidc tunnel, sandbox socket/egress/gc, Donna socket active,
0 restarts; readiness (6 checks) local and `https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision
`b7fb575b…`; schema 20261121152429 (129 rows), quick_check ok, 0 icons; proxy binary = orbit binary; `/opt/orbit-agent/src` =
`main`; sidecar `/health` ok (`mock: false`); icon routes with no session 401 (404 before); journal since the switch: only
the 2 known "allowed origin without a port" start warnings and the gateway's refused connections in the switch window.
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed. Signed-in check as David Dusi (2 temporary sessions, writes blocked, logged
out, revoked; `ui-check.ts`, all pass): 11 pages desktop, dark and phone, 3 projects with the color dot, Upload icon in Project
settings → General; no new console error. No icon was set and no real data changed. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/project-icons-deploy/`. `vm-health`: nginx FAIL = the switch window only (70
connection refused, 0 5xx). Scripts and logs: `/root/ops/project-icons/`.

Rollback to `78f8c7d` (schema step first: 78f8c7d refuses the unknown migration; lost: only icons people set):

```sh
sudo bash /root/ops/project-icons/rollback.sh
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-78f8c7d.sqlite;
#   sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/project-icons/rollback-schema.sql; then:
install -m 755 /usr/local/bin/orbit-78f8c7d /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-b7fb575 back; start orbit, orbit-agent; restart orbit-sandbox-egress;
#   vm-health.conf.before-b7fb575 back
# Only for a data problem (work after 18:13 UTC is lost), Orbit stopped: copy the plain copy above over
#   /var/lib/orbit/orbit.sqlite (owner orbit, mode as before; remove -wal and -shm), then the binary and sidecar lines.
```

### November 21, 2026 upgrade: upstream port (slow work out of the write lock, write lock scopes, InfoTip, phone dialog sheets; no migration)

`main` from `751b5647` to `78f8c7d1`: fast-forward to `upstream-port-1121` (5 commits). Ported from coollabsio/orbit:
`3b2f5f87` by hand (`e64b6c36`): S3/blob store calls leave the write transactions (`prepare`/`prepare_bytes`, then
`finalize_*_in_transaction`; also the fork's helpdesk intake, file previews, page file saves and workspace logo), reconcile
and the retention file purge call the store after commit, S3 timeouts (60 s + 1 s/MiB; HEAD/DELETE 15 s), Postgres
`lock_timeout` 30 s, new setting `ORBIT_DATABASE_MAX_CONNECTIONS` (5 SQLite / 20 Postgres), `PoolTimedOut` retried, an
unreadable job row becomes dead, batched retention purge (with the fork's Drive, logo, preview and page version tables).
`f9ebf329` by hand (`facbe51c`): `workspace_transaction` / `jobs_transaction` lock scopes (Postgres only; SQLite keeps
`BEGIN IMMEDIATE`, so production write behavior does not change), `ORBIT_WRITE_LOCK`, the slow-lock monitor; only the
upstream first wave uses the workspace scope, every fork-only writer stays global (fork note in
`docs/specs/2026-11-19-write-lock-scopes.md`). Cherry-picks `e4670de0` (`bc79a18e`, InfoTip click in a label no longer
focuses the field) and `ddc44ab1` (`0b3f661c`, dialogs as bottom sheets above the keyboard on phones; the fork's FileViewer
opts out). Not needed: `54c064a6` (our image workflow builds only `main` and inspects the tag it created) and `b46b7787`
(already formatted). No migration, no env change: `ORBIT_DATABASE_MAX_CONNECTIONS` stays unset (SQLite default 5, as
before). aboutOrbit: no change (it does not describe dialog positions or info tips). What's new: new entry `## 2026-11-21`
(2 lines: phone dialog sheets, info tip fix; `78f8c7d1`); the oldest entry (2026-11-12) left, 8 entries.

Checks on the branch: SQLite and Postgres, platform `--lib`, `write_lock`, `config`, `jobs`, `database`, `files` all
pass; server `--lib` and 23 suites (attachments, support, page files, logo, workspaces, tasks, pages, backup items, chat,
chat media, collab, Drive, agent api/drive/profiles/sandbox/task runs, external agents, scheduled, routine scripts,
app smoke) pass, except `chat_live::chat_events_go_to_the_members_who_may_see_them` on both databases: it also fails on
`main` (the test expects `/chat/<id>`; `push/mod.rs:858` adds `?workspace=` since `d46302e3`, not touched here). Web
`tsc -b`, mobile `tsc` and `bun test src` (349) clean; agent `prompt.test.ts` 5 pass. Browser e2e on a test instance
(new web build, then the image's own bundle): InfoTip click keeps focus off `project-key` (main: focuses it), New channel
on a 390 px phone is a sheet 8 px from the edges and ends above a simulated keyboard (main: centered). Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/upstream-port-1121/`.

Deploy id `20261121T191950Z-110036`. `orbit:78f8c7d` (image
`sha256:109ec94ee844779f2be90f1f33118895ac70e75e659e22f5acaeb8c80d00f9b7`, label = the full commit; 19:20 to 20:00 UTC);
`deploy/smoke.sh` passed. Hot dry run on a copy: applied 0, schema unchanged, quick_check ok. Switch
(`/root/ops/upstream-port-1121/switch.sh`): stopped 20:05:05 UTC; snapshot `01a1ffb6-63fd-701d-b31e-4648ad8a7751` with
`/usr/local/bin/orbit-6e7d294`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-78f8c7d.sqlite`; the new binary on a copy: applied 0, schema unchanged,
quick_check ok; sidecar data `/var/backups/orbit-agent/orbit-agent-before-78f8c7d.tgz`, old code
`/opt/orbit-agent.before-78f8c7d`; ready 20:05:31 (26 s down). Sandbox egress proxy: the new binary copied to
`/usr/local/lib/orbit-sandbox/orbit` and `orbit-sandbox-egress` restarted. `vm-health.conf`: `PROD_TAG=78f8c7d`,
`ROLLBACK_TAG=6e7d294`, `ROLLBACK_BACKUP=01a1ffb6-…`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-sandbox.socket`, `orbit-sandbox-egress` active, 0 restarts; readiness
local and `https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `78f8c7d1…`; schema
20261119125533 (128 rows); proxy binary = orbit binary; `/opt/orbit-agent/src` = `main`; sidecar `/health` ok
(`mock: false`); journal since the switch: only the 2 known "allowed origin without a port" start warnings (also at the
6e7d294 start). Signed-in check as David Dusi (temporary session, every write blocked, logged out, session revoked;
`ui-check.ts`, all pass): InfoTip in Project settings → General → Tag shows its tip and leaves the field unfocused (a
click on the label text still focuses it); Chat → New → New channel at 390 × 844 is a bottom sheet (x 8, width 374,
bottom 836) and ends at 500 px above a simulated 336 px keyboard. Screenshots `prod-5-infotip-desktop.png`,
`prod-6-sheet-phone.png`, `prod-6-sheet-phone-keyboard.png` in the folder above. `vm-health`: nginx WARN = the switch
window only (connection refused, 0 5xx). Root-owned files of the merge given back to exedev. Scripts and logs:
`/root/ops/upstream-port-1121/`.

Rollback to `6e7d294` (same schema, so only the binary, the proxy copy and sidecar code):

```sh
sudo bash /root/ops/upstream-port-1121/rollback.sh
# = stop orbit-agent orbit; then:
install -m 755 /usr/local/bin/orbit-6e7d294 /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-78f8c7d back; start orbit, orbit-agent; restart orbit-sandbox-egress;
#   vm-health.conf.before-78f8c7d back
```

### November 19, 2026 upgrade: agents change, pause, resume and delete routines from chat (no migration)

`main` from `41c926e4` to `6e7d2949`: fast-forward to `routine-edit` (2 commits, rebased on `41c926e4`). New agent tool
`update_routine` (`apps/agent/src/scheduled.ts`; `TOOL_CATALOG` 62, `route_need`): an agent edits (instruction, schedule,
time zone, channel, name), pauses, resumes or deletes a routine through `/agent-tools/scheduled`
(`scheduled/routes.rs`, `scheduled/store.rs`) only after the driver's yes in the thread, with an old → new card (for a
delete: which routine). Same rules as Settings: only the creator edits or resumes; owners and admins may also pause or
delete anyone's; guests never. No migration, no env change. aboutOrbit (rule #76) names `update_routine` and who may do
what (it was in the branch). What's new: the rebase had no conflict; the branch's `## 2026-11-20` placeholder was removed
and its text joined to the 3rd line of the 2026-11-19 entry (still 4 lines, 8 entries; `6e7d2949`).

Checks on the rebased branch: agent `tsc` clean, agent tests 129 pass, 0 fail (40 skipped; Node 24); `scheduled_api`
13/13 on SQLite and on Postgres; `agent::profiles` 4/4. No browser check in this deploy (the e2e screenshots
`pasted-images/routine-edit/1-4` are from the test instance).

Deploy id `20261119T202614Z-3811883`. `orbit:6e7d294` (image
`sha256:b6f30492173780ba624e02f380a6bc8f425339abf8fce9b2bead94cec8c94da2`, label = the full commit; 20:27 to 21:10 UTC);
`deploy/smoke.sh` passed. Switch (`/root/ops/routine-edit/switch.sh`): stopped 21:12:15 UTC; snapshot
`01a1f5a7-2ae3-7092-a17e-76771504cc13` with `/usr/local/bin/orbit-15a4db4`, verified, `backup-rehearsal.sh` passed;
plain copy `/var/backups/orbit/pre-migration/orbit-before-6e7d294.sqlite`; the new binary on a copy: applied 0, schema
unchanged, quick_check ok; sidecar data `/var/backups/orbit-agent/orbit-agent-before-6e7d294.tgz`, old code
`/opt/orbit-agent.before-6e7d294`; ready 21:12:36 (21 s down). Sandbox egress proxy: the new binary copied to
`/usr/local/lib/orbit-sandbox/orbit` and `orbit-sandbox-egress` restarted. `vm-health.conf`: `PROD_TAG=6e7d294`,
`ROLLBACK_TAG=15a4db4`, `ROLLBACK_BACKUP=01a1f5a7-…`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-sandbox.socket`, `orbit-sandbox-egress` active, 0 restarts; readiness
local and `https://orbit-app.easytomanage.com/health/ready` 200; `/orbit-build.json` revision `6e7d2949…`; schema
20261119125533 (128 rows); proxy binary = orbit binary; `/opt/orbit-agent/src` = `main`; sidecar `/health` ok
(`mock: false`); journal since the switch: no warnings. `vm-health`: nginx FAIL = the switch window only (21:12,
connection refused, 0 5xx); OOM WARN = known; docker WARN = `orbit-mailpit`. Scripts and logs: `/root/ops/routine-edit/`.

Rollback to `15a4db4` (same schema, so only the binary, the proxy copy and sidecar code):

```sh
sudo bash /root/ops/routine-edit/rollback.sh
# = stop orbit-agent orbit; then:
install -m 755 /usr/local/bin/orbit-15a4db4 /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-6e7d294 back; start orbit, orbit-agent; restart orbit-sandbox-egress;
#   vm-health.conf.before-6e7d294 back
```

### November 19, 2026 upgrade: public Terms of Service and Privacy Policy pages (no migration)

`main` from `824db0ae` to `15a4db47`: fast-forward to `legal-pages` (rebased on `824db0ae`). Code: public routes
`/terms` and `/privacy` (`features/legal/*`, effective 2026-11-19, no Draft banner), "Terms · Privacy" links under the
sign-in form and in the account menu; `15a4db47`: aboutOrbit names the pages and the links, what's new 2026-11-19 (added
to the 4th line, the entry keeps 4 lines). Web and sidecar text only: no migration, no env change, no server code change.

Checks on `main`: web `tsc -b` clean; `legalRoutes.test.ts` 1 pass; agent `tsc` clean, `prompt.test.ts` 5 pass (Node 24).

Deploy id `20261119T191233Z-3782385`. `orbit:15a4db4` (image
`sha256:b09ae1d52c3be74ce6b34ae570bb7519409a7c06dc385d11b207395b3970c505`, label = the full commit; 19:13 to 20:02 UTC);
`deploy/smoke.sh` passed. Switch (`/root/ops/legal-pages/switch.sh`): stopped 20:02:51 UTC; snapshot
`01a1f567-a0a4-7155-ba7f-22a04434c9ea` with `/usr/local/bin/orbit-8e437f7`, verified, `backup-rehearsal.sh` passed; plain
copy `/var/backups/orbit/pre-migration/orbit-before-15a4db4.sqlite`; the new binary on a copy: applied 0, schema
unchanged, quick_check ok; sidecar data `/var/backups/orbit-agent/orbit-agent-before-15a4db4.tgz`, old code
`/opt/orbit-agent.before-15a4db4`; ready 20:03:10 (19 s down). Sandbox egress proxy: the new binary copied to
`/usr/local/lib/orbit-sandbox/orbit` and `orbit-sandbox-egress` restarted (the binary step of `setup.sh`; all of
`setup.sh` needs `orbit-agent-sandbox:8e437f7`, which is removed). `vm-health.conf`: `PROD_TAG=15a4db4`,
`ROLLBACK_TAG=8e437f7`, `ROLLBACK_BACKUP=01a1f567-…`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-sandbox.socket`, `orbit-sandbox-egress` active, 0 restarts; readiness
local and `https://orbit-app.easytomanage.com/health/ready` 200; revision `15a4db47…`; `/terms`, `/privacy`, `/login`, `/`
200; proxy binary = orbit binary; `/opt/orbit-agent/src` = `main`; journal since the switch: no warnings. Browser
without a session (`ui-check.ts`, all pass): `https://orbit-app.easytomanage.com/terms` and `/privacy`, light and dark,
200, no sign-in redirect, no Draft banner, "Effective: 2026-11-19", no console errors; `/login` shows the Terms and
Privacy links. Screenshots `/root/.local/share/com.jean.desktop/pasted-images/legal-pages/{terms,privacy}-{light,dark}.png`,
`login-links.png`. `vm-health`: nginx WARN = the switch window, 0 5xx; OOM WARN = known; docker WARN = `orbit-mailpit`.
Not done: a signed-in check of the account-menu link. Scripts and logs: `/root/ops/legal-pages/`.

Rollback to `8e437f7` (same schema, so only the binary, the proxy copy and sidecar code):

```sh
sudo bash /root/ops/legal-pages/rollback.sh
# = stop orbit-agent orbit; then:
install -m 755 /usr/local/bin/orbit-8e437f7 /usr/local/bin/orbit
# also the proxy copy, /opt/orbit-agent.before-15a4db4 back; start orbit, orbit-agent; restart orbit-sandbox-egress;
#   vm-health.conf.before-15a4db4 back
```

### November 19, 2026 upgrade: Arthur pilot Part A, agent sandbox installed, no agent ticked (no migration)

`main` from `9aec0e06` to `8e437f7e`: `--no-ff` merge of `sandbox-arthur-pilot` at `1d8e6c48` (no conflict; the branch
already had `faba3a4c`, so the merged tree differs from the tested branch only by the `9aec0e06` docs). Code: the broker
puts the call token, the proxy password and the script in a root-only `--process` spec file, never on a command line
(phase 9, finding 7); `send_files` posts result files in the thread (`POST /api/internal/agent/files`, sidecar secret);
`setup.sh --key-group`; aboutOrbit follows the sidecar's broker socket ("Agent sandbox (pilot)"). No migration, no
what's new (Part B adds it). Branch checks: session 2c618d23.

Deploy id `20261119T180921Z-3751892`. `orbit:8e437f7` (image
`sha256:1146e888475789bb2ee69dc6636efb6612f9d3928a2f3a9b75a75dcfa4d172b8`, label = the full merge commit; 18:10 to 18:55
UTC); `deploy/smoke.sh` passed. Code switch (`/root/ops/sandbox-pilot/switch.sh`): stopped 19:02:15 UTC; snapshot
`01a1f530-2504-72a4-9772-746f9fc3cafd` with `/usr/local/bin/orbit-faba3a4`, verified, `backup-rehearsal.sh` passed; plain
copy `/var/backups/orbit/pre-migration/orbit-before-8e437f7.sqlite` (sha256 `426044948dbfd66d…`); the new binary on a
copy of it: applied 0, schema and checksums unchanged, quick_check ok; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-8e437f7.tgz`, old code `/opt/orbit-agent.before-8e437f7` (`package.json` and
lock unchanged); ready 19:02:35 (20 s down). `vm-health.conf`: `PROD_TAG=8e437f7`, `ROLLBACK_TAG=faba3a4`,
`ROLLBACK_BACKUP=01a1f530-…`.

Pilot Part A (`PILOT.md` steps 2-6, `/root/ops/sandbox-pilot/pilot.sh`): host guards checked, all values as in step 2
(not changed). `orbit-agent-sandbox:8e437f7` built with `orbit-limited`, `setup.sh --client-group orbit-agent --key-group
orbit --image orbit-agent-sandbox:8e437f7 --orbit-url http://127.0.0.1:8080 --egress-bin /usr/local/bin/orbit`; rootfs id
`sha256:b457d2caee2dc3c6ecf212541b1141f1ca22ad94fc736500dd329137036d36d7` (the image is removed). `ProtectProc=invisible`
drop-ins (`protect-proc.conf`) on `orbit`, `orbit-agent`, `orbit-sandbox-egress`; `ORBIT_AGENT_SANDBOX_KEY_FILE` added
(old file `/etc/orbit/orbit.env.before-sandbox-pilot`); `orbit-agent.service.d/orbit-sandbox.conf` with
`AGENT_SANDBOX_BROKER_SOCKET`. Orbit restarted 19:03:23, ready 19:03:37. The nft table `inet orbit_sandbox` is made by the
broker only at the first sandbox start, so the step 3 check found none: made at once with the broker's own
`ensure_nft()` (env `/etc/orbit-sandbox/broker.env`), 2 `dport 3128` rules. After a reboot it is gone again until the
first sandbox: the proxy then listens on `0.0.0.0:3128` with no drop rule (it still needs a per-call password).

Verified: `orbit`, `orbit-agent`, nginx, `orbit-sandbox.socket`, `orbit-sandbox-gc.timer`, `orbit-sandbox-egress` active,
0 restarts, `ProtectProc=invisible` on the 3; readiness (all 6 checks) local, nginx and
`https://orbit-app.easytomanage.com/health/ready` (200); revision `8e437f7e…`; schema 20261119125533 (128 rows); runsc
`release-20261109.0`; key `-rw-r----- root:orbit`; socket `srw-rw---- root:orbit-agent`; the proxy binary = the orbit
binary; sidecar `/health` `sandbox: true`, its env has both sandbox sockets; aboutOrbit from `/opt/orbit-agent/src` with
the sidecar's env: "Agent sandbox (pilot)"; no secret (broker key, egress token, the secrets and key files of
`orbit.env` and `agent.env`) in any `/proc/*/cmdline`; `routes.sh`: was 404 `sandbox_off`, now 401/422, never 200;
0 sandbox settings, 0 egress rules, 0 calls, no agent with `sandbox_shell`; journal: no warning other than the known
start warnings. `vm-health`: nginx FAIL = 55 "Connection refused" lines of the two restarts (19:02, 19:03), 0 5xx; OOM
WARN = known; docker WARN = `orbit-mailpit`; git-owner WARN fixed with chown. Not done: Part B (the owner ticks Sandbox on
Arthur, first call), a signed-in check. Scripts and logs: `/root/ops/sandbox-pilot/`. After each later Orbit deploy, run
`setup.sh` again with the same options (the proxy's copy of the binary).

Rollback: the pilot alone (keeps 8e437f7) `sudo bash /root/ops/sandbox-pilot/pilot-undo.sh` (key line, sidecar drop-in,
`protect-proc.conf` removed; socket and proxy stopped; restarts). The code to `faba3a4` (no data step: no schema change):

```sh
sudo bash /root/ops/sandbox-pilot/rollback.sh
# = stop orbit-agent orbit; the pilot lines above; then the binary:
install -m 755 /usr/local/bin/orbit-faba3a4 /usr/local/bin/orbit
#   /opt/orbit-agent.before-8e437f7 back; start orbit, orbit-agent; vm-health.conf.before-8e437f7 back
```

### November 19, 2026 upgrade: external agents, phase 2: push (1 migration)

`main` from `86cc6251` to `faba3a4c`: `--no-ff` merge of `external-agents-push` at `4d531973` (1 commit, rebased on
`86cc6251`). Orbit sends each input of an external agent that has a **Push URL** to that URL (`agent/external_push.rs`,
a loop every 2 s), signed like chat webhook events (HMAC `v0:{ts}:{body}`, `X-Orbit-Signature` + `X-Slack-Signature`,
https on public addresses only, no redirects, 3 s); tries at once, then after 10 s, 60 s and 5 min; after the last try
the input stays for `wait_for_messages` and the card shows "Push failing". New routes `GET …/agents/{id}/push-secret`
and `POST …/agents/{id}/push-secret/rotate` (owners and admins); `push_url` in `POST/PATCH …/external`. A reply in a
thread where an external agent posted reaches it without a new @mention. Mobile: Edit on an external agent saves on
`PATCH …/external` (was 422). Migration `20261119125533_external_agent_push` (additive): `agent_profiles.push_url`,
`push_secret` (sealed with the app key), `push_since`; `agent_inputs.push_attempts`, `push_next_at` and the partial
index `agent_inputs_push`; table `agent_push_deliveries`. `ORBIT_AGENT_PUSH_ALLOW_LOCAL` is not set in
`/etc/orbit/orbit.env` (`switch.sh` refuses if it is; the server refuses it without `ORBIT_ENV=development`). No agent
has a Push URL after the switch (0 rows): Muse and webhook `01a1debe` are unchanged; the Muse switch is a separate step
(`.ai/muse-push-migration.md`). What's new: the push sentence added to the External agents line of the 2026-11-19 entry
("A server agent can get each message at once at its **Push URL**, and replies in a thread where it answered reach it
without a new @mention."); aboutOrbit: Push URL and thread follow-ups, next to the report/block and @handle text.

Rebase on `86cc6251`: conflict only in `apps/agent/src/prompt.ts` (aboutOrbit: kept the @handle sentence of main and
the push text of the branch). `external.rs` merged by itself and keeps `handle::email` on create and `handle::sync` on
rename; `whats-new.md` merged by itself (push text made shorter); `openapi_contract` counts and the SDK did not
conflict. Checks on the rebased branch: `external_agents` 12/12 and `agent_api` 22/22 on SQLite and Postgres;
`openapi_contract` 19/19; web `tsc` clean; mobile `tsc` clean, `bun test src` 349 pass; agent tests (prompt, profiles,
helpers, agent) 51/51, agent `tsc` clean. No browser check in this deploy.

Deploy id `20261119T164518Z-3697528`. `orbit:faba3a4` (image
`sha256:dd4a51f2678eb635b995f01a5f83d91e081da94133e25e70670ed7bff510b8d8`, label = the full merge commit; 16:46 to 17:35
UTC); `deploy/smoke.sh` passed. Migration dry run (hot copy, and in the switch on a copy of the stopped database;
`/root/ops/external-agents-push/dryrun.sh`): applied 1 then 0, schema 20261119125533 (128 rows), counts (13 users, 173
tasks, 1595 chat messages, 3 agents, 427 agent inputs, 2 unacked) and old checksums unchanged, quick_check ok, 0 FK rows;
`serve` on the copy under `unshare -n`: no error other than object storage (no network); the old binary refuses the new
schema; `rollback-schema.sql` (drop the table, the index and the 5 columns) gives the exact old schema and counts, the
old binary then starts (0 applied), and the new binary migrates again to the same schema.

Switch (`switch.sh`): stopped both services 17:43:30 UTC; snapshot `01a1f4e8-0e28-7452-b376-64cfd158061f` with
`/usr/local/bin/orbit-5b0d980`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-faba3a4.sqlite` (sha256 `28db47ca8750edc0…`); sidecar data
`/var/backups/orbit-agent/orbit-agent-before-faba3a4.tgz`; sidecar code copied (old `/opt/orbit-agent.before-faba3a4`;
`package.json` and the lock file unchanged). `orbit` and `orbit-agent` ready 17:44:20 (50 s down). `vm-health.conf`
(old copy `.before-faba3a4`): `PROD_TAG=faba3a4`, `ROLLBACK_TAG=5b0d980`,
`ROLLBACK_BACKUP=01a1f4e8-0e28-7452-b376-64cfd158061f`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready` (200); `/orbit-build.json` revision `faba3a4c…`; schema 20261119125533
(128 rows), quick_check ok; journal: only the known start warnings; sidecar `/health` ok (`mock: false`),
`/opt/orbit-agent/src` = `main`. New routes with no session (`routes.sh`; before the switch 404 `route_not_found`):
`GET …/push-secret` and `POST …/push-secret/rotate` 401 `authentication_required`; `PATCH …/external` 401 before and
after; `/`, `/settings/agentic` 200. `vm-health`: nginx FAIL = 60 "Connection refused" lines of the switch window
(17:43-17:44), 0 5xx; OOM WARN = 5 known `gvisor_sentry` kills; docker WARN = `orbit-mailpit`; git-owner WARN (72 files
in `.git` from root git runs) fixed with chown to exedev. Not done: a signed-in check on production and a real push to
an outside URL (the Muse switch). Scripts and logs: `/root/ops/external-agents-push/`.

Rollback to `5b0d980` (undo the migration first: lost are Push URLs, push secrets and push tries; inputs stay for
`wait_for_messages`; the old binary refuses the new schema):

```sh
sudo bash /root/ops/external-agents-push/rollback.sh
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-5b0d980.sqlite;
#   sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/external-agents-push/rollback-schema.sql;
#   install -m 755 /usr/local/bin/orbit-5b0d980 /usr/local/bin/orbit; /opt/orbit-agent.before-faba3a4 back;
#   start orbit, orbit-agent; vm-health.conf.before-faba3a4 back
# Way 2, only for a data problem (work after 17:43 UTC is lost), Orbit stopped: /usr/local/bin/orbit-5b0d980 backup verify +
#   backup restore 01a1f4e8-0e28-7452-b376-64cfd158061f (as user orbit), then the binary and sidecar lines above
```

### November 19, 2026 upgrade: report messages and block people, agent @handles from their names (1 migration)

`main` from `ebc3aaa8` to `5b0d9803`: `--no-ff` merge of `upstream-mobile-1119` at `60497db3` (6 commits, rebased on
`ebc3aaa8`: `712c2598` report messages and block people (upstream port; web and iPhone), `9eb92f76` iPhone terms of
service and privacy links (the iPhone app only; they ship with the next iPhone build, no EAS build now), `0093742e`
tests, `6e44fc5d` lessons, `ba3f1e9b` agent @handles, `60497db3` what's new and aboutOrbit). Migration
`20261119120000_chat_reports_and_blocks`: new tables `chat_message_reports`, `user_blocks`; `notifications` rebuilt for
the kind `chat_reported` and the column `chat_report_id` (every old row kept). New routes: `POST …/chat/messages/{id}/report`,
`GET …/chat/reports`, `DELETE …/chat/reports/{id}/message`, `GET/PUT/DELETE /api/v1/chat/blocks[/{user_id}]`; pages
Settings → Reports (`chat.manage`) and Account → Blocked people.

Agent @handles: an agent bot user's email was `agent-<user id>@orbit.invalid`, so web, iPhone and desktop showed
`agent-<uuid>` as its handle (the part before `@`) and the `.invalid` address in member lists. It is now
`<handle>@agents.orbit.invalid`, the handle from the agent's name (unique in the workspace and across agents, `-2` on a
clash), kept in sync on rename (internal and external agents; `apps/server/src/agent/handle.rs`). A backfill at each
start changes the old emails (idempotent); on production it changed 2: Arthur → `@arthur`, Muse → `@muse`. User ids do
not change, so `<@user_id>` mentions, DMs and MCP are unchanged. Web and iPhone also hide any `*.invalid` address
(`@handle` instead) and turn an old `agent-<uuid>` handle into the name's handle (`packages/api/src/members.ts`); the
iPhone part ships with its next build. The default agent keeps `agent@orbit.invalid` (handle `@agent`).
What's new: report/block and @handles line in the 2026-11-19 entry (the sandbox line merged into the code mode line,
so the entry keeps 4 lines); aboutOrbit: report and block, agent @handles.

Rebase on `ebc3aaa8`: conflicts only in `openapi_contract.rs` (counts 315 paths, 410 operations) and the generated SDK
(made again from the merged `openapi.json`). Checks on the rebased branch: `agent_profiles` 10/10 (with the new handle
test: clash suffix, rename sync, mention by user id after a rename, backfill twice), `external_agents` 8/8 and
`chat_safety` 4/4 on SQLite and Postgres; `openapi_contract` 19/19; `handle::tests` slug unit test; `packages/api`
members helpers 4/4; mobile `tsc` clean, `bun test src` 347 pass, iOS bundle exported (`expo export --platform ios`;
no Metro ran); web `tsc`, build, lint (0 errors); agent prompt tests 12/12, agent `tsc` clean. `cargo clippy -p
orbit-server --lib --tests -D warnings`: 6 errors, all in files on `main` this merge does not touch (jobs.rs,
page_markdown_repair.rs, instance_settings.rs, tasks.rs, workspaces.rs, scheduled/runner.rs; a newer clippy). Browser
check of the built `dist` (test instance in `/tmp`, port 18741, strong password, stopped and deleted after): BEFORE with
the production binary `orbit-cf290c9` (2 agents + 1 external agent show `agent-<uuid>` in the @ list and
`agent-…@orbit.invalid` in Settings → Members; on a phone the handle hides the agent's name), AFTER with the branch
binary on the same data (backfill changed 3: `@donna`, `@research-bot`, `@claude-code`; Members shows `@handle`).
Screenshots `/root/.local/share/com.jean.desktop/pasted-images/agent-names/{before,after}-{mentions,members}-{light,dark}-{desktop,phone}.png`.

Deploy id `20261119T141917Z-3595582`. `orbit:5b0d980` (image
`sha256:17dc020fe26a6200e335835110b2847eaba9c4b77093cee5d8df1933831e653e`, label = the full merge commit; 14:20 to 15:46
UTC); `deploy/smoke.sh` passed. Migration dry run (hot copy, and in the switch on a copy of the stopped database;
`/root/ops/agent-handles/dryrun.sh`): applied 1 then 0, schema 20261119120000 (127 rows), counts, names and old checksums
unchanged, quick_check ok, 0 FK rows; `serve` on the copy under `unshare -n` ran the backfill (0 old emails left, 0
duplicate emails); the old binary refuses the new schema; `rollback-schema.sql` gives the exact old schema and counts,
the old binary then starts (0 applied), and the new binary migrates again to the same schema.

Switch (`switch.sh`): stopped both services 15:47:59 UTC; snapshot `01a1f47e-4bc6-75cb-a467-64ab87c5fd1c` with
`/usr/local/bin/orbit-cf290c9`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-5b0d980.sqlite` (sha256 `a8ea4dbc1cfd5f23…`); sidecar data
`/var/backups/orbit-agent/orbit-agent-before-5b0d980.tgz`; sidecar code copied (old `/opt/orbit-agent.before-5b0d980`;
`package.json` and the lock file unchanged). `orbit` and `orbit-agent` ready 15:48:44 (45 s down). `vm-health.conf` (old
copy `.before-5b0d980`): `PROD_TAG=5b0d980`, `ROLLBACK_TAG=cf290c9`, `ROLLBACK_BACKUP=01a1f47e-4bc6-75cb-a467-64ab87c5fd1c`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready` (200); `/orbit-build.json` revision `5b0d9803…`; schema 20261119120000
(127 rows), quick_check ok; journal: `agent bot users got an @handle from their name changed=2`, then only the known
start lines; sidecar `/health` ok (`mock: false`), `/opt/orbit-agent/src` = `main`. New routes with no session
(`routes.sh`; before the switch 404 `route_not_found`): 401 `authentication_required`, the report POST 400
`invalid_request` (body checked first), never 200; `/settings/reports`, `/profile/blocked` 200. `verify-spa.ts` (not
signed in, socat TLS hop) passed. `vm-health`: nginx FAIL = 90 "Connection refused" lines of the switch window, 0 5xx;
OOM WARN = the 9 known `gvisor_sentry` kills; docker WARN = `orbit-mailpit`. Not done: a signed-in check on production
(needs a temporary session for a person, its own yes). Scripts and logs: `/root/ops/agent-handles/`.

Rollback to `cf290c9` (undo the migration first: lost are reports, blocks and their inbox notices; agent @handle emails
stay, the old binary ignores them; the old binary refuses the new schema):

```sh
sudo bash /root/ops/agent-handles/rollback.sh
# = stop orbit-agent orbit; .backup to /var/backups/orbit/pre-migration/orbit-before-rollback-to-cf290c9.sqlite;
#   sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/agent-handles/rollback-schema.sql;
#   install -m 755 /usr/local/bin/orbit-cf290c9 /usr/local/bin/orbit; /opt/orbit-agent.before-5b0d980 back;
#   start orbit, orbit-agent; vm-health.conf.before-5b0d980 back
# Way 2, only for a data problem (work after 15:47 UTC is lost), Orbit stopped: /usr/local/bin/orbit-cf290c9 backup verify +
#   backup restore 01a1f47e-4bc6-75cb-a467-64ab87c5fd1c (as user orbit), then the binary and sidecar lines above
```

### November 19, 2026 upgrade: code mode for every agent (sidecar only, no migration)

`main` from `1d896df1` to `d443958c`: `--no-ff` merge of `agent-codemode-2tools` at `776b5076` (7 commits, rebased on
`1d896df1`). Every agent (Donna and custom agents) is offered only `MODEL_TOOLS`: `find_tools` (finds a tool among the
agent's Orbit and integration tools by words, or by a read-only script over the catalog), `codemode`, `plan_job` and
`run_job` (direct: a job runs up to 60 min, a script 5 min), and `view_image`, `ask_teammate`, `load_skill`,
`read_skill_file` when the run has them. Every other tool, `sandbox_shell` included, is called from a `codemode` script.
A script call that asks for approval (or a waiting egress card) ends the script and the run; later calls are refused
while the run waits. Each script call shows a progress label in the agent's message. It changes only `apps/agent`,
`evals/donna-codemode` and docs: Orbit's binary (`orbit:cf290c9`), its database, nginx and the env files did not change;
no image was built. What's new: "code mode" line added to the 2026-11-19 entry (8 entries kept); aboutOrbit: the "How
agents work (code mode)" line names the direct tools.

Rebase on `1d896df1`: conflicts with the agent sandbox merge in `agent.ts` (import; `tools:` keeps main's sandbox line,
`modelTools` is `MODEL_REGISTRATIONS` for non-script runs), `tools.ts` (header kept as on main; `toolRegistrations` and
the extension list keep `SANDBOX_TOOLS` and add `FIND_TOOLS`), `profiles.test.ts` (imports; `find_tools` in the
`always` list) and `whats-new.md` (both lines kept). `find-tools.ts`, `codemode.ts` and `find-tools.test.ts` are
byte-equal to the tested branch.

Checks on the rebased branch (tree equal to the merge): agent `tsc` clean; agent tests 128 pass, 0 fail, 38 skipped
(27 agent-sandbox broker and 11 media-sandbox tests that need a live socket); `evals/donna-codemode/security.test.ts`
10/10. Browser check (built `apps/web/dist` embedded in the production binary `orbit-cf290c9`, test instance
`/root/orbit-test-codemode`, mock model, sidecar from the rebased worktree; `scripts/e2e-deploy.mjs`): a script with 4
reads shows its 4 progress labels; `plan_job` shows one approval card for 2 Drive trash calls; after **yes** the job
ran 2/2 and both files are in the trash; a script whose write asks for approval stops there (`Q3 budget.csv` not
trashed, 0 "Must not exist" tasks). Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/codemode/0{1..4}-*-2-result.png`.

Deploy id `20261119T113701Z-3530459`. Before: production `cf290c9`, schema 20261119094300 (126 rows), sidecar code equal
to `main` `1d896df1`. DB backup (online `.backup`, Orbit kept running since its binary does not change):
`/var/backups/orbit/pre-migration/orbit-before-d443958.sqlite` (quick_check ok, schema 126 rows, sha256 `96ac2d08…`).
Migration dry run (installed binary on a copy, under `unshare -n`): applied 0, schema, counts and checksums unchanged,
quick_check ok, 0 FK rows. Switch: `package.json`, `package-lock.json`, `tsconfig.json` unchanged, so the installed
`node_modules` stays; stopped `orbit-agent` 11:37:39 UTC, data `/var/backups/orbit-agent/orbit-agent-before-d443958.tgz`,
old code `/opt/orbit-agent.before-d443958`, started 11:37:41, healthy 11:37:42 (3 s down; Orbit stayed up).

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready` (200); sidecar `/health` `mock: false`, `/opt/orbit-agent/src` =
`d443958c`; schema 20261119094300 (126 rows); journal since the switch: only the known start lines; 0 nginx error lines
since the switch. `vm-health`: WARN oom (9 `gvisor_sentry` kills of the 2026-11-18 spike), WARN nginx (45 lines from the
11:02 switch), WARN docker (`orbit-codemode-s3` of the test instance, `orbit-mailpit`), WARN git-owner (root-owned
`.git` files of the rebase, given back to exedev). `vm-health.conf` unchanged (`PROD_TAG=cf290c9`,
`ROLLBACK_TAG=d7f0473`: the binary did not change). Not tested: a real-model run on production (needs a signed-in
person and their ChatGPT account). Scripts and logs: `/root/ops/codemode/`.

Rollback to cf290c9's sidecar code (Orbit, binary and DB stay):

```sh
sudo systemctl stop orbit-agent
sudo mv /opt/orbit-agent /opt/orbit-agent.d443958 && sudo mv /opt/orbit-agent.before-d443958 /opt/orbit-agent
sudo systemctl start orbit-agent && curl -fsS http://127.0.0.1:8790/health
# (the same as /root/ops/codemode/rollback.sh; only for a data problem also restore
#  /var/backups/orbit-agent/orbit-agent-before-d443958.tgz into /var/lib)
```

### November 19, 2026 upgrade: agent sandbox phases 1-9, installed OFF (2 migrations)

`main` from `164cb65e` to `cf290c99`: `--no-ff` merge of `agent-sandbox-design` at `31145f79` (18 commits: design,
gVisor spike, host-guard scripts, broker v2 with one sandbox per chat thread, Orbit data and routes for sandbox calls and
egress, egress proxy with per-call passwords, the `sandbox_shell` tool and egress card, the Internet access page, budgets,
notices, kill path and lost-call job, phase 9 security fixes). New routes `GET/PUT …/agents/{id}/sandbox`,
`POST/DELETE …/agents/{id}/egress-rules`, `GET …/agents/egress-requests`, `POST …/agents/egress-requests/{id}` and the
internal `…/agent/sandbox/calls`, `…/calls/{id}/end`, `…/egress/check`, `…/egress/done`, `…/runs/{id}/usage`,
`…/sandbox/stops/{id}/done`. Migrations (additive): `20261119094200_agent_sandbox`, `20261119094300_agent_sandbox_budgets`
(9 new tables, 6 indexes, column `agent_sessions.sandbox_call_id`). What's new: "Agent sandbox (built, off)" line in the
2026-11-19 entry.

**OFF for every agent.** No env change, no host change: `/etc/orbit/orbit.env` has no `ORBIT_AGENT_SANDBOX*` key and the
sidecar has no `AGENT_SANDBOX_BROKER_SOCKET` (`switch.sh` refuses to run otherwise). The phase 2 host guards
(`deploy/host-guards/`) were already live since 2026-11-16; this deploy did not change them. Every sandbox route answers 404 `sandbox_off`. 0 sandbox rows; no agent has `sandbox_shell` ticked.
The Arthur pilot needs its own yes.

Checks before the switch: server suites of the branch pass (`tests.log`, `tests2.log` in `/root/ops/agent-sandbox/`);
`offcheck.sh` on a migrated copy of the production DB in production mode under `unshare -n`: signed-in owner GET/PUT
sandbox, POST egress rule, GET egress-requests and the sidecar's `sandbox/calls` all 404 `sandbox_off`, inputs poll
`agent_sandbox=false`, 0 rows written. `orbit:cf290c9` (image
`sha256:b553dab223fa0efe0401b11377c9498515f86a649f00022f7a149a1d266c2252`); `deploy/smoke.sh` passed. Migration dry run
(hot copy, and in the switch on a copy of the stopped database): applied 2 then 0, schema 20261119094300 (126 rows),
counts, names and old checksums unchanged, quick_check ok, 0 FK rows; the old binary refuses the new schema;
`rollback-schema.sql` gives the exact old schema and counts, the old binary then starts (0 applied), and the new binary
migrates again.

Deploy id `20261119T110233Z-3521569`. Switch: stopped both services at 11:02:37 UTC; snapshot
`01a1f379-075e-75ba-9027-4df4436a75e5` (`/var/backups/orbit/downloads/01a1f379-…`) with `/usr/local/bin/orbit-d7f0473`,
verified, `backup-rehearsal.sh` passed; plain copy `/var/backups/orbit/pre-migration/orbit-before-cf290c9.sqlite`; sidecar
data `/var/backups/orbit-agent/orbit-agent-before-cf290c9.tgz`; sidecar code copied (old `/opt/orbit-agent.before-cf290c9`).
`orbit` and `orbit-agent` ready 11:02:57 (20 s down). `vm-health.conf` (old copy `.before-cf290c9`): `PROD_TAG=cf290c9`,
`ROLLBACK_TAG=d7f0473`, `ROLLBACK_BACKUP=01a1f379-075e-75ba-9027-4df4436a75e5`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready` (200); `/orbit-build.json` revision `cf290c99…`; schema 20261119094300
(126 rows), quick_check ok; sidecar `/health` ok, `/opt/orbit-agent/src` = `main`; `/`, `/login`, `/tasks`, `/chat`,
`/settings/agentic/agents`, `…/agents/<id>/internet` 200. New routes with no session (`routes.sh`; before the switch 404
`route_not_found`): 404 `sandbox_off`, 422 (body checked first) or 401, never 200; `sandbox/calls` with the sidecar
secret 422 (refused before any write). Journal since the switch: only the known start lines (orbit "allowed origin
without a port" ×2, agent node SQLite ExperimentalWarning). `vm-health`: nginx WARN only from the switch (45 "Connection
refused" lines, 0 other, 0 5xx); OOM WARN = 9 `gvisor_sentry` kills from the 2026-11-18 sandbox spike, none since;
docker WARN = other sessions' containers; git-owner WARN = root-owned `.git` files, given back to exedev. Signed-in check
as David Dusi (1 temporary session, logged out and revoked; socat TLS hop; every API write aborted, 0 writes;
`ui-check.ts`), light and dark, 1440 px and 390 px phone: Settings → Agentic → Agents shows Arthur with no sandbox badge
and no Internet access button; Arthur's Edit dialog lists `sandbox_shell` unticked, and ticking it (local only, not
saved) shows no sandbox fields; `/settings/agentic/agents/<Arthur>/internet` says "Agent sandboxes are off on this
server."; GET sandbox 404 `sandbox_off`; no console errors. After: 0 sandbox settings, rules and calls; 0 agents with
`sandbox_shell`. Screenshots `/root/.local/share/com.jean.desktop/pasted-images/agent-sandbox/{agents,agent-edit-sandbox-tool,internet-access-off}-{desktop,phone}-{light,dark}.png`
(the `01-…`–`06-…` files there are from the test copies, not production). Changelog not posted (text
`/root/ops/agent-sandbox/changelog.md`). Scripts and logs: `/root/ops/agent-sandbox/`.

Open (each with its own yes): the Arthur pilot (sandbox key, broker socket, ticking `sandbox_shell`; Part A done in the
8e437f7 upgrade above).

Rollback to `d7f0473` (undo both migrations first: lost are only custom agents' model-token counts, since sandboxes were
OFF; the old binary refuses the new schema):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 "file:/var/lib/orbit/orbit.sqlite?mode=ro" ".backup '/var/backups/orbit/pre-migration/orbit-before-rollback-to-d7f0473.sqlite'"
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/agent-sandbox/rollback-schema.sql   # DROP 9 tables + the column, delete the 2 version rows
sudo install -m 755 /usr/local/bin/orbit-d7f0473 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-cf290c9 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/agent-sandbox/rollback.sh)
# Way 2, only for a data problem (work after 11:02 UTC is lost), Orbit stopped: /usr/local/bin/orbit-d7f0473 backup verify +
#   backup restore 01a1f379-075e-75ba-9027-4df4436a75e5 (as user orbit), then the binary and sidecar lines above
```

After this rollback, copy `/root/ops/vm-health.conf.before-cf290c9` back to `/root/ops/vm-health.conf`.

### November 19, 2026 upgrade: helpdesk phase 1, support email as tickets in Tasks (1 migration)

`main` from `384aa68f` to `d7f0473d`: `--no-ff` merge of `helpdesk-mvp` at `64c33ad5` (`4a0bb5d6` remove the mock Mail
page and its seed; `46c943c3` feat: support email as tickets in Tasks: owners and admins connect a mailbox to a project
(Project settings → Support email), each inbound email becomes or joins a ticket task, Reply to customer sends by the
mailbox's SMTP (job `support.send`) and moves the ticket to Pending, Internal note stays a comment; `64c33ad5` Microsoft 365
mailboxes, Test connection, original requester on forwards). New routes `GET/POST/PUT/DELETE …/projects/{id}/support-mailbox`,
`POST …/support-mailbox/rotate`, `POST …/support-mailbox/test`, `GET …/tasks/{id}/support`, `POST …/tasks/{id}/support/replies`,
`POST …/support/messages/{id}/retry`, and the inbound hook `POST /api/v1/hooks/support/{mailbox_id}/{secret}` (raw MIME,
up to the upload body limit, rate-limited per mailbox, no Origin check). OpenAPI contract changed (310 paths, 404
operations): `openapi.json` and the SDK regenerated from the merged server (`orbit openapi`), equal to the branch's files.
Migration: the branch's `20261118180413_support_desk` (SQLite and Postgres) was older than production's 20261118180902, so
the merge renamed it to `20261119075838_support_desk` (nothing named the old file except `.ai/FEATURES.md`, updated). It
is additive: new tables `support_mailboxes`, `support_contacts`, `support_tickets`, `support_messages`, 6 indexes. Merge
with no conflicts; what's new: the branch's line moved from 2026-11-18 to the 2026-11-19 entry, with "This team's support
mailbox is not connected yet." (8 entries kept); aboutOrbit came from the branch ("Support email (helpdesk) is built into
Tasks"). No env change: `orbit config check` passed with the current `/etc/orbit/orbit.env` (SMTP passwords use the
existing `ORBIT_APP_KEY_FILE`; inbound URLs use `ORBIT_PUBLIC_HOOKS_URL`). No mailbox added, no DNS/MX/gateway change.

Checks on the merge: server `--test support_api` 12 pass and `--test openapi_contract` 19 pass (SQLite; `target` removed
after); web `tsc -b`, `packages/api` and agent `tsc` clean; web `productNavigation.test.ts`, `tasks/api/models.test.ts`,
`supportEmail.test.ts` 24 pass. Not run: the `orbit-platform` unit tests of the hook body limit and rate limit.

Deploy id `20261119T075830Z-3411958`. `orbit:d7f0473` (image
`sha256:41b53b92825c50cf5274c71507ccad0fd4ce7661d57a569b5a15459aae4e1960`; release compile 35m54s, after a wait for the
`orbit-build` lock of two other worktrees); `deploy/smoke.sh` and `orbit config check` passed. Migration dry run (hot copy,
and in the switch on a copy of the stopped database): applied 1 then 0, schema 20261119075838 (124 rows), counts, names and
old checksums unchanged, 4 new tables, 6 indexes, 0 support rows, quick_check ok, 0 FK rows; the old binary refuses the new
schema; `rollback-schema.sql` gives the exact old schema and counts, the old binary then starts (0 applied), and the new
binary migrates again.

Switch: stopped both services at 09:33:47 UTC; snapshot `01a1f327-b1e3-70d5-ab72-a543be00661b`
(`/var/backups/orbit/downloads/01a1f327-…`) with `/usr/local/bin/orbit-b2b7e80`, verified, `backup-rehearsal.sh` passed;
plain copy `/var/backups/orbit/pre-migration/orbit-before-d7f0473.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-d7f0473.tgz`; sidecar code copied (old `/opt/orbit-agent.before-d7f0473`).
`orbit` and `orbit-agent` ready 09:34:04 (17 s down). `vm-health.conf` (old copy `.before-d7f0473`): `PROD_TAG=d7f0473`,
`ROLLBACK_TAG=b2b7e80`, `ROLLBACK_BACKUP=01a1f327-b1e3-70d5-ab72-a543be00661b`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready` (200); `/orbit-build.json` revision `d7f0473d…`; schema 20261119075838
(124 rows); sidecar `/health` ok, `/opt/orbit-agent/src` = `main`; `/`, `/login`, `/tasks`, `/chat`,
`/settings/agentic/agents` 200. New routes with no session (`routes.sh`): 401 (before the switch 404); `POST`/`PUT
support-mailbox` and `POST …/support/replies` with an empty body 400 (body checked before the session), with a valid body
401. Inbound hook (before the switch 403 `origin_forbidden`): unknown mailbox with a fake secret 404
`support_mailbox_not_found` (also with `Host: orbit-hooks…`), malformed id 404, no secret 404 `route_not_found`, `GET` 405;
nothing accepted. Journal since the switch: only the 2 known start lines (orbit "allowed origin without a port", agent
node SQLite ExperimentalWarning, the same at the 07:51 start). `vm-health`: nginx WARN only from the switch (40 "Connection
refused" lines, 0 other, 0 5xx); OOM WARN = `gvisor_sentry` kills before the deploy; docker WARN = other sessions'
containers; git-owner WARN = 33 `.git/worktrees/*` files of other worktrees (2026-11-18); the deploy's root-owned files in
the checkout were given back to exedev. Signed-in check as David Dusi (1 temporary session, logged out and revoked; socat TLS
hop; every API write blocked, 0 writes; `ui-check.ts`): Wellrox → General → Project settings → Support email shows the
empty "Connect mailbox" form (GET support-mailbox 200), light and dark, 1440 px and 390 px phone; no console errors; no
mailbox created (0 rows). There is no "Support" project on production; none was created. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/helpdesk/support-settings-{desktop,phone}-{light,dark}.png`.
Changelog not posted (text `/root/ops/helpdesk/changelog.md`). Scripts and logs: `/root/ops/helpdesk/`.

Open (Ops, with its own yes): connect the real support mailbox (Project settings → Support email), let
`POST /api/v1/hooks/support/` through the hooks gateway (`/etc/orbit-hooks-gateway/nginx.conf`), and the DNS/MX or
Cloudflare Email Worker change (`docs/support.md`, `docs/support/cloudflare-email-worker.js`).

Rollback to `b2b7e80` (undo the migration first: lost are support mailboxes, customer contacts, the ticket links and the
emails of tickets, and pending reply sends; ticket tasks, comments and attachments stay as plain tasks; the old binary
refuses the new schema):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 "file:/var/lib/orbit/orbit.sqlite?mode=ro" ".backup '/var/backups/orbit/pre-migration/orbit-before-rollback-to-b2b7e80.sqlite'"
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/helpdesk/rollback-schema.sql   # DELETE support.send jobs, DROP 4 tables, delete the version row
sudo install -m 755 /usr/local/bin/orbit-b2b7e80 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-d7f0473 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/helpdesk/rollback.sh)
# Way 2, only for a data problem (work after 09:33 UTC is lost), Orbit stopped: /usr/local/bin/orbit-b2b7e80 backup verify +
#   backup restore 01a1f327-b1e3-70d5-ab72-a543be00661b (as user orbit), then the binary and sidecar lines above
```

After this rollback, copy `/root/ops/vm-health.conf.before-d7f0473` back to `/root/ops/vm-health.conf`.

### November 19, 2026 upgrade: external agents, phase 1 (1 migration)

`main` from `acfe6819` to `b2b7e800`: `--no-ff` merge of `external-agents` at `88f70a31` (`1fdfab1b` feat: external
agents, phase 1 (pull + identity): owners and admins create an agent that an outside client (Claude Code, Codex, a
server) runs through Orbit's MCP as the agent's bot user, by OAuth "Connect as" on the consent page or an `orb_agent_…`
token; its card limits channels, projects and scopes; new routes `POST …/agents/external`, `PATCH …/agents/{id}/external`,
`POST …/agents/{id}/tokens`, `DELETE …/agents/{id}/tokens/{id}`, `DELETE …/agents/{id}/connections/{id}`; `88f70a31` fix:
doc reads keep to the card, refusal text follows Allow DMs). Migration `20261118180902_external_agents` (additive:
`agent_profiles.kind/scopes/allow_dms/last_seen_at`, `oauth_grants.agent_profile_id/approved_by` + index,
`agent_inputs.delivered_at/delivery_attempts`, new tables `agent_profile_projects`, `agent_tokens`). Merge conflict only
in what's new: the branch's line moved to a new 2026-11-19 entry (the deploy date), 2026-11-11 dropped (8 kept);
aboutOrbit (the branch's "External agents" line) merged clean. No env change; no OpenAPI contract change.

Checks on the merge: web `tsc -b`, `packages/api` and agent `tsc` clean; `OAuthConsentPage.test.tsx` 8 pass; agent
`prompt.test.ts` + `profiles.test.ts` 10 pass; server `--test external_agents` (SQLite) 8 pass (`target` removed after).

Deploy id `20261119T065833Z-3377327`. `orbit:b2b7e80` (image
`sha256:f9689e1ce8cb5c0153d712c1d6bcece4e53a2b65957dff77dc5a5091451842e6`, ~41 min); `deploy/smoke.sh` and `orbit config
check` passed. Migration dry run (hot copy, and in the switch on a copy of the stopped database): applied 1 then 0, schema
20261118180902 (123 rows), counts, names and old checksums unchanged, 2 new tables, 8/8 new columns, the 1 existing
profile `internal` with `allow_dms` 1, quick_check ok, 0 FK rows; the old binary refuses the new schema;
`rollback-schema.sql` gives the exact old schema and counts, the old binary then starts (0 applied), and the new binary
migrates again.

Switch: stopped both services at 07:51:09 UTC; snapshot `01a1f2c9-bc3f-76f6-8bda-055039ca7df7`
(`/var/backups/orbit/downloads/01a1f2c9-…`) with `/usr/local/bin/orbit-1b62c91`, verified, `backup-rehearsal.sh` passed;
plain copy `/var/backups/orbit/pre-migration/orbit-before-b2b7e80.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-b2b7e80.tgz`; sidecar code copied (old `/opt/orbit-agent.before-b2b7e80`).
`orbit` and `orbit-agent` ready 07:51:31 (22 s down). `vm-health.conf` (old copy `.before-b2b7e80`): `PROD_TAG=b2b7e80`,
`ROLLBACK_TAG=1b62c91`, `ROLLBACK_BACKUP=01a1f2c9-bc3f-76f6-8bda-055039ca7df7`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`; `/orbit-build.json` revision `b2b7e800…`; schema 20261118180902 (123
rows); sidecar `/health` ok, `/opt/orbit-agent/src` = `main`; `/`, `/login`, `/settings/agentic/agents`, `/tasks`, `/chat`
200. New routes with no session (`routes.sh`): 401 (before the switch 404/405); `POST …/tokens` with an empty body 400
`invalid_request` (body checked before the session; a valid body gives 401); MCP with a fake `orb_agent_` token 401.
Journal since the switch: no warnings, no errors. `vm-health`: nginx WARN only from the switch (49 "Connection refused"
at 07:51, 0 other lines, 0 5xx); OOM WARN = `gvisor_sentry` kills before the deploy; docker WARN = other sessions'
containers. Signed-in check as David Dusi (2 temporary sessions, both logged out and revoked; socat TLS hop; every API
write blocked, 0 writes; `ui-check.ts`): Wellrox Settings → Agentic → Agents loads (GET agents 200), New agent offers
"Agent run by Orbit" and "External agent (Claude Code, Codex, a server)", the "New external agent" dialog opens (Name,
warning, Channels, Allow direct messages, Projects, Permissions); nothing created; no console errors. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/external-agents/{agents-page,agents-new-menu,external-agent-dialog}-{light,dark}.png`.
Changelog not posted (text `/root/ops/external-agents/changelog.md`). Scripts and logs: `/root/ops/external-agents/`.

Rollback to `1b62c91` (undo the migration first: lost are external agents' kind, scopes, projects and DM setting,
agent tokens, the "as agent" link of OAuth grants and the pull-delivery counters; an external agent then stays as a
plain agent profile; the old binary refuses the new schema):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 "file:/var/lib/orbit/orbit.sqlite?mode=ro" ".backup '/var/backups/orbit/pre-migration/orbit-before-rollback-to-1b62c91.sqlite'"
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/external-agents/rollback-schema.sql   # DROP 8 columns, 2 tables, 2 indexes, delete the version row
sudo install -m 755 /usr/local/bin/orbit-1b62c91 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-b2b7e80 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/external-agents/rollback.sh)
# Way 2, only for a data problem (work after 07:51 UTC is lost), Orbit stopped: /usr/local/bin/orbit-1b62c91 backup verify +
#   backup restore 01a1f2c9-bc3f-76f6-8bda-055039ca7df7 (as user orbit), then the binary and sidecar lines above
```

After this rollback, copy `/root/ops/vm-health.conf.before-b2b7e80` back to `/root/ops/vm-health.conf`.

### November 18, 2026 upgrade: Enter sends on touch laptops, rules rows stack on phones (no migration)

`main` from `c0b8f0e5` to `1b62c91d`: `--no-ff` merges `9d85734f` of `enter-sends-touch-laptop` at `edd7a857` (chat:
a Windows touch laptop reports a coarse primary pointer, so the composer took it for a phone and Enter made a new line;
a new touch-only check, `(hover: none) and (pointer: coarse)` with no `(any-pointer: fine)`, now decides Enter and
autofocus in the composer, the message editor and the focus return; regression test `environment.test.ts`) and
`85fe9cd3` of `owner-names-mobile` at `457a2040` (Project settings → Rules rows stack below `sm`; `ProjectRulesCard.tsx`
only). No merge conflict. `1b62c91d`: sidecar what's new 2026-11-18 (both fixes added to the navigation line; the entry
keeps 4 lines) and aboutOrbit (Enter / Shift+Enter in the message box, also on a touch laptop; rules rows on a phone).
No migration, no env change, no server code change.

Checks on the merged `main`: web `tsc -b` clean; web lint (oxlint) exit 0, 0 errors (50 old warnings, none in the
touched files); `environment.test.ts` 3 pass; agent `tsc` clean, `prompt.test.ts` 5 pass.

Deploy id `20261118T193153Z-3148058`. `orbit:1b62c91` (image
`sha256:f569e5e5112b5a159ce4fb3d8c507fb9dbe9009bf909d993a54b1bedc30d60a9`; waited ~27 min for the `orbit-build` lock
behind other worktrees, compile ~45 min); `deploy/smoke.sh` and `orbit config check` passed. Migration dry run on a hot
copy: applied 0, counts, names and checksums unchanged, quick_check ok, 0 FK rows.

Switch: stopped both services at 20:50:52 UTC; snapshot `01a1f06d-3be8-70c3-b867-f1261e023ad0` with
`/usr/local/bin/orbit-4fa8e8f`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-1b62c91.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-1b62c91.tgz`; sidecar code copied (old `/opt/orbit-agent.before-1b62c91`).
`orbit` and `orbit-agent` ready 20:51:12 (20 s down). `vm-health.conf` (old copy `.before-1b62c91`):
`PROD_TAG=1b62c91`, `ROLLBACK_TAG=4fa8e8f`, `ROLLBACK_BACKUP=01a1f06d-3be8-70c3-b867-f1261e023ad0`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`; `/orbit-build.json` revision `1b62c91d…`; `/`, `/login`, `/tasks`,
`/docs`, `/chat`, `/drive` 200, API without a session 401; `/opt/orbit-agent/src` = `main`; journal since the switch: no
warnings. `vm-health`: nginx FAIL only from the switch window (67 "Connection refused" lines at 20:50-20:51, 0 other
lines, 0 5xx); OOM WARN = `gvisor_sentry` kills of other work before the deploy; docker WARN = other sessions' containers.

Signed-in check of the served bundle as David Dusi (temporary sessions, logged out, revoked; socat TLS hop; every API
write blocked, so a "sent" message is a caught and aborted `POST …/messages`; `ui-check.ts`), all pass: the loaded
`shared~DrivePage~ChatPage~AskDonnaPanel-qp7pfXx5.js` has the touch-only check; in David's DM with Donna, desktop and
touch laptop (matchMedia emulation: coarse primary + fine pointer): Shift+Enter a new line, Enter sends (1 caught POST,
box empty); touch only: Enter a new line, no POST. Slate → Project settings → Rules (5 rows): at 390 px light and dark the
label part takes the row (318 of 350 px), at 1280 px it shares the row (507 of 720 px); no console errors. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/web-deploy-enter-rules/prod-rules-{light-390,dark-390,light-1280}.png`
(with the branch screenshots). Changelog posted to #orbit-updates as David (temporary session, logged out; message
`01a1f071-f6db-73f6-b8b9-1ebfd072648f`; text `/root/ops/enter-rules/changelog.md`). Scripts and logs:
`/root/ops/enter-rules/`.

Rollback to `4fa8e8f` (same schema, so only the binary and sidecar code; `/root/ops/enter-rules/rollback.sh`):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-4fa8e8f /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-1b62c91 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

After this rollback, copy `/root/ops/vm-health.conf.before-1b62c91` back to `/root/ops/vm-health.conf`.

### November 18, 2026 upgrade: one coherent navigation on the web (no migration)

`main` from `3de09ea3` to `4fa8e8f2`: `--no-ff` merge `b57cd48d` of `nav-sidebar-ux` at `f384b5d1` (web only: the
Account settings → Appearance → Layout choice (Classic / New UI) and the classic code path with `ProjectRail` are gone,
the old `orbit:layout` key is deleted; one saved, resizable width (220-480 px, `orbit:page_list_width`) for the open
sidebar on every page; the Tasks sidebar has All tasks (no second "All projects" row), favourite views under Views,
Back on top and Trash at the bottom; nav colours from sidebar tokens, so custom themes colour the whole app; visible
keyboard focus on sidebar links). No merge conflict. `4fa8e8f2`: sidecar what's new 2026-11-18 line (the entry keeps 4
lines: the imports and large-files lines are one now) and an aboutOrbit line on the one navigation; the prompt test's
sidebar sentinel "All projects" became "All tasks" (the merge alone made `prompt.test.ts` fail). No migration, no env
change, no server code change.

Checks on the merged `main`: web `tsc -b` clean; web `bun test` of `src/app/shell`, `lib/theme`, `features/profile`,
`features/settings`, `features/docs/components` and the touched task tests: 204 pass; `src/features/tasks` +
chat sidebar: 404 pass, 2 fail: "bulk toolbar rejects more than 100 selected tasks" (known 80 s timeout, also fails on
`main`) and "bulk due date picker schedules the selected tasks for this week" in the same `TaskList.test.tsx` (passes
alone; the file is unchanged by the merge, so it follows the timeout). Agent `prompt.test.ts` 5 pass, agent `tsc` clean.

Deploy id `20261118T142720Z-2978289`. `orbit:4fa8e8f` (image
`sha256:c34227a3e4ad35963a9877f9be854a0617f5a743518845547fcf83b2e38a742b`, compile 38 min); `deploy/smoke.sh` and
`orbit config check` passed.

Switch: stopped both services at 15:10:05 UTC; snapshot `01a1ef35-3baf-75e3-a16b-a362f3ebf0c8` with
`/usr/local/bin/orbit-42b5fc3`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-4fa8e8f.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-4fa8e8f.tgz`; sidecar code copied (old `/opt/orbit-agent.before-4fa8e8f`).
`orbit` and `orbit-agent` ready 15:10:19 (14 s down). `vm-health.conf` (old copy `.before-4fa8e8f`):
`PROD_TAG=4fa8e8f`, `ROLLBACK_TAG=42b5fc3`, `ROLLBACK_BACKUP=01a1ef35-3baf-75e3-a16b-a362f3ebf0c8`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`; `/orbit-build.json` revision `4fa8e8f2…`; `/`, `/login`, `/tasks`,
`/docs`, `/chat`, `/drive`, `/profile/appearance`, `/settings/general` 200, API without a session 401;
`/opt/orbit-agent/src` = `main`; journal since the switch: no warnings. `vm-health`: nginx FAIL only from the two switch
windows of this hour (80 "Connection refused" lines at 14:23-14:24 and 15:10, 0 5xx); docker WARN = other sessions'
containers.

Signed-in check of the served bundle as David Dusi (temporary session, logged out, revoked; socat TLS hop; every API
write blocked: only chat read markers and page visits were tried), `ui-check.ts`, light and dark at 1440 and 1200 px,
all pass: no `data-new-ui`, an old `orbit:layout=classic` is deleted; sidebar 260 px on `/`, `/tasks`, `/docs`, `/chat`,
`/drive`, `/settings/general`; ArrowRight ×2 → 292 px, kept after a reload on `/docs`; drag +60 → 352, drag stops at
480, double click → 260; Tab gives "All tasks" a solid 1 px outline; Tasks sidebar has All tasks, Views, My tasks,
Projects, Trash and no "All projects"; Appearance has Color theme and no Layout / Classic / New UI; no console errors.
Screenshots `/root/.local/share/com.jean.desktop/pasted-images/nav-sidebar-ux/prod-{light,dark}-{1440,1200}{,-appearance}.png`.
Changelog posted to #orbit-updates as David (temporary session, logged out; message
`01a1ef39-9310-73a3-8dca-a32d89fca329`; text `/root/ops/nav-sidebar/changelog.md`). Scripts and logs:
`/root/ops/nav-sidebar/`.

Rollback to `42b5fc3` (same schema, so only the binary and sidecar code; `/root/ops/nav-sidebar/rollback.sh`):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-42b5fc3 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-4fa8e8f /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

After this rollback, copy `/root/ops/vm-health.conf.before-4fa8e8f` back to `/root/ops/vm-health.conf`.

### November 18, 2026 iPhone build 21: a tapped push opens its conversation at the new message (TestFlight internal; no server change)

`main` from `084374b5` to `52b95085`: `--no-ff` merge of `iphone-push-open-chat` at `f80fc831` (`8ca99c9e`: a tapped
push opens a conversation you can write in; `f80fc831`: the conversation or thread opens at its newest message on a new
screen and loads again, so the new message shows also after a cold start). No merge conflict, no server or URL change.
`aboutOrbit()` already says how to get iPhone notifications; this is a fix of what a tap does, so no prompt change.
Merged only after the 8b614cc server deploy was verified.

Checks on the merged `main`: mobile `tsc --noEmit` clean, `bun test src/data/keyboard.test.ts` 4 pass (`push.ts` has no
test file). No native change since build 20 (`app.json`, `package.json`, `eas.json`, `bun.lock` unchanged), so
`eas build --non-interactive --no-wait` from the main checkout.

EAS build `111dec9c-5ea3-4be6-9588-6297757195a5`, build number 21 (version 1.0.0, commit `52b95085`, ~6 min).
Submission `79681107-dcf6-4dca-bd69-5c255061427d` with the App Manager ASC key (~1 min in the submission queue;
eas.json changed only for the run and restored; the temporary `AuthKey.p8` deleted). ASC build
`5f9020bc-2a63-47a9-870f-81c5d9bcf249`: `VALID` ~3 min after the submission, internal state `IN_BETA_TESTING`, external
`READY_FOR_BETA_SUBMISSION` (not submitted, not in the external group). Scripts and logs: `/root/ops/iphone-build21/`.

### November 18, 2026 upgrade: removing a member lifts the suspension their workspace set (no migration)

`main` from `08922f84` to `42b5fc3f` (fast-forward, deployed; branch `remove-clears-suspend`): removing a member
(`remove_member_unchecked`) also clears `suspended_at` and `suspended_workspace_id` when that workspace set the
suspension (a suspension by an instance admin or another workspace stays); the `membership.removed` audit row gets
`suspension_lifted`. Tests in `apps/server/tests/member_suspension.rs`. Sidecar: what's new 2026-11-18 line and one
aboutOrbit sentence. No migration, no env change, no UI change.

Deploy id `20261118T134447Z-2963930`. `orbit:42b5fc3` (image
`sha256:4572b7faedb218e73d21d61c632b88e94cdda9f182d679114418739d1f77d254`, ~38 min); `deploy/smoke.sh` and
`orbit config check` passed.

Switch: stopped both services at 14:23:54 UTC; snapshot `01a1ef0a-f33c-7065-a18f-8b3daffcf5f9` with
`/usr/local/bin/orbit-6122f46`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-42b5fc3.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-42b5fc3.tgz`; sidecar code copied (old `/opt/orbit-agent.before-42b5fc3`).
`orbit` and `orbit-agent` ready 14:24:07 (13 s down). `vm-health.conf` (old copy `.before-42b5fc3`):
`PROD_TAG=42b5fc3`, `ROLLBACK_TAG=6122f46`, `ROLLBACK_BACKUP=01a1ef0a-f33c-7065-a18f-8b3daffcf5f9`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`; `/orbit-build.json` revision `42b5fc3f…`; `/opt/orbit-agent/src` =
`main`; journal since the switch: no errors (only the 2 rmcp origin WARN lines that every start prints). `vm-health`:
nginx WARN only from the switch window (connection refused 14:23-14:24, 0 5xx); OOM WARN = 7 kills on Nov 17; docker
WARN = other sessions' containers. No signed-in browser check (server-only change). Changelog posted to
#orbit-updates as David (temporary session, logged out; message `01a1ef0b-c27f-763d-b898-1e66d926fdf3`; text
`/root/ops/remove-suspend/changelog.md`). Scripts and logs: `/root/ops/remove-suspend/`.

Rollback to `6122f46` (same schema, so only the binary and sidecar code; `/root/ops/remove-suspend/rollback.sh`):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-6122f46 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-42b5fc3 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

After this rollback, copy `/root/ops/vm-health.conf.before-42b5fc3` back to `/root/ops/vm-health.conf`.

### November 18, 2026 upgrade: suspend a member, label rule unassign on GitHub, GitHub issue link (2 migrations)

`main` from `077e8de8` to `6122f461` (deployed): fast-forward to `adba522d` (`member-suspend`: owners and admins suspend
and resume a member, `POST`/`DELETE /api/v1/workspaces/{id}/members/{membership_id}/suspension`, migration
`20261118104258_workspace_member_suspension` (`users.suspended_workspace_id`, a nullable column only)), then merge
`6122f461` of `label-unassign-fix` (`e136b320` a label removed on GitHub unassigns the person its rule added, migration
`20261118090108_task_rule_assignees` (new table, backfill from the `task.assigned_by_rule` audit rows); `e55ba4e9` a
synced task shows "GitHub issue #N"). Merge conflict only in what's new: the 2026-11-18 entry keeps 4 lines (suspend
line; the label unassign fix, the issue link and the dark mic fix share one GitHub line); `aboutOrbit()` keeps both
branches' texts. `d1500146` (sidecar only, after the image): what's new + one aboutOrbit sentence for the issue link.
Mobile parts ship with iPhone build 22, not now.
Checks on the merge: agent `tsc` + `npm test` 111 pass / 0 fail / 11 skipped; web build ok, web tests 18 pass; mobile
`tsc` ok, `bun test src` 346 pass; server on SQLite AND Postgres: `member_suspension` 2, `label_rules_api` 13,
`tasks_api` 100, `workspaces_api` 30, `openapi_contract` 19 pass (`target` removed after).

Deploy id `20261118T120822Z-2915420`. `orbit:6122f46` (image
`sha256:15b7a64ddb4be4eb5914ff9489e358f042bb45d262928a55ee5e79d7f2369ae2`, ~38 min, deps cached); `deploy/smoke.sh` and
`orbit config check` passed. Migration dry run of BOTH migrations (fresh hot copy, and in the switch on a copy of the
stopped database): applied 2 then 0, schema 20261118104258 (122 rows), counts, names and old checksums unchanged,
`task_rule_assignees` 37 rows backfilled (37 rule audit rows), `suspended_workspace_id` present (0 non-null),
quick-check ok, 0 foreign-key rows; the old binary refuses the new schema; `rollback-schema.sql` gives the exact old
schema and counts, the old binary then starts (0 applied), and the new binary migrates again. Built-bundle check before
the switch (`pre/run.sh`: seeded instance in a network namespace, release binary's embedded app): `/`, `/tasks`, `/docs`,
`/chat`, `/settings/members` render with no errors; Manage → Suspend member on member@example.com: badge, its login 401
(right password), Resume member: badge gone, login 200 (`pre/shots/`).

Switch: stopped both services at 13:07:55 UTC; snapshot `01a1eec5-63a3-7059-a96c-c912d3263f00` with
`/usr/local/bin/orbit-8b614cc`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-6122f46.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-6122f46.tgz`; sidecar code copied (old `/opt/orbit-agent.before-6122f46`);
no env change. `orbit` ready 13:08:15, `orbit-agent` 13:08:16 (20 s down). `vm-health.conf` (old copy
`.before-6122f46`): `PROD_TAG=6122f46`, `ROLLBACK_TAG=8b614cc`, `ROLLBACK_BACKUP=01a1eec5-63a3-7059-a96c-c912d3263f00`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`; `/orbit-build.json` revision `6122f461…`; schema 20261118104258 (122
rows); sidecar `/health` ok, `/opt/orbit-agent/src` = `main`. `ORBIT_VERIFY_SPA=1 verify-production.sh` passed (signed
in and out, session logged out). Signed-in browser check (`ui-check.ts`, David Dusi, writes blocked, logged out 204):
Wellrox `/`, `/tasks`, `/docs`, `/chat`, `/settings/members` render; a member's Manage menu shows Suspend member (not
clicked); Slate task SLATE-9 shows "GitHub issue #33" → `https://github.com/easy2manage/crm-etm/issues/33`. Its only 2
console errors are the 2 writes the script blocked itself (page visit, chat read). `vm-health`: nginx WARN only from
the switch window (connection refused 13:08, 0 5xx); OOM WARN = 7 `gvisor_sentry` kills Nov 17, before this deploy;
docker WARN = other sessions' containers; git-owner fixed after.

After: Apple state checked first (ASC API): newest build 21, beta review `APPROVED` (build 20 too, 14-19 never
submitted), App Store version 1.0 `PREPARE_FOR_SUBMISSION`: nothing waits for Apple review. So
`apple-review@easytomanage.com` (member of Orbit Demo only) was suspended by David (Orbit Demo owner) in Settings →
Members → Manage → Suspend member (`suspend-apple.ts`; only that POST allowed): 204, Suspended badge, audit
`membership.suspended` 13:10:38 UTC, `suspended_workspace_id` = Orbit Demo, its 3 live sessions revoked (0 left). Login
answers `invalid_credentials` for a suspended account even with the right password (pre-switch check); the reviewer's
password is not stored here, so no login was tried on production. Changelog posted to #orbit-updates as David
(temporary session, logged out; message `01a1eec7-fdfb-71ad-b3b9-75f1ed8d62e5`; text
`/root/ops/suspend-labels/changelog.md`). Test instances :18475 (`/root/orbit-test/member-suspend`) and :18471
(`/tmp/lu-e2e`) stopped and removed. Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/suspend-labels-deploy/`.
Scripts and logs: `/root/ops/suspend-labels/`.

Rollback to `8b614cc` (undo both migrations first: lost are which workspace suspended an account (the suspension
stays) and which assignees a rule added; the old binary refuses the new schema):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 "file:/var/lib/orbit/orbit.sqlite?mode=ro" ".backup '/var/backups/orbit/pre-migration/orbit-before-rollback-to-8b614cc.sqlite'"
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/suspend-labels/rollback-schema.sql   # DROP column + table, delete the 2 version rows
sudo install -m 755 /usr/local/bin/orbit-8b614cc /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-6122f46 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/suspend-labels/rollback.sh)
# Way 2, only for a data problem (work after 13:07 UTC is lost), Orbit stopped: /usr/local/bin/orbit-8b614cc backup verify +
#   backup restore 01a1eec5-63a3-7059-a96c-c912d3263f00 (as user orbit), then the binary and sidecar lines above
```

After this rollback, set `PROD_TAG=8b614cc`, `ROLLBACK_TAG=b7c3122`,
`ROLLBACK_BACKUP=01a1ee03-14bc-776e-b995-9b93566df092` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-6122f46`).

### November 18, 2026 upgrade: one approval per agent job, whole large file read, dark-theme mic hover fix (1 migration)

`main` from `ec747414` to `8b614cc4` (deployed): `921f237f` (fix: in the dark theme the listening mic of the Ask bar and
the composer turned gray under the pointer, found in the b7c3122 check; `data-[status=listening]:dark:hover:bg-destructive/90`
now wins over the ghost button's `dark:hover:bg-muted/50`; CSS only, no test), merge `8b614cc4` of `agent-batch-approval`
(`c0e68a73` one approval per job: `plan_job`/`run_job`, new routes `POST /api/v1/workspaces/{id}/agent-tools/jobs`,
`…/jobs/{job_id}/start`, `…/jobs/{job_id}/finish`, migration `20261117133309_agent_jobs` (new table + index only),
`Details` card component; `5f9550ea` job prompt; `277aee32` whole large file read in one script call). `aboutOrbit()`
already had both features (Jobs and Large files lines, the "What you can do" list). `b28ae38d` (sidecar only, after the
image): what's new moved the two lines to a `## 2026-11-18` entry with the mic fix, oldest entry (2026-11-10) dropped
(8 kept). No env key, no new sidecar package. As the user asked, NO real-model `plan_job`/token check was run.
Checks: agent `tsc` clean, `npm test` 111 pass / 0 fail / 11 skipped, `prompt.test.ts` 5 pass (after `b28ae38d`); web
`tsc -b` + build ok; mobile `tsc` ok; server `--lib agent::` 60 pass, `agent_drive` 8, `agent_integrations` 25,
`openapi_contract` 19 pass. Chromium on the built CSS: before the fix, dark hover `oklab(0.269 0 0 / 0.5)` (gray); after,
dark and light hover red.

Deploy id `20261118T085421Z-2833304`. `orbit:8b614cc` (image
`sha256:2cfbd3d1a05409b46c11c3013354b4f4db6316674200988bf3aa111c1ff87d22`, ~40 min, deps cached); `deploy/smoke.sh` and
`orbit config check` passed. Migration dry run (hot copy, and in the switch on a copy of the stopped database): applied
1 then 0, schema 20261117133309 (120 rows), counts, names and old checksums unchanged, `agent_jobs` + index present (0
rows), quick-check ok, 0 foreign-key rows; the old binary refuses the new schema; `rollback-schema.sql` gives the exact old
schema and counts, the old binary then starts (0 applied), and the new binary migrates again. Built-bundle check before
the switch (`pre/run.sh`: seeded instance in a network namespace, `GET /api/v1/agent` **stubbed**, fake microphone and
**fake recognizer**): Ask bar mic idle → listening → idle, hovered stop button red in the dark AND light theme; chat mic;
Home, Tasks, Docs, Chat, Settings → Agentic with no errors. New routes before the switch: 404.

Switch: stopped both services at 09:35:41 UTC; snapshot `01a1ee03-14bc-776e-b995-9b93566df092` with
`/usr/local/bin/orbit-b7c3122`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-8b614cc.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-8b614cc.tgz`; sidecar code copied (old `/opt/orbit-agent.before-8b614cc`);
no env change. `orbit` and `orbit-agent` ready 09:36:06 (25 s down). `vm-health.conf` (old copy `.before-8b614cc`):
`PROD_TAG=8b614cc`, `ROLLBACK_TAG=b7c3122`, `ROLLBACK_BACKUP=01a1ee03-14bc-776e-b995-9b93566df092`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`; `/orbit-build.json` revision `8b614cc4…`; schema 20261117133309 (120
rows); sidecar `/health` ok (sandbox true), `/opt/orbit-agent/src` = `main`; APNs on; `/`, `/chat`, `/tasks`, `/docs`,
`/settings/agentic` 200, `/api/v1/agent` 401 without a session; the 3 job routes 401 with a wrong secret and a valid body
(422 with an empty body, as the existing `agent-tools/call`), an unknown `agent-tools` path 404. Signed-in browser check
on production (`ui-check.ts`, temporary sessions for David Dusi, writes blocked, each logged out: 204, rows revoked;
real agent status: on, online, ChatGPT connected): Ask bar mic listening and hovered: red in the dark
(`oklab(0.704 0.177 0.072 / 0.9)`) and the light theme; Home, Chat, Tasks, Docs and Settings → Agentic render. Job
approval card: David's DM with Donna with ONE **stubbed** message added to the real messages GET (the question and
Details card as Orbit's `question()`/`details()` and the sidecar's `askForApproval` make them; nothing written): the
question, field mapping, left out, samples and a closed Details that opens on the scope and script. Its only console
error is the 404 of `GET …/messages/<stubbed id>/actions` (the message does not exist on the server): expected. The first
two runs failed on the stub itself (`route.fetch()` skips Chromium's resolver rule; a ui block needs `block_id`).
Screenshots in `/root/.local/share/com.jean.desktop/pasted-images/batch-approval-deploy/`
(`prod-ask-bar-mic-listening-hover-dark.png`, `prod-job-approval-card*.png`). `vm-health`: nginx FAIL only from the switch
window (50 connection-refused lines 09:35-09:36, 0 5xx); OOM WARN = 7 `gvisor_sentry` kills Nov 17 14:28-14:36, before
this deploy; docker WARN = other sessions' containers; git-owner fixed after. Changelog posted to #orbit-updates as David
Dusi (temporary session, logged out: 204; message `01a1ee08-358d-70b2-8fe9-cc12360b92c5`; text
`/root/ops/batch-approval/changelog.md`). Scripts and logs: `/root/ops/batch-approval/`.

Rollback to `b7c3122` (undo the migration first: only the agent jobs are lost; the old binary refuses the new schema):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 "file:/var/lib/orbit/orbit.sqlite?mode=ro" ".backup '/var/backups/orbit/pre-migration/orbit-before-rollback-to-b7c3122.sqlite'"
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/batch-approval/rollback-schema.sql   # DROP agent_jobs + index, delete the 20261117133309 row
sudo install -m 755 /usr/local/bin/orbit-b7c3122 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-8b614cc /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/batch-approval/rollback.sh)
# Way 2, only for a data problem (work after 09:35 UTC is lost), Orbit stopped: /usr/local/bin/orbit-b7c3122 backup verify +
#   backup restore 01a1ee03-14bc-776e-b995-9b93566df092 (as user orbit), then the binary and sidecar lines above
```

After this rollback, set `PROD_TAG=b7c3122`, `ROLLBACK_TAG=c21ec38`,
`ROLLBACK_BACKUP=01a1ea44-329a-724e-a09e-a20d48520a49` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-8b614cc`).

### November 17, 2026 upgrade: the mic in the Ask bar, recording states, desktop 0.1.7-0.1.10 web parts (no migration)

`main` from `c21ec383` to `b7c3122c` (deployed; 38 commits, all on `origin/main` `bf30e05c` except `b7c3122c`). Server-side
the change is the embedded web app and the sidecar's `prompt.ts`/`whats-new.md`; no Rust server code, no migration, no
env key, no new route. Web: `03d57172` (0.1.7: the recognizer's `message` in the toast), `74777d3a` (0.1.8: account
menu → Desktop app with the tray items, Notifications page text in the app), `25e535d7` (0.1.9 text), `835fc734`
(0.1.10: the mic in the small Ask bar; while it listens the mic is red with a stop square, a red timer, a level meter in
the Orbit app and the placeholder "Listening… click the mic to stop"; "Transcribing…" after stop). The iPhone commits
(`776dbdcf` … `77f1310e`) and `scripts/seed-review-demo.ts` do not change the server. `fc4a2428` and `2fdcc97d` were already
live (in `c21ec383`). `b7c3122c` (this deploy): `aboutOrbit()` says the recording states show in every browser (they were
only in the Windows-app text), names the mic of the small Ask box, and drops "this menu item shows after the server's
next web update"; what's new 2026-11-17: the voice input line names the Ask box mic, the red timer, desktop 0.1.10 and the
account menu. Checks: agent `tsc` clean, `prompt.test.ts` 5 pass (Node 24).

Deploy id `20261117T152846Z-2658848`. `orbit:b7c3122` (image
`sha256:b6101d5053c834fc9cd5bba78e2d8309ee14d3a81e58f165c6465848062aa254`, ~35 min); `deploy/smoke.sh` and
`orbit config check` passed. No-migration check (hot copy, and in the switch on a copy of the stopped database): 0
applied, schema 20261115105242 (119 rows), counts, names and checksums unchanged, quick-check ok, 0 foreign-key rows.
Built-bundle check before the switch (`pre/run.sh`: seeded dev instance in a network namespace, port 18932; `GET
/api/v1/agent` **stubbed** to "agent on, ChatGPT connected", because the seed has no agent; Chromium with a fake
microphone and a **fake speech recognizer** that types "Hello Donna"): the Ask bar shows one mic (idle), a click gives the
stop button, "Listening 0:01" with the level meter and the words in the box, a second click goes back to idle; the chat
mic renders; Home, Tasks, Docs, Chat and Settings → Agentic with no page or console errors. Headless Chromium without the
microphone permission shows the mic crossed out ("Microphone access is off"): expected.

Switch: stopped both services at 16:08:20 UTC; snapshot `01a1ea44-329a-724e-a09e-a20d48520a49` with
`/usr/local/bin/orbit-c21ec38`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-b7c3122.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-b7c3122.tgz`; sidecar code copied (old `/opt/orbit-agent.before-b7c3122`);
no env change. `orbit` and `orbit-agent` ready 16:08:44 (24 s down). `vm-health.conf` (old copy `.before-b7c3122`):
`PROD_TAG=b7c3122`, `ROLLBACK_TAG=c21ec38`, `ROLLBACK_BACKUP=01a1ea44-329a-724e-a09e-a20d48520a49`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`; `/orbit-build.json` revision `b7c3122c…`; sidecar `/health` ok
(sandbox true), `/opt/orbit-agent/src` = `main`; APNs on; `/`, `/chat`, `/tasks`, `/docs`, `/settings/agentic` 200,
`/api/v1/agent` 401 without a session. Signed-in browser check on production (`ui-check.ts`, temporary session for
David Dusi, writes blocked, logged out after: 204, row revoked; real agent status: on, online, ChatGPT connected; the
same fake microphone and recognizer, nothing sent): the Ask bar mic idle, listening ("Listening 0:01", level meter,
"Hello Donna" in the box) and back to idle; chat mic; the MCP card; Home, Chat, Tasks, Docs and Settings → Agentic with
no page or console errors. Screenshots in
`/root/.local/share/com.jean.desktop/pasted-images/server-deploy-20261117/` (`prod-ask-bar-mic-*.png`). Found: in the dark
theme the listening mic's red fill turns gray while the pointer is on it (`dark:hover:bg-muted/50` of the ghost button
wins over `data-[status=listening]:hover:bg-destructive/90`); red again when the pointer moves away; not fixed here.
`vm-health`: nginx FAIL only from the switch window (76 connection-refused lines at 16:08, 0 5xx); OOM WARN = 7
`gvisor_sentry` kills 14:28-14:36 UTC, before this deploy; docker WARN = other sessions' containers; git-owner fixed
after (only files newer than this deploy). Desktop downloads not touched. Changelog posted to #orbit-updates as David
Dusi (temporary session, logged out: 204; message `01a1ea47-5efb-76bb-9e95-5533a3433a1e`; text `/root/ops/ask-mic/changelog.md`).
Scripts and logs: `/root/ops/ask-mic/`.

Rollback to `c21ec38` (no schema change, no env change, so no data is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo rm -rf /opt/orbit-agent/src && sudo cp -a /opt/orbit-agent.before-b7c3122/src /opt/orbit-agent/src
sudo install -m 755 /usr/local/bin/orbit-c21ec38 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/ask-mic/rollback.sh)
# Way 2, only for a data problem (work after 16:08 UTC is lost), Orbit stopped: /usr/local/bin/orbit-c21ec38 backup verify +
#   backup restore 01a1ea44-329a-724e-a09e-a20d48520a49 (as user orbit), then the lines above
```

After this rollback, set `PROD_TAG=c21ec38`, `ROLLBACK_TAG=1bfcece`,
`ROLLBACK_BACKUP=01a1e95a-531b-70bf-9d43-5b9e46902c26` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-b7c3122`).

### November 17, 2026 iPhone build 20: iPhone full audit and the Agentic tabs (TestFlight internal; no server change)

`main` from `fbc88d7a` to `cc4080c5`: `--no-ff` merges of `iphone-agentic-tabs` at `6d13977a` (`fbf0d9ff`: the
build 19 fix, Agentic tabs hide only on a known "off") and `iphone-full-audit` at `4ccf55e6` (`cc4080c5`). No merge
conflict. The audit (`.ai/iphone-audit.md`) adds: task title and description editing, Project and Repeat on a task,
comment Reply/Edit/Delete; Docs comment Resolve/Reopen/Delete thread and Edit/Delete comment, Drive file blocks in
pages; Switch workspace in Settings, New project in the project menu, project label rules; Account → Security lists and
removes passkeys; chat profile cards, channel Integrations (incoming webhooks) and link preview cards; saved views,
Home layout, apps, agent pages and stickers update live. `aboutOrbit()` already has all of it (`51751b5a`); the
Agentic fix matches its "same pages and roles as on the web".

Checks on the merged `main`: mobile `tsc --noEmit` clean, `bun test src` 343 pass (55 files), agent `tsc --noEmit`
clean. No new native module; `eas build --non-interactive --no-wait` from the main checkout.

EAS build `f92fb858-74a2-4a73-8e08-f7b0c4366535`, build number 20 (version 1.0.0, commit `cc4080c5`, ~7 min).
Submission `96941aab-c7bb-4889-a43c-7973bd05501e` with the App Manager ASC key (~35 min in the submission queue;
eas.json changed only for the run and restored; the temporary `AuthKey.p8` deleted). ASC build
`4d4bc895-2d2c-4d99-8492-38ba51744740`: `VALID`, internal state `IN_BETA_TESTING`, external
`READY_FOR_BETA_SUBMISSION` (not submitted). Scripts and logs: `/root/ops/iphone-build20/`.

### November 17, 2026 iPhone build 19: Settings → Agentic shows the web's tabs (TestFlight internal; no server change)

Branch `iphone-agentic-tabs` at `abef777e` (on `main` `fbc88d7a`; not merged, not pushed by the build session). Only
`apps/mobile` changes: the Agentic tabs (Workspace, Agents, Routines, Skills) hide only when `/api/v1/agent` says
`enabled: false`; before, a slow or failed answer left only "You" with no message, and build 17's Account → Agentic
always forced "You". Skills shows for every role (members get the note, as on the web); Retry on the agent status and
on memories; Connected apps say "All projects". Production was checked read-only: the agent is set up, the app gateway
proxies `/api/v1/agent` (401 without a session), the sidecar answers.

Checks: mobile `tsc --noEmit` clean, `bun test src` 336 pass (54 files), the iOS bundle builds on Metro; Expo web at
390x844 on an isolated test instance with the agent on: all five tabs, and with `/api/v1/agent` failing the tabs stay
and Retry loads the card. No new native module, but a full native build as for 18: `eas build --non-interactive
--no-wait` from the worktree.

EAS build `87141e30-3857-4a90-96a2-ad659c51388b`, build number 19 (version 1.0.0, commit `abef777e`, ~5 min).
Submission `3b394d37-7ce5-490f-9500-125cb014910c` with the App Manager ASC key (~30 min in the submission queue;
eas.json changed only for the run and restored; the temporary `AuthKey.p8` deleted). ASC build
`6fe8a715-74d4-441e-8baa-915981b12615`: `VALID`, internal state `IN_BETA_TESTING`, external
`READY_FOR_BETA_SUBMISSION` (not submitted). Scripts and logs: `/root/ops/iphone-build19/`.

### November 17, 2026 iPhone build 18: one Settings page, one Search screen (TestFlight internal; no server change)

`main` from `c56fe1a3` to `a27c6a88`: `--no-ff` merges of `iphone-settings-b18` at `776dbdcf` (`1faa6adf`: one
Settings page with Workspace, Account and Admin; one Agentic page with a copyable MCP address via `expo-clipboard`) and
`iphone-ux` at `409b873c` (`a27c6a88`: one Search screen, a Tasks view menu, one project settings page; Docs and Drive
tidy-up), no conflicts; not pushed by the build session. Only `apps/mobile`, `bun.lock` and `.ai/UI_CONVENTIONS.md`
change. No server code, no migration, no env key, no server deploy.

Checks on the merge (main checkout): `bun install` (adds `expo-clipboard@58.0.4`), mobile `tsc --noEmit` clean,
`bun test src` 336 pass (54 files). `expo-clipboard` is a new native module (no capability), so a full native build:
`eas build --non-interactive --no-wait` (no pty driver), no OTA update.

EAS build `bdb72cf7-5afc-4a1d-986c-8dc57831aba2`, build number 18 (version 1.0.0, commit `a27c6a88`, ~6 min). The
remote build counter gave 18: the branches "build 18" and "build 19" ship together in this one build. Submission
`6979a699-3e0c-413e-a415-23ad8ad338e1` with the App Manager ASC key (~16 min in the submission queue; eas.json changed
only for the run and restored; the temporary `AuthKey.p8` deleted). ASC build `1c22dda6-be01-4684-912a-2b323f722640`:
`VALID` ~2 min after the upload, internal state `IN_BETA_TESTING` (group "Team (Expo)", internal, all builds),
external `READY_FOR_BETA_SUBMISSION` (not submitted). Scripts and logs: `/root/ops/iphone-b19/`.

### November 17, 2026 upgrade: Settings → Agentic MCP address and the web mic fix (no migration)

`main` from `22ff461e` to `c21ec383` (deployed): `12a64e09` (merge of `origin/main` `fc4a2428`: desktop 0.1.6 and the web
mic fix: after `not-allowed` the dictation checks the microphone with `getUserMedia`, retries once, and the toast names
the cause, the error text and the app version), `5e5241dc` (`--no-ff` merge of `agentic-mcp-address` at `2fdcc97d`; no
conflicts: `GET /api/v1/oauth/grants` returns `mcp_url` (`<ORBIT_PUBLIC_MCP_URL>/mcp` or null), and Settings → Agentic
(web and iPhone) shows that address, the Codex and Claude Code commands and a link to `docs/connect-your-agent.md`),
`c21ec383` (what's new 2026-11-17: the MCP server card line, moved from the 2026-11-16 entry, and a voice input line).
`aboutOrbit()` already had both changes. After the switch, `origin/main` got `03d57172` (desktop 0.1.7; web: the
recognizer's `message` in the toast; `aboutOrbit()` text): merged into `main` as `3e595aff` before the push, **not
deployed** (production and the sidecar run `c21ec38`).

Checks on `c21ec383`: `packages/api` tsc and `mcp.test.ts` (4 pass), web `tsc` and `voiceInput.test.ts` (16 pass), mobile
`tsc --noEmit` clean, agent `tsc` and `prompt.test.ts` on Node 24 (5 pass), `cargo test -p orbit-server --test oauth_api`
(17 pass; lean target dir removed after). After the `03d57172` merge: web `tsc -b`, `voiceInput.test.ts` (17 pass),
`prompt.test.ts` (5 pass). Logs: `/root/ops/agentic-mcp/`.

Deploy id `20261117T105105Z-2460901`. `orbit:c21ec38` (image
`sha256:ce8197d59b52b44e51d93e2fcbe1621f04de8426143c4bf65d79871340c37e35`, ~40 min); `deploy/smoke.sh` and
`orbit config check` passed. No-migration check (hot copy, and in the switch on a copy of the stopped database): 0
applied, schema 20261115105242 (119 rows), counts, names and checksums unchanged, quick-check ok, 0 foreign-key rows.
Built-bundle check before the switch (`pre/run.sh`: seeded dev instance in a network namespace with
`ORBIT_PUBLIC_MCP_URL=https://orbit-hooks.easytomanage.com`): `mcp_url` and the card show
`https://orbit-hooks.easytomanage.com/mcp`, the Codex command and the guide link; the chat mic button renders (crossed
out: headless Chromium has no microphone); no page or console errors.

Switch: stopped both services at 11:52:53 UTC; snapshot `01a1e95a-531b-70bf-9d43-5b9e46902c26` with
`/usr/local/bin/orbit-1bfcece`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-c21ec38.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-c21ec38.tgz`; sidecar code copied (old `/opt/orbit-agent.before-c21ec38`);
no env change. `orbit` and `orbit-agent` ready 11:53:06 (13 s down). `vm-health.conf` (old copy `.before-c21ec38`):
`PROD_TAG=c21ec38`, `ROLLBACK_TAG=1bfcece`, `ROLLBACK_BACKUP=01a1e95a-531b-70bf-9d43-5b9e46902c26`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`; `/orbit-build.json` revision `c21ec383…`; sidecar `/health` ok; APNs on.
Signed-in browser check on production (`ui-check.ts`, temporary session for David Dusi, writes blocked, logged out after:
204, row revoked): Home, Chat, Tasks, Docs and Settings → Agentic render with no page or console errors; the MCP server
card shows `https://orbit-hooks.easytomanage.com/mcp` with the Codex and Claude Code commands and the guide link; the chat
mic button renders. Screenshot
`/root/.local/share/com.jean.desktop/pasted-images/connect-your-agent/agentic-mcp-card-prod.png`. `vm-health` OK except
nginx (connection-refused lines of the switch at 11:53; 0 5xx) and git-owner (fixed after). Desktop 0.1.6 downloads not
touched.

Rollback to `1bfcece` (no schema change, no env change, so no data is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo rm -rf /opt/orbit-agent/src && sudo cp -a /opt/orbit-agent.before-c21ec38/src /opt/orbit-agent/src
sudo install -m 755 /usr/local/bin/orbit-1bfcece /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/agentic-mcp/rollback.sh)
# Way 2, only for a data problem (work after 11:52 UTC is lost), Orbit stopped: /usr/local/bin/orbit-1bfcece backup verify +
#   backup restore 01a1e95a-531b-70bf-9d43-5b9e46902c26 (as user orbit), then the lines above
```

After this rollback, set `PROD_TAG=1bfcece`, `ROLLBACK_TAG=4ba4e2e`,
`ROLLBACK_BACKUP=01a1e8cf-d020-74cb-91b0-bf8e8443df3c` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-c21ec38`).

### November 17, 2026 iPhone build 17: iPhone parity (TestFlight internal; no server change)

`main` from `40d14b9c` to `e8c0e2e4` (`--no-ff` merge of `iphone-parity-all` at `99ffac06`, no conflicts; not pushed).
The branch joins 4 iPhone branches: live data (chat, threads, unread counts, app icon number, Tasks, Activity, Docs,
Drive update by the `/live` and `/events` sockets; offline banner, optimistic send and task status with rollback) and a
disk cache of queries (`@tanstack/query-async-storage-persister`, `react-query-persist-client`, `expo-network`); chat
parity (@ and # pickers, mentions notify, Forward, share link, task from message, Send later and scheduled messages,
stickers, search with all web filters); tasks/docs/Drive parity (saved views, full filters, List or Board, swipe for
done or trash, task trash; Drive trash, Move to, share links, search and sort; Docs Version history, Lock, Move to,
Duplicate, Export, Notion import); settings parity (every web settings page, create or join a workspace, workspace apps
in the ☰ menu, Suggest a change and Admin → Feedback & fixes). Also `apps/agent/src/prompt.ts` and `whats-new.md`
(the `2026-11-17` entry gets the iPhone app line; it shows to Donna from the next sidecar deploy). No server code, no
migration, no env key; live updates need the socket fix that is live since `1bfcece`.

Checks on the merge (main checkout): `bun install --frozen-lockfile`, mobile `tsc --noEmit` clean, `bun test src` 326
pass (53 files). Native change since build 16 (`a900002e`): only `expo-network` (no capability), so
`eas build --non-interactive --no-wait` (no pty driver).

EAS build `dccbaf17-4b25-4d3c-9da0-fa63d6c5b782`, build number 17 (version 1.0.0, commit `e8c0e2e4`, ~5 min). Submission
`783f4e6c-225d-45e8-84c7-27fa10825ad4` with the App Manager ASC key (eas.json changed only for the run and restored;
the temporary `AuthKey.p8` deleted). ASC build `9a0a45c5-95a2-4e70-9a0b-8519c7ddf1e3`: `VALID` ~2 min after the
upload, internal state `IN_BETA_TESTING` (group "Team (Expo)", internal, all builds), external
`READY_FOR_BETA_SUBMISSION` (not submitted; no beta review, no external testers). Scripts and logs:
`/root/ops/iphone-b17/`.

### November 17, 2026 upgrade: iPhone live sockets from their own host (no migration)

`main` from `f67b0f4c` to `1bfcecec` (fast-forward, pushed): `f00ff330` (`is_native_own_origin` in
`crates/platform/src/http/security.rs`: a request with a bearer secret, no cookie and an Origin equal to its own `Host`
passes the Origin check, so the iPhone app's `/live` and `/events` sockets on `orbit-app.easytomanage.com` are no longer
403), `e959fdc2` (lesson), `1bfcecec` (what's new 2026-11-17: "iPhone: open chats, tasks and lists update live again; no
app update needed."; the 2026-11-09 entry dropped to keep 8). Also first deployed here: `f67b0f4c` (desktop 0.1.5: Windows
voice input; server side only `aboutOrbit()` in `prompt.ts` and docs) and `3f2cc5c3` (docs). `aboutOrbit()` unchanged by
this fix (bug fix, no new feature).

Checks: platform `http::security` 13 pass, `cargo clippy -p orbit-platform --all-targets -D warnings` clean, agent
`prompt.test.ts` on Node 24 (5 pass). Logs: `/root/ops/iphone-live/`.

Deploy id `20261117T083525Z-2399933`. `orbit:1bfcece` (image
`sha256:854480cc702b1a25ab5c9d4fc0c03f9f35a30b3c2b66b95d4436600819841a23`, release compile 36 min); `deploy/smoke.sh` and
`orbit config check` passed. No-migration check (hot copy, and in the switch on a copy of the stopped database): 0
applied, schema 20261115105242 (119 rows), counts, names and checksums unchanged, quick-check ok, 0 foreign-key rows.

Switch: stopped both services at 09:21:35 UTC; snapshot `01a1e8cf-d020-74cb-91b0-bf8e8443df3c` with
`/usr/local/bin/orbit-4ba4e2e`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-1bfcece.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-1bfcece.tgz`; sidecar code copied (old `/opt/orbit-agent.before-1bfcece`);
no env change. `orbit` and `orbit-agent` ready 09:21:52 (17 s down). `vm-health.conf` (old copy `.before-1bfcece`):
`PROD_TAG=1bfcece`, `ROLLBACK_TAG=4ba4e2e`, `ROLLBACK_BACKUP=01a1e8cf-d020-74cb-91b0-bf8e8443df3c`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`; `/orbit-build.json` revision `1bfcecec…`; sidecar `/health` ok.
WebSocket upgrades (`/root/ops/iphone-live/ws-check.sh`, temporary bearer session for David Dusi, logged out after: 204,
then 401), before → after: `/live` and `/events` with bearer + `Origin: https://orbit-app.easytomanage.com` via the public
iPhone host 403 → 101; bearer + no Origin 101 → 101; bearer + foreign Origin 403 → 403; bearer + cookie + own Origin
403 → 403; cookie + foreign Origin on the web host 403 → 403; cookie + web Origin 101 → 101. `vm-health` OK except nginx
(41 connection-refused lines of the switch at 09:21; 0 5xx), the OOM WARN (2 `gvisor_sentry` kills on November 16 at
10:47 and 11:01, before this deploy) and git-owner (fixed after).
Desktop downloads: Desktop run [44047671708](https://github.com/DaveDushi/orbit/actions/runs/44047671708) dispatched
on `f67b0f4c` (test, windows and manifest passed, macos skipped); `deploy/desktop-downloads.sh 44047671708` (09:03 UTC,
under this deploy's lock) put `Orbit-0.1.5-windows-x64-setup.exe` (sha256 `cc421040…`, 3,476,873 bytes),
`Orbit-0.1.5-windows-x64.zip` (`eb885163…`) and `latest.json` (version 0.1.5, Windows only) in
`/srv/orbit-downloads/desktop/` and removed the 0.1.4 files; the three files are byte-equal to the run's artifacts.
Through the local nginx: `latest.json` 200 `application/json`, `no-cache`; installer 200 (PE32 GUI, sha256 of
`latest.json`), zip 200, 0.1.4 installer 404. **Not** verified: the installer and voice input on a real Windows PC.

Rollback to `4ba4e2e` (no schema change, no env change, so no data is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo rm -rf /opt/orbit-agent/src && sudo cp -a /opt/orbit-agent.before-1bfcece/src /opt/orbit-agent/src
sudo install -m 755 /usr/local/bin/orbit-4ba4e2e /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/iphone-live/rollback.sh)
# Way 2, only for a data problem (work after 09:21 UTC is lost), Orbit stopped: /usr/local/bin/orbit-4ba4e2e backup verify +
#   backup restore 01a1e8cf-d020-74cb-91b0-bf8e8443df3c (as user orbit), then the lines above
```

After this rollback, set `PROD_TAG=4ba4e2e`, `ROLLBACK_TAG=d8d3eb4`,
`ROLLBACK_BACKUP=01a1e5b7-933d-76bd-958f-622b84d25183` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-1bfcece`).

### November 16, 2026 upgrade: iPhone push with the agent's answer (no migration)

`main` from `298840ef` to `4ba4e2ef` (local, not pushed): `--no-ff` merge `c674f683` of `iphone-push-latency`
(`201e9669` on `05348027`): the agent's "⏳ Working on it…" post is `silent` (no push), and the answer edit (and a task
run's done line) sends `notify`, so the push comes with the answer. APNs logs `APNs took the iPhone push` / `APNs refused
the iPhone push` with the `apns_id` and `alert`. No conflicts (`agent.ts`, `prompt.ts` auto-merged; `aboutOrbit()` keeps
main's iPhone line plus the new sentence). Then `4ba4e2ef`: what's new 2026-11-16 (the iPhone line of today's entry, as
the entry has 4 lines). A new sidecar on an older server gets 422 on `silent`/`notify`: server and sidecar switch together.

Checks: `agent_api` 22 and `push_devices_api` 7 on SQLite and on Postgres (0 warnings); agent `tsc --noEmit` and
`npm test` on Node 24 (103 pass, 11 skipped), `prompt.test.ts` again after the what's-new line (5 pass). Logs:
`/root/ops/iphone-push/`.

Deploy id `20261116T175933Z-2323610`. `orbit:4ba4e2e` (image
`sha256:35117e47e985986bbadbfb49f7e199074fefde461d12d7ab57c450a5e4f541d9`, release compile 34.5 min);
`deploy/smoke.sh` and `orbit config check` passed. No-migration check (hot copy, and in the switch on a copy of the
stopped database): 0 applied, schema 20261115105242 (119 rows), counts, names and checksums unchanged, quick-check ok, 0
foreign-key rows.

Switch: stopped both services at 18:56:15 UTC; snapshot `01a1e5b7-933d-76bd-958f-622b84d25183` with
`/usr/local/bin/orbit-d8d3eb4`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-4ba4e2e.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-4ba4e2e.tgz`; sidecar code copied (old `/opt/orbit-agent.before-4ba4e2e`);
no env change. `orbit` ready 18:56:31, then `orbit-agent` (16 s down). `vm-health.conf` (old copy `.before-4ba4e2e`):
`PROD_TAG=4ba4e2e`, `ROLLBACK_TAG=d8d3eb4`, `ROLLBACK_BACKUP=01a1e5b7-933d-76bd-958f-622b84d25183`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`, `/health/live` 200; `/orbit-build.json` revision `4ba4e2ef…`. Donna
test (temporary session for David Dusi, logged out after, 204, session revoked): one question in his DM with Donna
(Wellrox) at 18:57:17; the answer "2 + 2 = 4." came as the edit at 18:57:21. Journal: at 18:57:17 only a badge push
(`alert: false`, David's own send), at 18:57:21 `APNs took the iPhone push` (`alert: true`, apns-id
`A6A7F40B-C73C-171D-EDED-6A208A746B8A`) and `push sent` (1 browser, 1 iPhone). Sidecar journal empty (no 422).
`vm-health` OK except nginx (54 connection-refused lines of the switch at 18:56; 0 5xx) and the OOM WARN (2 kills of the
`sandboxspike.slice` test at 10:47 and 11:01, before this deploy).

Rollback to `d8d3eb4` (no schema change, no env change, so no data is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo rm -rf /opt/orbit-agent/src && sudo cp -a /opt/orbit-agent.before-4ba4e2e/src /opt/orbit-agent/src
sudo install -m 755 /usr/local/bin/orbit-d8d3eb4 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/iphone-push/rollback.sh)
# Way 2, only for a data problem (work after 18:56 UTC is lost), Orbit stopped: /usr/local/bin/orbit-d8d3eb4 backup verify +
#   backup restore 01a1e5b7-933d-76bd-958f-622b84d25183 (as user orbit), then the lines above
```

After this rollback, set `PROD_TAG=d8d3eb4`, `ROLLBACK_TAG=3acc586`,
`ROLLBACK_BACKUP=01a1e57a-7e8d-74d2-98b2-9e3de6c53164` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-4ba4e2e`).

### November 16, 2026 upgrade: Donna prompt dedup, rmcp 3.6.0 and the MCP public origin (no migration)

`main` from `05348027` to `d8d3eb41` (local, not pushed): `--no-ff` merges `1604032a` of `donna-prompt-dedup`
(`76ef1767`: the `codemode` prompt section no longer repeats the tools Donna is offered directly, ~2.7k fewer tokens
per request), `e8854ff0` of `rmcp-3-6-evals` (`6e67ded2`: rmcp 3.5.0 → 3.6.0 for RUSTSEC-2026-0461, eval fixes) and
`9b0e93e4` of `mcp-public-origin` (`c66bb238`: optional `ORBIT_PUBLIC_MCP_URL`). Only conflict: `whats-new.md` (the
branch's `## TBD` entry joined today's entry; the webhook and iPhone lines are now one line, so it keeps 4 lines).
rmcp stays 3.6.0 (the MCP branch did not touch `Cargo.toml`/`Cargo.lock`). Then `d8d3eb41`: the donna-prompt eval case
c32 sends `drive_trash` `node_ids` (the list form on `main` since `0caa95a2`; with the old `node_id` it failed 34/35).
`aboutOrbit()` (API tokens line) and what's new (2026-11-16, "Connect your own agent to Orbit") describe the MCP
public origin.

Checks: `cargo check --workspace --all-targets` (0 warnings); `oauth_api` 17, `mcp_api` 19, `agent_api` 21 on SQLite
and on Postgres; `orbit-platform` config tests 6; agent `tsc` and `npm test` (102 pass, 11 skipped); Donna eval
`evals/donna-prompt` 35/35 (28,093 fixed tokens per request, `codemode` section 237). Not run: the Codex CLI OAuth
e2e (done on the branch, 2026-11-16). Logs: `/root/ops/combined-1116/`.

Deploy id `20261116T163334Z-2275347`. `orbit:d8d3eb4` (image
`sha256:1e986ef24d2d59adfd0972c0df4b47f91110934e3c9fe0d99826a2749c335d9a`, ~40 min); `deploy/smoke.sh` and
`orbit config check` passed. No-migration check (hot copy, and in the switch on a copy of the stopped database): 0
applied, schema 20261115105242 (119 rows), counts, names and checksums unchanged, quick-check ok, 0 foreign-key rows.

Switch: stopped both services at 17:49:32 UTC; snapshot `01a1e57a-7e8d-74d2-98b2-9e3de6c53164` with
`/usr/local/bin/orbit-3acc586`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-d8d3eb4.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-d8d3eb4.tgz`; sidecar code copied (old `/opt/orbit-agent.before-d8d3eb4`);
env: `ORBIT_PUBLIC_MCP_URL=https://orbit-hooks.easytomanage.com` added (old file `/etc/orbit/orbit.env.before-d8d3eb4`).
`orbit` ready 17:49:47, then `orbit-agent` (15 s down). `vm-health.conf` (old copy `.before-d8d3eb4`):
`PROD_TAG=d8d3eb4`, `ROLLBACK_TAG=3acc586`, `ROLLBACK_BACKUP=01a1e57a-7e8d-74d2-98b2-9e3de6c53164`.

Verified: `orbit`, `orbit-agent`, nginx, hooks gateway active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`, `/health/live` 200; `/orbit-build.json` revision `d8d3eb41…`;
`orbit config show` lists `ORBIT_PUBLIC_MCP_URL`. Main origin: OAuth metadata issuer `https://orbit.easytomanage.com`,
`POST /mcp` without a token 401 with its `resource_metadata`. MCP origin (to `127.0.0.1:8080` with
`Host: orbit-hooks.easytomanage.com`, as the gateway proposal sends it): issuer and register/token/revoke on
`https://orbit-hooks.easytomanage.com`, authorize on `orbit.easytomanage.com`, protected resource
`https://orbit-hooks.easytomanage.com/mcp`, `POST /mcp` 401 without a token and 401 with a non-OAuth bearer. Through
the hooks gateway today these paths are 404 (Ops has not changed it yet). Journal: only rmcp's "allowed origin
without a port matches any port" WARN at start (once per origin; the old binary wrote it too). `vm-health` OK except
nginx (61 connection-refused lines of the switch at 17:49; 0 5xx).

Rollback to `3acc586` (no schema change, so no data is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo cp -p /etc/orbit/orbit.env.before-d8d3eb4 /etc/orbit/orbit.env
sudo rm -rf /opt/orbit-agent/src && sudo cp -a /opt/orbit-agent.before-d8d3eb4/src /opt/orbit-agent/src
sudo install -m 755 /usr/local/bin/orbit-3acc586 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/combined-1116/rollback.sh)
# Way 2, only for a data problem (work after 17:49 UTC is lost), Orbit stopped: /usr/local/bin/orbit-3acc586 backup verify +
#   backup restore 01a1e57a-7e8d-74d2-98b2-9e3de6c53164 (as user orbit, with the old /etc/orbit/orbit.env), then the lines above
```

After this rollback, set `PROD_TAG=3acc586`, `ROLLBACK_TAG=dc59487`,
`ROLLBACK_BACKUP=01a1e531-d917-75f7-92d7-cf225067a4de` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-d8d3eb4`).

### November 16, 2026 upgrade: desktop 0.1.4 merge, web/server part (no migration)

`main` from `a900002e` to `3acc5868` (pushed): `--no-ff` merge `25146515` of `voice-input-desktop` (`88cd0fc3`, no
conflicts): the "Microphone access is off" toast names the Windows switch in the Windows app, macOS settings in the
Mac app, site settings in a browser; `aboutOrbit()` names the Windows switch and desktop 0.1.4; desktop app 0.1.4
(WebView2 microphone grant for the server's origin). Then `3acc5868`: the app loads a saved `orbit.wellrox.com`
server as `orbit.easytomanage.com` (the 301 since 2026-11-12 made the app's pages "not the server's": no update check,
notifications, badge or mic grant there); the Desktop workflow's default server is `orbit.easytomanage.com` (tag runs
wrote wellrox links into `latest.json`). What's new: the 2026-11-16 voice-input line names the Windows app 0.1.4.

Checks: desktop `cargo check` and `clippy -D warnings` for `x86_64-pc-windows-gnu`, `cargo test --workspace` (all
pass); web `bun test` composer (31), `tsc -b`, oxlint (0 errors); agent `prompt.test.ts` (5). Logs: `/root/ops/desktop-014/`.

Deploy id `20261116T155136Z-2262356`. `orbit:3acc586` (image
`sha256:7a6ae57d47b354ece3c99d6bf82c030999acab8340b7e929d72937c38a19243c`, ~35 min); `deploy/smoke.sh` and
`orbit config check` passed. No-migration check (hot copy, and in the switch on a copy of the stopped database): 0
applied, schema 20261115105242 (119 rows), counts, names and checksums unchanged, quick-check ok, 0 foreign-key rows.

Switch: stopped both services at 16:30:11 UTC; snapshot `01a1e531-d917-75f7-92d7-cf225067a4de` with
`/usr/local/bin/orbit-dc59487`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-3acc586.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-3acc586.tgz`; sidecar code copied (old `/opt/orbit-agent.before-3acc586`);
env unchanged. `orbit` ready 16:30:28, then `orbit-agent` (17 s down). `vm-health.conf` (old copy
`.before-3acc586`): `PROD_TAG=3acc586`, `ROLLBACK_TAG=dc59487`, `ROLLBACK_BACKUP=01a1e531-d917-75f7-92d7-cf225067a4de`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) local and on
`https://orbit-app.easytomanage.com/health/ready`, `/health/live` 200; `/orbit-build.json` revision `3acc5868…`; the new
Windows mic text is in the binary; no orbit warnings in the journal. `vm-health` OK except nginx (connection-refused
lines of the switch at 16:30; 0 5xx), oom (2 older kills) and git-owner (given back to exedev).

Rollback to `dc59487` (no schema change, so no data is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo rm -rf /opt/orbit-agent/src && sudo cp -a /opt/orbit-agent.before-3acc586/src /opt/orbit-agent/src
sudo install -m 755 /usr/local/bin/orbit-dc59487 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/desktop-014/rollback.sh)
# Way 2, only for a data problem (work after 16:30 UTC is lost), Orbit stopped: /usr/local/bin/orbit-dc59487 backup verify +
#   backup restore 01a1e531-d917-75f7-92d7-cf225067a4de (as user orbit, with /etc/orbit/orbit.env), then the lines above
```

After this rollback, set `PROD_TAG=dc59487`, `ROLLBACK_TAG=f974107`,
`ROLLBACK_BACKUP=01a1e48b-ff0e-7656-9d3a-514114f7cf9e` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-3acc586`).

### November 16, 2026 hotfix: push inbox NULL actor panic (no migration)

`main` from `93ea7006` to `dc59487c` (local, not pushed): `--no-ff` merge of `fix-null-actor-panic` (`7f08b421`,
worktree `/root/jean/orbit/fix-null-actor-panic`, based on `c62e383c`), no conflicts with build 16. `push_inbox`
reads `actor_user_id` as `Option` (a GitHub-synced comment has no member actor); new `app::unless_panic` logs a
panicking round and keeps the push inbox, scheduler and routines loops alive (before, a panic stopped the whole
server). No migration, no new env key, `apps/agent` unchanged, no what's-new line (a bug fix).

Checks on the merge (main checkout): `push_api` 6, `push_devices_api` 7 (with the new GitHub-author test), lib `push`
10, lib `app::tests` 5, on SQLite and Postgres: all pass. Scripts and logs: `/root/ops/null-actor-hotfix/`.

Deploy id `20261116T123445Z-2223546`. `orbit:dc59487` (image
`sha256:9f4eeffa525dd4584d447ca8c1e9cf97c11e660e2e64b7f1e798501c5a4e9aa4`, label `dc59487c…`, about 45 min with the
lock wait); `deploy/smoke.sh` and `orbit config check` (production env) passed. No-migration check (release binary on
a hot copy, and in the switch on a copy of the stopped database): 0 applied, schema 20261115105242 (119 rows), counts,
names and checksums unchanged, quick-check ok, 0 foreign-key rows.

Switch: stopped both services at 13:29:02 UTC; snapshot `01a1e48b-ff0e-7656-9d3a-514114f7cf9e` with
`/usr/local/bin/orbit-f974107`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-dc59487.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-dc59487.tgz`; sidecar code unchanged; env unchanged. Binary installed
(`/usr/local/bin/orbit-dc59487` too), `orbit` ready 13:29:13, then `orbit-agent` (11 s down). `vm-health.conf` (old
copy `.before-dc59487`): `PROD_TAG=dc59487`, `ROLLBACK_TAG=f974107`,
`ROLLBACK_BACKUP=01a1e48b-ff0e-7656-9d3a-514114f7cf9e`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200;
`/orbit-build.json` revision `dc59487c…`; `iPhone push (APNs) is on` in the journal; only the known "allowed origin
without a port" WARN; 0 unpushed notifications (the push inbox pass runs). f974107 crashed a 5th time at 12:54:03
(GitHub comment notification `01a1e46b…`, before the switch). `vm-health` OK except nginx (connection-refused lines of
the 12:31 and 12:54 crashes and the switch; 0 5xx), oom (2 older kills of other work) and git-owner (given back to
exedev). **Not** verified on production: a real GitHub-author notification passing the push without a panic (none came
in the 20 min after the switch, up to 13:49 UTC, 0 restarts); the tests cover it on SQLite and Postgres.

Rollback to `f974107` (no schema change, so no data is lost; the sidecar code did not change). It brings the crash
back.

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-f974107 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/null-actor-hotfix/rollback.sh)
# Way 2, only for a data problem (work after 13:29 UTC is lost), Orbit stopped: /usr/local/bin/orbit-f974107 backup verify +
#   backup restore 01a1e48b-ff0e-7656-9d3a-514114f7cf9e (as user orbit, with /etc/orbit/orbit.env), then the lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-dc59487.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-dc59487.sqlite
```

After this rollback, set `PROD_TAG=f974107`, `ROLLBACK_TAG=8cd111f`,
`ROLLBACK_BACKUP=01a1e454-395d-72d4-8158-085a4cb865d6` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-dc59487`).

### November 16, 2026 upgrade: build 16 server part (schema 20261115105242, 119 rows; 1 migration; 8 pages repaired)

`main` from `c62e383c` to `f9741078` (local, not pushed): seven `--no-ff` merges, in this order (worktrees under
`/root/jean/orbit/<name>`): `iphone-audit` (`d46302e3`, 9 commits: iPhones get the push also while the user is active
in Orbit and a tap opens it in its workspace, unregister with the token in the body (`DELETE /api/v1/push/devices`),
push log lines, integration messages and emoji avatars, percent-sign share fix, token only to the Orbit server);
`iphone-b15-fixes` (`f0334c97`; its `490290fa` badge fix is already on main as `8cd111fd`: main's version kept in the 4
conflicted files (`push/apns.rs`, `push/mod.rs`, `tests/push_devices_api.rs`, `docs/operations.md`, which only
`490290fa` changed), so only the `KeyboardView` commits came in); `iphone-voice-input` (`e6552932`, ships with the next
iPhone build); `voice-input-desktop` (`442c568d`, the web mic ships now; the Mac app later); `docs-tables` (`ddd3bf79`,
GFM tables and links on Docs pages, `orbit pages repair-markdown`); `donna-delete` (`a6afeea9`, `0caa95a2`:
`move_to_trash` for pages and tasks, `drive_trash` takes a list; `POST …/agent-tools/trash`; no migration);
`webhook-read` (`70276a1f`: "Can read this channel", `PUT …/webhooks/{id}/read`). Conflicts: `prompt.ts` `aboutOrbit()`
twice (donna-delete's trash text + docs-tables' "GFM tables and links"; webhook-read's two-way bots line + the iPhone voice
line), `sdk.gen.ts` imports (union; `just api` regenerated equal). `f9741078`: `openapi_contract` 393 operations (each
side counted 392). What's new `2026-11-16` (4 lines: voice input, Donna trash + tables, webhook read, iPhone push); the
webhook line moved there from `2026-11-15`; the oldest entry (`2026-11-07`) dropped to keep 8.

Checks on the merge (main checkout, after `bun install` and agent `npm ci`): web `bun --bun run build` (`tsc -b` + vite),
mobile `tsc`, `packages/api` `tsc`, agent `tsc` and 101 tests (11 skipped). SQLite and Postgres: `agent_drive` 7,
`agent_profiles` 9, `agent_trash` 3, `chat_api` 40, `chat_apps` 6, `doc_markdown_writes` 9, `openapi_contract` 19,
`push_api` 6, `push_devices_api` 6; lib `push` 10, `agent::` 56: all pass. Scripts and logs: `/root/ops/build16/`.

Deploy id `20261116T112128Z-2200587`. `orbit:f974107` (image
`sha256:6f01932eb0a31fb1e9e950e719af31f143c609a3b00f6c7b8fe207731cb4a635`, label `f9741078…`, about 31 min);
`deploy/smoke.sh` and `orbit config check` (production env) passed. Before the switch, the release binary's embedded app
on a seeded instance in `unshare -n` (agent on, no sidecar, signed in as owner): `/`, `/tasks`, `/docs`, `/drive`,
`/chat`, `/activity`, `/admin`, `/settings/agentic/agents`, `/settings/agentic/skills` render; the composer has the mic
button; a webhook made there reads 404 → "Can read" on → 200 (listed `can_read` true, `messages_url` set) → off → 404,
then deleted; 0 page or console errors (`pre/bundle.log`, `pre-chat-mic.png`). Migration dry run (release binary on a
hot copy, and in the switch on a copy of the stopped database): 1 applied, a second run 0, 119 rows, the 118 old
checksums, counts and user names unchanged (9 users, 124 tasks, 6 projects, 1192 chat messages, 62 pages),
`chat_webhooks.can_read` added (3 webhooks, all off), quick-check ok, 0 foreign-key rows; on the same copy
`pages repair-markdown`: dry run 8, run 8 (8 new page versions), a second run 0. Rollback test: the old binary refuses
("schema version 20261115105242 is newer"), `rollback-schema.sql` (drop the column, delete the version row) brings
`sqlite_master` back equal to the source, counts and checksums equal, the old binary applies 0, the new one 1 again.

Switch: stopped both services at 12:28:07 UTC; snapshot `01a1e454-395d-72d4-8158-085a4cb865d6` with
`/usr/local/bin/orbit-8cd111f`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-f974107.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-f974107.tgz`; old sidecar code `/opt/orbit-agent.before-f974107`; new
sidecar `src` (`package*.json` unchanged); env unchanged. Binary installed (`/usr/local/bin/orbit-f974107` too), then,
Orbit still stopped, `orbit pages repair-markdown` (it migrates first): dry run 8, run **8 pages repaired** (Product
Pricing Template, Studio Product & Follow-up Tracker, Notion Import Cleanup — November 10, 2026, Wellrox Articles, Draft —
How to Make Room for Movement on a Busy Day, Resistance Bands, Logistics & Inventory, Sales, Pricing & Listings), 0
skipped, a second run 0. `orbit` ready 12:28:30, then `orbit-agent` (23 s down). `vm-health.conf` (old copy
`.before-f974107`): `PROD_TAG=f974107`, `ROLLBACK_TAG=8cd111f`, `ROLLBACK_BACKUP=01a1e454-395d-72d4-8158-085a4cb865d6`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200;
`/orbit-build.json` revision `f9741078…`; schema 20261115105242 (119 rows), live quick-check ok, 0 foreign-key rows;
`iPhone push (APNs) is on` in the journal; 0 error lines after the start (only the known "allowed origin without a port"
WARN and Node's ExperimentalWarning). New routes without a session (before → after): `PUT …/webhooks/{id}/read` 404 →
401, `DELETE /api/v1/push/devices` 405 → 401, `POST …/agent-tools/trash` 404 → 422 (an unknown agent-tools path stays
404). Sidecar `/health` ok (`mock: false`, `sandbox: true`), `src` equal to `main`, the deployed `prompt.ts` names
`move_to_trash`, GFM tables and "Can read this channel". Built bundle on production as David Dusi (temporary v7 session,
`ui-check.ts`, all API writes blocked; only the page-visit POST was tried and blocked): `/`, `/chat`, `/tasks`, `/docs`,
`/drive` render signed in, the chat composer has the mic button, the repaired "Product Pricing Template" shows its 2
tables, `GET …/webhooks` of #orbit-updates 200 with `can_read` false, `auth/me` 200, 0 console or page errors.
Screenshots `/root/.local/share/com.jean.desktop/pasted-images/build16/prod-{home,chat,repaired-page}.png` (pre-switch:
`pre-chat-mic.png`). `ORBIT_VERIFY_SPA=1 verify-production.sh` passed (session logged out, the row deleted after; token
file, TLS hop and its pem removed). `vm-health` OK except nginx (connection-refused lines of the switch window and of
the two crashes below; 0 5xx), docker (another worktree's `donna-delete-s3` container) and oom (2 gvisor kills of other
work this morning). **Not** verified on production: real voice input (needs a person's microphone), Donna moving items to
the trash in a real model run (a write), a webhook read with a real secret, an iPhone push while active (needs a look at
the phone).

**Open (found during this deploy, not caused by it):** Orbit stopped and restarted at 10:25, 12:10 and 12:21 UTC
(8cd111f) with `background service failed: … decoding column "actor_user_id": expected TEXT, got Null` in
`PushService::push_inbox` (`apps/server/src/push/mod.rs`, `row.get::<String, _>("actor_user_id")`): a `task_commented`
notification with no actor, made by the GitHub comment sync (comment author service account, `github_author_login`
DaveDushi). The rows are marked pushed first, so there is no loop, but each such comment costs a restart (about 6 s
down). f974107 has the same code: it restarted once for it at 12:31:26 (after the checks above; ready again
by 12:31:58, 4th such row, all marked pushed). Fix: read it as `Option<String>` (as the `icon` line below it does), then
a hotfix deploy.

Rollback to `8cd111f`. Way 1 keeps the work done after the switch, but loses the "Can read this channel" switches;
the 8 repaired pages stay repaired (the old binary reads them; their old versions are in the page history).

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/build16/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-8cd111f /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-f974107 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/build16/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: ALTER TABLE chat_webhooks DROP COLUMN can_read, delete the version row
# Way 2, only for a data problem (work after 12:28 UTC is lost), Orbit stopped: /usr/local/bin/orbit-8cd111f backup verify +
#   backup restore 01a1e454-395d-72d4-8158-085a4cb865d6 (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-f974107.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-f974107.sqlite
```

After this rollback, set `PROD_TAG=8cd111f`, `ROLLBACK_TAG=28c5f2d`,
`ROLLBACK_BACKUP=01a1e010-342a-70a0-b5ba-f7f912a244cd` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-f974107`).

### November 15, 2026 hotfix: iPhone icon badge with badge-only APNs pushes (no migration)

`main` from `07735104` to `8cd111fd` (local, not pushed at the deploy): fast-forward to branch `badge-hotfix`
(worktree `/root/jean/orbit/badge-hotfix`), which is a cherry-pick of `490290fa` from `iphone-b15-fixes`. The
`SheetKeyboardView.tsx` → `KeyboardView.tsx` rename of `490290fa` is left out (`ui/index.ts` on main still imports the
old name; the rename belongs to the keyboard commits `c385d513`, `035a30c7`, which are not on main). Server: a notice
that is not pushed (open web tab, "do not disturb", kind off) and every chat read or inbox read now send the iPhones a
badge-only push (`{"aps":{"badge":N}}`, collapse id `badge`) when the count is not the one they got last (in-memory per
server). No migration, no new env key, `apps/agent` unchanged (no sidecar copy, no what's-new entry: a bug fix).

Checks on the branch: mobile typecheck and 226 tests; Rust `chat_api` 40, `push_api` 6, `push_devices_api` 5 on SQLite
and Postgres; `--lib push` 10. Scripts and logs: `/root/ops/badge-hotfix/`.

Deploy id `20261115T155545Z-2025947`. `orbit:8cd111f` (image
`sha256:5ab2969fcc8ce004e038edbe45f407f3ea8fcf3a9c3cb568207724a617618ab6`, label `8cd111fd…`, about 38 min);
`deploy/smoke.sh` and `orbit config check` (production env) passed. No-migration check (release binary on a hot copy,
and in the switch on a copy of the stopped database): 0 applied, schema 20261114000500 (118 rows), counts, names and
checksums unchanged, quick-check ok, 0 foreign-key rows.

Switch: stopped both services at 16:35:20 UTC; snapshot `01a1e010-342a-70a0-b5ba-f7f912a244cd` with
`/usr/local/bin/orbit-28c5f2d`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-8cd111f.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-8cd111f.tgz`; sidecar code unchanged; env unchanged. Binary installed
(`/usr/local/bin/orbit-8cd111f` too), `orbit` ready 16:35:32, then `orbit-agent` (12 s down). `vm-health.conf` (old copy
`.before-8cd111f`): `PROD_TAG=8cd111f`, `ROLLBACK_TAG=28c5f2d`, `ROLLBACK_BACKUP=01a1e010-342a-70a0-b5ba-f7f912a244cd`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200;
`/orbit-build.json` revision `8cd111fd…`; `iPhone push (APNs) is on` (topic `com.easytomanage.orbit`, sandbox false) in the
journal; the one WARN after the start (allowed origin without a port) was there before too. Badge test (temporary 30-min
sessions for Arthur, an agent account, and David Dusi, who has the one iPhone device row): Arthur sent a test message in
their DM (200), David marked the DM read (200; the badge-only push). 0 WARN/ERROR lines in the journal (no `iPhone push
not sent`), the device row kept with `failures = 0`, the orbit process had TLS connections to Apple (17.188.x.x:443). The
test message was deleted, both sessions logged out and their rows deleted. `vm-health` OK except nginx (10 lines, the
switch window; 0 5xx) and git-owner (8 older root files; this deploy's given back to exedev). **Not** verified: the number
on the real iPhone icon (no log line on a successful send; needs a look at the phone).

Rollback to `28c5f2d` (no schema change, so no data is lost; the sidecar code did not change):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-28c5f2d /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/badge-hotfix/rollback.sh)
# Way 2, only for a data problem (work after 16:35 UTC is lost), Orbit stopped: /usr/local/bin/orbit-28c5f2d backup verify +
#   backup restore 01a1e010-342a-70a0-b5ba-f7f912a244cd (as user orbit, with /etc/orbit/orbit.env), then the lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-8cd111f.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-8cd111f.sqlite
```

After this rollback, set `PROD_TAG=28c5f2d`, `ROLLBACK_TAG=d6c06e9`,
`ROLLBACK_BACKUP=01a1dec9-e080-70c7-903c-f61c73b4f260` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-8cd111f`).

### November 15, 2026 upgrade: Donna sees chat images, label rules on tasks that have the label (no migration)

`main` from `7414676b` to `28c5f2d4` (local, not pushed at the deploy): `--no-ff` merge of `iphone-b14-fixes`
(`7c779032..c704cb68`, worktree `/root/jean/orbit/iphone-b14-fixes`, based on `7414676b`, so the merge tree equals the
branch tip). `7c779032`: Donna looks at images sent in chat and in the Ask Donna panel (`view_image` takes
`chat_file_ids`; the sidecar downloads them as the driver with `GET …/chat/files/{id}`, which `scope::allows` now lets
agent sessions reach, `route_need` gives to `view_image`, and `download_chat_file` refuses an agent session every file
that is not `image/*`; the driver's own file access check still runs); label rules also run for open tasks that already
have the label; `aboutOrbit()` names chat images (media part); what's new `2026-11-15` (2 lines). `6484869d`: mobile
`SheetKeyboardView` (Ask Donna, Docs comments, chat sheet, share screen keep the composer above the keyboard; ships with
iPhone build 14). `c704cb68`: test for bearer-token chat images. No migration, no new env key, `package*.json` of the
sidecar unchanged.

Checks on the branch (by the Feature Builder): mobile typecheck and 226 tests, iOS bundle export, agent tests 98 pass
(11 skipped), Rust `agent_api` 21 and `label_rules_api` 10 on SQLite and Postgres. Scripts and logs:
`/root/ops/iphone-b14/`.

Deploy id `20261115T100250Z-1955718`. `orbit:28c5f2d` (image
`sha256:9fe5fb041c404aa291abf57eacbd6dc21bc01ea51ee6cec0036888dd7e10ba48`, label `28c5f2d4…`, about 34 min);
`deploy/smoke.sh` and `orbit config check` (production env) passed. Before the switch, the release binary's embedded app
on a seeded instance in `unshare -n` with the agent on and no sidecar (signed in, owner): `/`, `/tasks`, `/docs`,
`/drive`, `/chat`, `/activity`, `/admin`, `/settings/agentic/agents`, `/settings/agentic/skills` render, 0 page or console
errors (`pre/bundle.log`). No-migration check (release binary on a hot copy, and in the switch on a copy of the stopped
database): 0 applied, schema 20261114000500 (118 rows), counts, names and checksums unchanged (9 users, 110 tasks, 6
projects, 1153 chat messages, 57 pages), quick-check ok, 0 foreign-key rows.

Switch: stopped both services at 10:38:54 UTC; snapshot `01a1dec9-e080-70c7-903c-f61c73b4f260` with
`/usr/local/bin/orbit-d6c06e9`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-28c5f2d.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-28c5f2d.tgz`; old sidecar code `/opt/orbit-agent.before-28c5f2d`; new
sidecar `src`; env unchanged. Binary installed (`/usr/local/bin/orbit-28c5f2d` too), `orbit` ready 10:39:11, then
`orbit-agent` (17 s down). `vm-health.conf` (old copy `.before-28c5f2d`): `PROD_TAG=28c5f2d`, `ROLLBACK_TAG=d6c06e9`,
`ROLLBACK_BACKUP=01a1dec9-e080-70c7-903c-f61c73b4f260`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200;
`/orbit-build.json` revision `28c5f2d4…`; schema 20261114000500 (118 rows), live quick-check ok; 0 error lines in the
journal after the start; sidecar `/health` ok (`mock: false`; with the secret `sandbox: true`, so `aboutOrbit()` gets its
media part) and `src` equal to `main`; the deployed `prompt.ts` names chat images ("looks at images sent in chat", "view_image
with chat_file_ids"). Built bundle on production as David Dusi (temporary v7 session, `ui-check.ts`, all API writes
blocked, none tried): `/`, `/chat`, `/tasks`, `/docs`, `/drive` render signed in, `auth/me` 200, 0 console or page errors.
Screenshots `/root/.local/share/com.jean.desktop/pasted-images/iphone-b14/prod-{home,chat}.png` (pre-switch:
`pre-{chat,tasks}.png`). `ORBIT_VERIFY_SPA=1 verify-production.sh` passed (session logged out, the row deleted after;
token file, TLS hop and its pem removed). `vm-health` OK except nginx (25 lines, the switch window; 0 5xx) and
git-owner (other worktrees' metadata in `.git`; this merge's root-owned files given back to exedev). **Not** verified on
production: Donna describing a real chat image (it needs a real model run on a person's ChatGPT connection and a post
in their DM; covered by the sidecar and `agent_api` tests only), a label rule run on real tasks (a write).

Rollback to `d6c06e9` (no schema change, so no data is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-d6c06e9 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-28c5f2d /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/iphone-b14/rollback.sh)
# Way 2, only for a data problem (work after 10:38 UTC is lost), Orbit stopped: /usr/local/bin/orbit-d6c06e9 backup verify +
#   backup restore 01a1dec9-e080-70c7-903c-f61c73b4f260 (as user orbit, with /etc/orbit/orbit.env), then the lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-28c5f2d.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-28c5f2d.sqlite
```

After this rollback, set `PROD_TAG=d6c06e9`, `ROLLBACK_TAG=d4ee5e0`,
`ROLLBACK_BACKUP=01a1d887-0f47-76d7-a8b2-272e6aa01116` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-28c5f2d`).

### November 14, 2026 upgrade: agent skills (schema 20261114000500, 118 rows; 1 migration)

`main` from `ec28d2c3` to `d6c06e95` (local, not pushed): merge of `agent-skills` (`7abb5432..494b9440`, worktree
`/root/jean/orbit/agent-skills`, based on `4877dd5c` (port 5), so before logos, doc links and agent task runs). Agent
Skills (agentskills.io SKILL.md format): owners and admins add them in Settings → Agentic → Skills (install from a
public GitHub folder or a skills.sh page through the agent tools' guarded client: HTTPS to public addresses only, no
redirects, size and count limits; upload a `.zip` (traversal, symlink, encryption, size and count checks); or write one)
and tick the agents that use each. Progressive load: the prompt gets only names and descriptions (`orbit-skills`
section, read as the driver at the start of each run, task runs too); `load_skill` and `read_skill_file` read the rest
(`GET …/agent-tools/skills…`, only the agent's ticked skills). Scripts run only in the media sandbox, for an agent with
`media_shell`; Orbit never runs them. Agent sessions are denied `agent-skills` (scope `DENIED`). Not in the OpenAPI
document (no contract count change). User docs `docs/agent.md` "Skills"; design `.ai/agent-design.md`. Conflicts: what's
new `2026-11-14` (the skills text joined to the agents line, still 4 lines), `agent/mod.rs` (both), `profiles.rs`
`route_need` and its test (shopify-image and skills, both), `docs/agent.md` (both sections), lessons (both). Slack text
(not posted): `/root/ops/agent-skills/slack.json`.

Migration (SQLite + Postgres, not destructive): `20261114000500_agent_skills` (new tables `agent_skills`
(`workspace_id` → ON DELETE CASCADE, `created_by` → `users` ON DELETE SET NULL, CHECK on `source`, UNIQUE
`(workspace_id, name)`), `agent_skill_files` and `agent_skill_agents` (both → `agent_skills` ON DELETE CASCADE), index
`agent_skill_agents_agent`). No RESTRICT reference, no table rebuild.

Checks on the merge commit (main checkout, mock model only, no real network): server debug build (no warnings); web
`bun --bun run build` (`tsc -b` + vite); web `SkillsPage` + `settingsNav` tests 5; agent `tsc` and 95 tests (11
skipped). SQLite and Postgres: `agent_skills` 4, `agent_profiles` 9, `agent_api` 18, `agent_task_runs` 6,
`guest_access` 1, `openapi_contract` 19; lib `agent::` 56: all pass. Mobile not touched. Scripts and logs:
`/root/ops/agent-skills/`.

Deploy id `20261114T043714Z-1348389`. `orbit:d6c06e9` (image
`sha256:23c5f731fa28145a07c2b507af1f83fd3c716c3c5fcf6febd5b4c401567de32d`, label `d6c06e95…`, about 33 min);
`deploy/smoke.sh` and `orbit config check` (production env) passed. Before the switch, the release binary's embedded app
on a seeded instance in `unshare -n` with the agent on and no sidecar (signed in, owner): `/`, `/tasks`, `/docs`,
`/drive`, `/chat`, `/activity`, `/admin`, `/settings/agentic/agents`; Settings → Agentic → Skills empty → Add skill (3
ways: GitHub or skills.sh, Upload .zip, Write; the .zip input is there) → write `weekly-report` (1 `agent_skills` row) →
tick "Orbit Agent" (1 `agent_skill_agents` row) → delete (0 rows); 0 page or console errors. Migration dry run (debug
binary on a hot copy, and in the switch the release binary on a copy of the stopped database): 1 applied, a second run
0, 118 rows, the 117 old checksums, counts and user names unchanged (9 users, 110 tasks, 6 projects, 1137 chat
messages, 3 teamspaces, 57 pages), 3 tables and the index, 0 rows, quick-check ok, 0 foreign-key rows. Rollback test on
the same copies: the old binary refuses ("database schema version 20261114000500 is newer"), `rollback-schema.sql`
brings `sqlite_master` back equal to the source, counts and checksums equal, the old binary applies 0, the new binary
applies 1 again.

Switch: stopped both services at 05:28:12 UTC; snapshot `01a1d887-0f47-76d7-a8b2-272e6aa01116` with
`/usr/local/bin/orbit-d4ee5e0`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-d6c06e9.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-d6c06e9.tgz`; old sidecar code `/opt/orbit-agent.before-d6c06e9`; new
sidecar `src` (`package*.json` unchanged); env unchanged. Binary installed (`/usr/local/bin/orbit-d6c06e9` too), `orbit`
ready 05:28:24, then `orbit-agent` (12 s down). `vm-health.conf` (old copy `.before-d6c06e9`): `PROD_TAG=d6c06e9`,
`ROLLBACK_TAG=d4ee5e0`, `ROLLBACK_BACKUP=01a1d887-0f47-76d7-a8b2-272e6aa01116`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness 200 and `/health/live` 200; `/orbit-build.json`
revision `d6c06e95…`; schema 20261114000500 (118 rows, 3 tables and the index, 0 skills); live quick-check ok, 0
foreign-key rows; 0 error lines in the journal after the start (only the known "allowed origin without a port" WARN and
Node's SQLite ExperimentalWarning); sidecar `/health` ok (`mock: false`; with the secret `sandbox: true`, so skill
scripts can run for agents with `media_shell`) and `src` equal to `main`. Built bundle on production as David Dusi
(temporary v7 session, `ui-check.ts`, all API writes blocked, none tried): `GET …/agent-skills` 200 (0 skills, max 100,
agents Donna and Arthur); Settings → Agentic → Skills shows the Skills tab, "No skills yet", the sandbox note and Add
skill; the Add skill modal has the 3 ways; Cancel, nothing filled or sent; 0 console or page errors. No skill installed
on production. Screenshots `/root/.local/share/com.jean.desktop/pasted-images/agent-skills/prod-{skills-empty,
skills-add-modal}.png` (pre-switch: `pre-skills-{empty,write,one}.png`). `ORBIT_VERIFY_SPA=1 verify-production.sh`
passed (session logged out, the row deleted after; token file, TLS hop and its pem removed). `vm-health` OK except nginx
(19 lines, upstream refused in the switch windows 04:33 and 05:28; 0 5xx), docker (other worktrees' containers) and
git-owner (this merge's root-owned files given back to exedev). **Not** verified on production: a real install from
GitHub or skills.sh, a `.zip` upload, `load_skill` in a real model run, a skill script in the sandbox.

Rollback to `d4ee5e0`. Way 1 keeps the work done after the switch, but loses the skills.

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/agent-skills/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-d4ee5e0 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-d6c06e9 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/agent-skills/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: drop the index and the 3 skill tables, delete the version row
# Way 2, only for a data problem (work after 05:28 UTC is lost), Orbit stopped: /usr/local/bin/orbit-d4ee5e0 backup verify +
#   backup restore 01a1d887-0f47-76d7-a8b2-272e6aa01116 (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-d6c06e9.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-d6c06e9.sqlite
```

After this rollback, set `PROD_TAG=d4ee5e0`, `ROLLBACK_TAG=9b483b6`,
`ROLLBACK_BACKUP=01a1d854-e094-7024-8a2d-13078715882c` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-d6c06e9`).

### November 14, 2026 upgrade: agents work on tasks assigned to them (schema 20261114000300, 117 rows; 1 migration)

`main` from `99dd6d6f` to `d4ee5e07` (local, not pushed): merge of `agent-assigned-tasks` (`9f9a8a90..62ae4399`, worktree
`/root/jean/orbit/agent-assigned-tasks`, based on `4877dd5c` (port 5), so before the port 4 merge fixes, logos and doc
links). An agent assigned to a task (new task, task details, bulk edit, API, MCP) starts a run at once; the driver is
the assigner (their permissions, their ChatGPT, approvals and questions in their DM with the agent under "You assigned
me…"). An `@agent` comment, or a person's new comment on a task assigned to an agent, starts a run for the comment's
author. Progress and result go into one task comment written as the agent. No trigger from the agent's own comments,
agent sessions (no agent-to-agent), service-account tokens, label rules or guests. One running run per task (partial
unique index + claim), later ones queue; unassign or delete (trash) cancels, and the sidecar aborts a started run
(`stops` in the inputs poll). Design `.ai/agent-design.md` "Task runs" (T1-T6); user docs `docs/agent.md` "Tasks for
agents". Internal routes only (`/api/internal/agent/task-runs/…`), no OpenAPI change. Conflicts: what's new
`2026-11-14` (agents line on top; the Chat and workspace logos lines joined, still 4 lines), aboutOrbit (`main`'s text
plus the branch's task-run parts), `get_task` (linked docs and the newest 20 comments), `agent/mod.rs` and
`task_routes.rs` (both sides), lessons (both). Fix in the merge: the doc-links sidecar test's fake Orbit answers the
comments read of `get_task`. What is new for people: the agents line on `2026-11-14`. Slack text (not posted):
`/root/ops/agent-assigned-tasks/slack.json`.

Migration (SQLite + Postgres, not destructive): `20261114000300_agent_task_runs` (new table `agent_task_runs`:
`workspace_id`/`task_id`/`agent_user_id`/`driver_user_id` → ON DELETE CASCADE, `comment_id`/`result_comment_id` →
`task_comments` ON DELETE SET NULL, CHECKs on `cause` and `status`; indexes `agent_task_runs_one_running` (unique,
`status = 'running'`), `_task`, `_queued`, `_thread`). No RESTRICT reference and nothing references it.

Checks on the merge commit (main checkout, mock model only): server debug build; web `bun --bun run build` (`tsc -b` +
vite); agent `tsc` and 90 tests (11 skipped). SQLite and Postgres: `agent_task_runs` 6, `tasks_api` 100,
`agent_api` 18, `guest_access` 1, `task_doc_links` 2, `openapi_contract` 19; lib `agent::` 49: all pass. Mobile and
`packages/api` not touched (not run). Scripts and logs: `/root/ops/agent-assigned-tasks/`.

Deploy id `20261114T033103Z-1285608`. `orbit:d4ee5e0` (image
`sha256:e21b079d3ccbb0ba865616570c15c1a34566804ea0ce9964037e1061548685d7`, label `d4ee5e07…`, about 33 min);
`deploy/smoke.sh` and `orbit config check` (production env) passed. Before the switch, the release binary's embedded app
on a seeded instance in `unshare -n` with the agent on and no sidecar (signed in, owner): `/`, `/tasks`, `/docs`,
`/drive`, `/chat`, `/activity`, `/admin`; task detail → Assignees lists "Orbit Agent" → pick → one `agent_task_runs` row
(`queued`, `assigned`, driver = the test user) → unassign → `cancelled` ("I was unassigned from this task"); 0 page or
console errors. Migration dry run (debug binary on a hot copy, and in the switch the release binary on a copy of the
stopped database): 1 applied, a second run 0, 117 rows, the 116 old checksums, counts and user names unchanged (9 users,
110 tasks, 6 projects, 1136 chat messages, 3 teamspaces, 57 pages), `agent_task_runs` 0 rows and 4 indexes,
quick-check ok, 0 foreign-key rows. Rollback test on the same copies: the old binary refuses ("database schema version
20261114000300 is newer"), `rollback-schema.sql` brings `sqlite_master` back equal to the source, counts and checksums
equal, the old binary applies 0, the new binary applies 1 again.

Switch: stopped both services at 04:33:23 UTC; snapshot `01a1d854-e094-7024-8a2d-13078715882c` with
`/usr/local/bin/orbit-9b483b6`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-d4ee5e0.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-d4ee5e0.tgz`; old sidecar code `/opt/orbit-agent.before-d4ee5e0`; new
sidecar `src` (`package*.json` unchanged); env unchanged. Binary installed (`/usr/local/bin/orbit-d4ee5e0` too), `orbit`
ready 04:33:38, then `orbit-agent` (15 s down). `vm-health.conf` (old copy `.before-d4ee5e0`): `PROD_TAG=d4ee5e0`,
`ROLLBACK_TAG=9b483b6`, `ROLLBACK_BACKUP=01a1d854-e094-7024-8a2d-13078715882c`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness 200 and `/health/live` 200; `/orbit-build.json`
revision `d4ee5e07…`; schema 20261114000300 (117 rows, table and 4 indexes, 0 runs); live quick-check ok, 0
foreign-key rows; 0 error lines in the journal after the start (only the known "allowed origin without a port" WARN;
no task-run worker error while the sidecar polls); sidecar `/health` ok (`mock: false`) and `src` equal to `main`.
Built bundle on production as David Dusi (temporary v7 session, `ui-check.ts`, all API writes blocked, none tried): task
GEN-12 (no assignees) → Assignees picker lists 8 people with "Donna"; closed with Escape, nothing picked, assignees still
`[]`; 0 console or page errors. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/agent-assigned-tasks/prod-{assignee-picker-agent,task-detail}.png`
(pre-switch: `pre-{assignee-picker,task-assigned-agent}.png`). `ORBIT_VERIFY_SPA=1 verify-production.sh` passed
(session logged out, the row deleted after; token file, TLS hop and its pem removed). `vm-health` OK except nginx (10
lines, upstream refused in the switch windows 03:27 and 04:33), docker (other worktrees' containers) and git-owner
(this merge's root-owned files given back to exedev). **Not** verified on production: a real task run (assigning a
task to an agent starts a paid model run), the comment output, stop of a running run.

Rollback to `9b483b6`. Way 1 keeps the work done after the switch, but loses the task run rows.

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/agent-assigned-tasks/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-9b483b6 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-d4ee5e0 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/agent-assigned-tasks/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: acknowledge the runs' pending agent_inputs rows, drop the 4 indexes and agent_task_runs,
#   delete the version row (the runs' DM headers and task comments stay)
# Way 2, only for a data problem (work after 04:33 UTC is lost), Orbit stopped: /usr/local/bin/orbit-9b483b6 backup verify +
#   backup restore 01a1d854-e094-7024-8a2d-13078715882c (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-d4ee5e0.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-d4ee5e0.sqlite
```

After this rollback, set `PROD_TAG=9b483b6`, `ROLLBACK_TAG=fceadb0`,
`ROLLBACK_BACKUP=01a1d818-8e21-7714-825a-d235a3b49155` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-d4ee5e0`).

### November 14, 2026 upgrade: docs links on tasks (schema 20261114000100, 116 rows; 1 migration)

`main` from `454a0cdd` to `9b483b6a` (local, not pushed): merge of `docs-links` (`617dbcab..d00ce0aa`, worktree
`/root/jean/orbit/docs-links`, based on `0fbcf7ca`, so before port 5 and logos). "Add doc" on a task (beside Add
relation and Add sub-issue) opens a page picker and links Docs pages to the task (its "Docs" list, x unlinks); a Docs
page shows "Linked tasks" under its title. Both sides show only what the reader sees (`pages::visible()`, the same
visibility as port 5 teamspaces; `ProjectScope` for tasks); guests reach neither side; the audit and task activity
store only the page id (title added for readers who see the page). Routes `GET/POST /tasks/{id}/linked-docs`,
`DELETE /tasks/{id}/linked-docs/{page_id}`, `GET /pages/{id}/linked-tasks`. Donna: `link_doc_to_task`,
`unlink_doc_from_task`, links in `get_task` / `read_page`. Web and mobile. Conflicts: what's new (doc links put on the
`2026-11-14` Tasks line, still 4 lines), aboutOrbit (the branch's "Docs on tasks" line, `main`'s task references line
and Agentic list plus doc links), `TOOL_CATALOG` 59 (`main` 57 + 2), `openapi_contract` 301 paths and 391 operations
(both sides had 298/387 and 298/385 from base 295/381), `sdk.gen.ts` made again (`openapi.json` equal to the
auto-merge; new schemas only `LinkDocBody`, `LinkedDoc`, `LinkedTask`). What is new for people: the doc-link text on
the `2026-11-14` Tasks line. Slack text (not posted): `/root/ops/docs-links/slack.json`.

Migration (SQLite + Postgres, not destructive): `20261114000100_task_doc_links` (new table `task_doc_links`: `id` PK,
`workspace_id`/`task_id`/`page_id` → ON DELETE CASCADE, `created_by` → `users` ON DELETE SET NULL, `UNIQUE (task_id,
page_id)`, index `task_doc_links_page`). No RESTRICT reference, so no cascade order change.

Checks on the merge commit (main checkout): server debug build; `openapi` + `api:generate`; web `bun --bun run build`
(`tsc -b` + vite) and `bun test` of the touched parts (task detail, relations, sub-issues, TasksPage, models, `docs`:
376 pass); mobile `tsc` and 226 tests; `packages/api` `tsc`; agent `tsc` and 88 tests (11 skipped, catalog test
passes). SQLite and Postgres: `task_doc_links` 2, `tasks_api` 100, `guest_access` 1, `agent_api` 18, `openapi_contract`
19, `pages_api` 26, `teamspaces_api` 8; lib `agent::profiles` 4: all pass. Not run: the full web suite, the iOS bundle
on Metro. Scripts and logs: `/root/ops/docs-links/`.

Deploy id `20261114T022204Z-1215243`. `orbit:9b483b6` (image
`sha256:0963b9c04ad7a5e5c17965309b8264be2bd4f9d9db8e1f07ffd037593f0fbab8`, label `9b483b6a…`, about 35 min);
`deploy/smoke.sh` and `orbit config check` (production env) passed. Before the switch, the release binary's embedded app
on a seeded instance in `unshare -n` (signed in, owner; 2 pages made there by API): `/`, `/tasks`, `/docs`, `/drive`,
`/chat`, `/activity`, `/admin`; task detail "Add doc" → picker "Add doc" with 2 pages → pick → Docs list 1 row and
"linked doc" in the activity; the page shows "Linked tasks" with the task; Unlink → the Docs list is gone; 0 page or
console errors. Migration dry run (debug binary on a hot copy, and in the switch the release binary on a copy of the
stopped database): 1 applied, a second run 0, 116 rows, the 115 old checksums, counts and user names unchanged (9 users,
110 tasks, 6 projects, 1135 chat messages, 3 teamspaces, 57 pages), `task_doc_links` 0 rows, quick-check ok, 0
foreign-key rows. Rollback test on the same copies: the old binary refuses ("database schema version 20261114000100 is
newer"), `rollback-schema.sql` (`DROP INDEX`, `DROP TABLE`, delete the version row) brings `sqlite_master` back equal
to the source, counts and checksums equal, the old binary applies 0, the new binary applies 1 again.

Switch: stopped both services at 03:27:30 UTC; snapshot `01a1d818-8e21-7714-825a-d235a3b49155` with
`/usr/local/bin/orbit-fceadb0`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-9b483b6.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-9b483b6.tgz`; old sidecar code `/opt/orbit-agent.before-9b483b6`; new
sidecar `src` (`package*.json` unchanged); env unchanged. Binary installed (`/usr/local/bin/orbit-9b483b6` too), `orbit`
ready 03:27:44, then `orbit-agent` (14 s down). `vm-health.conf` (old copy `.before-9b483b6`): `PROD_TAG=9b483b6`,
`ROLLBACK_TAG=fceadb0`, `ROLLBACK_BACKUP=01a1d818-8e21-7714-825a-d235a3b49155`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness 200 and `/health/live` 200; `/orbit-build.json`
revision `9b483b6a…`; schema 20261114000100 (116 rows, table and index present, 0 links); live quick-check ok, 0
foreign-key rows; 0 error lines in the journal (only the known "allowed origin without a port" WARN); sidecar `/health`
ok and `src` equal to `main`. Built bundle on production as David Dusi (temporary v7 session, `ui-check.ts`, all API
writes blocked; the only write tried was the app's own Docs page `visit` POST, blocked): a task detail shows "Add doc"
(linked-docs GET 200 `[]`); "Add doc" opens the picker titled "Add doc" with 46 pages, closed with Escape, no pick; a
teamspace page's linked-tasks GET 200 `[]` and no section; the same page with that one GET stubbed in the browser (a
real task) shows "Linked tasks 1 GEN-1 Price Sheet for Studios"; 0 console or page errors. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/docs-links/prod-{task-add-doc,add-doc-picker,page-linked-tasks-stubbed}.png`.
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (session logged out, the row deleted after; token file, TLS hop and its
pem removed). `vm-health` OK except nginx (9 lines, upstream refused in the switch window 03:27:40–03:27:44), docker
(other worktrees' containers) and git-owner (other worktrees' metadata; this merge's root-owned files given back to
exedev). **Not** verified on production: creating or removing a real link, Donna's link tools (writes).

Rollback to `fceadb0`. Way 1 keeps the work done after the switch, but loses the doc links.

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/docs-links/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-fceadb0 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-9b483b6 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/docs-links/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: DROP INDEX task_doc_links_page; DROP TABLE task_doc_links; delete the version row
#   (task.doc_linked / task.doc_unlinked audit rows stay)
# Way 2, only for a data problem (work after 03:27 UTC is lost), Orbit stopped: /usr/local/bin/orbit-fceadb0 backup verify +
#   backup restore 01a1d818-8e21-7714-825a-d235a3b49155 (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-9b483b6.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-9b483b6.sqlite
```

After this rollback, set `PROD_TAG=fceadb0`, `ROLLBACK_TAG=21055b4`,
`ROLLBACK_BACKUP=01a1d7d8-a29f-70f5-96f7-a42e44a4d7f0` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-9b483b6`).

### November 14, 2026 upgrade: workspace logos (schema 20261113190031, 115 rows; 1 migration)

`main` from `1ee54bb0` to `fceadb01` (local, not pushed): merge of `workspace-logos` (`715888dd..0eafe1e2`, worktree
`/root/jean/orbit/workspace-logos`, based on `e06631e6`). Owners and admins upload, change or remove a workspace logo
in Settings → General (cropped to a square in the app; PNG/JPEG/WebP by magic bytes, ≤ 512 KiB, SVG refused;
`PUT/DELETE/GET /api/v1/workspaces/{id}/logo`); `logo_url` on workspaces, the OAuth consent list and the invitation
preview; shown in the switcher and its list (letter tile without a logo), on the consent and invitation pages, in the
invitation email, and in the mobile drawer, switcher sheet and Settings. Conflicts: what's new (logo text put on the
image line of the `2026-11-14` entry, still 4 lines; `main`'s `2026-11-13` entry kept), aboutOrbit (`main`'s Agentic
list without Bots + "name and logo"), mobile settings imports (both), avatar upload (the branch's `read_image_upload`
with `main`'s `.cause`), OAuth consent (`main`'s multi-workspace checkboxes, each with the branch's logo),
`openapi_contract` 298 paths and 387 operations, `sdk.gen.ts` made again (`openapi.json`/`types.gen.ts` equal to the
auto-merge, no schema lost). What is new for people: the logo text on the `2026-11-14` entry.

Migration (SQLite + Postgres, not destructive): `20261113190031_workspace_logos` (new table `workspace_logos`:
`workspace_id` PK → `workspaces` ON DELETE CASCADE, `blob_id` → `attachment_blobs` ON DELETE RESTRICT, index
`workspace_logos_blob`). Workspace purge deletes the rows before the blobs, and `BLOB_REFERENCE_COUNT` (also used by the
task trash purge) and attachment reconcile count them.

Checks on the merge commit (main checkout): server debug build; `openapi` + `api:generate`; web `bun --bun run build`
(`tsc -b` + vite) and `bun test` of the touched pages (OAuth consent, invitation, General, `app/shell`: 92 pass); mobile
`tsc` and 225 tests; `packages/api` `tsc` and 27 tests; agent `tsc` and 85 tests. SQLite and Postgres:
`workspace_logo_api` 5, `workspaces_api` 30, `attachments_api` 34, `guest_access` 1, `oauth_api` 15, `openapi_contract`
19: all pass. Not run: the full web suite, the iOS bundle on Metro. Scripts and logs: `/root/ops/workspace-logos/`.

Deploy id `20261114T011825Z-1150489`. `orbit:fceadb0` (image
`sha256:8864da88a0415c3c11842563aa705dd36af08f5c1baed9bb4fb9951d4a04b18d`, label `fceadb01…`, about 30 min);
`deploy/smoke.sh` and `orbit config check` (production env) passed. Before the switch, the release binary's embedded app
on a seeded instance in `unshare -n` (signed in, owner): `/`, `/tasks`, project settings (11 section links), `/docs`,
`/drive`, `/chat`, `/activity`, `/admin`; Settings → General: "Upload logo", upload of a PNG → "Change logo", the
switcher shows the image (logo GET 200), Remove → the letter tile again; 0 page or console errors. Migration dry run
(debug binary on a hot copy, and in the switch the release binary on a copy of the stopped database): 1 applied, a
second run 0, 115 rows, the 114 old checksums, counts and user names unchanged (9 users, 110 tasks, 6 projects, 1134
chat messages, 3 teamspaces, 57 pages), `workspace_logos` 0 rows, quick-check ok, 0 foreign-key rows. Rollback test
on the same copies: the old binary refuses ("database schema version 20261113190031 is newer"),
`rollback-schema.sql` (`DROP INDEX`, `DROP TABLE`, delete the version row) brings `sqlite_master` back equal to the
source, counts and checksums equal, the old binary applies 0, the new binary applies 1 again.

Switch: stopped both services at 02:17:41 UTC; snapshot `01a1d7d8-a29f-70f5-96f7-a42e44a4d7f0` with
`/usr/local/bin/orbit-21055b4`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-fceadb0.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-fceadb0.tgz`; old sidecar code `/opt/orbit-agent.before-fceadb0`; new
sidecar `src` (`package*.json` unchanged); env unchanged. Binary installed (`/usr/local/bin/orbit-fceadb0` too), `orbit`
ready 02:17:55, then `orbit-agent` (14 s down). `vm-health.conf` (old copy `.before-fceadb0`): `PROD_TAG=fceadb0`,
`ROLLBACK_TAG=21055b4`, `ROLLBACK_BACKUP=01a1d7d8-a29f-70f5-96f7-a42e44a4d7f0`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness 200 and `/health/live` 200; `/orbit-build.json`
revision `fceadb01…`; schema 20261113190031 (115 rows, table and index present); live quick-check ok, 0 foreign-key
rows; 0 error lines in the journal (only the known "allowed origin without a port" WARN); sidecar `/health` ok and `src`
equal to `main`. Built bundle on production as David Dusi (temporary v7 session, `ui-check.ts`, all API writes blocked,
none tried; the logo file input not touched): Settings → General shows the "W" letter tile, "Upload logo" and the hint
for the owner; the switcher has no logo image, and its list shows the letter tiles W (Wellrox) and S (Slate); project
settings still 11 section links; no workspace has a logo; 0 console or page errors. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/workspace-logos/prod-{settings-general-logo,switcher-letter-tiles,project-settings-sidebar}.png`.
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (session logged out, the row deleted after; token file, TLS hop and its
pem removed). `vm-health` OK except oom (the old one of November 13, 03:06), nginx (9 lines, upstream refused in the
switch window 02:17:52–02:17:54) and docker (other worktrees' containers). **Not** verified on production: uploading
or removing a real logo, the invitation email with a logo (writes).

Rollback to `21055b4`. Way 1 keeps the work done after the switch, but loses the workspace logos.

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/workspace-logos/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-21055b4 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-fceadb0 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/workspace-logos/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: DROP INDEX workspace_logos_blob; DROP TABLE workspace_logos; delete the version row
# Way 2, only for a data problem (work after 02:17 UTC is lost), Orbit stopped: /usr/local/bin/orbit-21055b4 backup verify +
#   backup restore 01a1d7d8-a29f-70f5-96f7-a42e44a4d7f0 (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-fceadb0.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-fceadb0.sqlite
```

After this rollback, set `PROD_TAG=21055b4`, `ROLLBACK_TAG=da0cf82`,
`ROLLBACK_BACKUP=01a1d79e-4dea-703b-b26b-d220c7d5ce9a` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-fceadb0`).

### November 14, 2026 upgrade: upstream port 5 (schema 20261113115539, 114 rows; 1 migration)

`main` from `4734b291` to `21055b4f` (local, not pushed): fast-forward to `21055b4f`, the merge of `main` `4734b291` into
`upstream-port5` (made and checked in that worktree by its session). Port 5: `76bae889` # button in the chat composer
(#128, web and mobile; a guest's # list has only their channels and no tasks, `9baf202b`), `8362d489` doc images open on
double-click and zoom with the mouse wheel, `aa0535da` the server shrinks large uploaded images (PNG as lossless WebP in
sRGB; the `image`/`webp` crates moved to `crates/platform`, plus `moxcms`), `27be01a6` teamspaces linked to projects for
project docs (#64/#127; `PATCH /teamspaces/{id}` `project_id`, MCP `list_docs` and `GET /docs` `project_id`), `1369fbac`
project settings sections in the sidebar (one page per section), docs and lessons. What is new for people: 2 lines on
top of the `2026-11-14` entry (# button, settings pages, project docs teamspace, image shrink and zoom).

Migration (SQLite + Postgres, not destructive): `20261113101100_teamspace_projects` (`teamspaces.project_id`
REFERENCES `projects` ON DELETE SET NULL, partial unique index `teamspaces_project`). Its version is older than the
applied `20261113115539`; the runner applied it, the max version stays `20261113115539`.

Checks on the merge (port 5 session, worktree): web `bun run build` (`tsc -b` + vite); `bun test src` web fails 2 + 1
error in `TaskList.test.tsx` (bulk toolbar > 100, bulk due date), the same on `main` `4734b291`, so not from this
merge; mobile `tsc` and 225 tests; agent `tsc` and 85 tests (with the `TOOL_CATALOG` profiles test); `openapi` +
`api:generate` gave no diff; server debug build; SQLite and Postgres `chat_api` 39, `openapi_contract` 19,
`teamspaces_api` 8, `guest_access` 1, `mcp_api` 19, `private_projects` 8, `home_layout_api` 6: all pass. Not run: the
iOS bundle on Metro. Scripts and logs: `/root/ops/upstream-port5/`.

Deploy id `20261114T000950Z-1075791`. `orbit:21055b4` (image
`sha256:e1c33a27da80e2a19d7c7ea4eb26c4e1b2ba93b8559711058bafec5d8e7e69d9`, label `21055b4f…`, about 35 min);
`deploy/smoke.sh` and `orbit config check` (production env) passed. Before the switch, the release binary's embedded app
on a seeded instance in `unshare -n` (signed in): `/`, `/tasks`, project settings (back link + 11 section links),
`settings/docs` (Docs teamspace select), `settings/milestones`, `/docs`, `/drive`, a channel (# button: Channels and
Tasks list), `/activity`, `/settings`, `/admin`; 0 page or console errors. Migration dry run (release binary on a hot
copy, and in the switch on a copy of the stopped database): 1 applied, a second run 0, 114 rows, the 113 old checksums,
counts and user names unchanged (9 users, 110 tasks, 6 projects, 1133 chat messages, 3 teamspaces, 57 pages),
quick-check ok, 0 foreign-key rows. Rollback test on the same copies: the old binary refuses ("migration 20261113101100
is not known"), `rollback-schema.sql` (`DROP INDEX`, `DROP COLUMN`, delete the version row) brings `sqlite_master` back
equal to the source, counts and checksums equal, the old binary applies 0, the new binary applies 1 again.

Switch: stopped both services at 01:13:58 UTC; snapshot `01a1d79e-4dea-703b-b26b-d220c7d5ce9a` with
`/usr/local/bin/orbit-da0cf82`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-21055b4.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-21055b4.tgz`; old sidecar code `/opt/orbit-agent.before-21055b4`; new
sidecar `src` (`package*.json` unchanged); env unchanged. Binary installed (`/usr/local/bin/orbit-21055b4` too), `orbit`
ready 01:14:16, then `orbit-agent` (18 s down). `vm-health.conf` (old copy `.before-21055b4`): `PROD_TAG=21055b4`,
`ROLLBACK_TAG=da0cf82`, `ROLLBACK_BACKUP=01a1d79e-4dea-703b-b26b-d220c7d5ce9a`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness 200 and `/health/live` 200; `/orbit-build.json`
revision `21055b4f…`; schema 20261113115539 (114 rows, `20261113101100` present); live quick-check ok, 0 foreign-key
rows; 0 error lines in the journal (only the known "allowed origin without a port" WARN); sidecar `/health` ok and `src`
equal to `main`. Built bundle on production as David Dusi (temporary v7 session, `ui-check.ts`, all API writes blocked;
one blocked: the doc page `visit` POST): project settings sidebar with the 5 groups and 11 section links, Settings →
Docs shows "No docs teamspace", the Docs sidebar lists the teamspaces (`teamspaces` GET 200), #general: the # button
puts "#" in the composer and lists Channels and Tasks (10 rows; the draft is only in `localStorage`); 0 console or page
errors. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/upstream-port5/prod-{project-settings-sidebar,project-settings-docs,docs-teamspaces,chat-hash-list}.png`.
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (session logged out, the row deleted after; token file, TLS hop and its
pem removed). `vm-health` OK except oom (the old one of November 13, 03:06), nginx (9 lines, upstream refused in the
switch windows 00:01 and 01:13:59–01:14:16) and docker (other worktrees' containers). **Not** verified on production:
linking a teamspace to a project, a server image shrink of a real upload, sending a # mention (all writes).

Rollback to `da0cf82`. Way 1 keeps the work done after the switch, but loses the teamspace ↔ project links.

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/upstream-port5/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-da0cf82 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-21055b4 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/upstream-port5/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: DROP INDEX teamspaces_project; ALTER TABLE teamspaces DROP COLUMN project_id; delete the version row
# Way 2, only for a data problem (work after 01:13 UTC is lost), Orbit stopped: /usr/local/bin/orbit-da0cf82 backup verify +
#   backup restore 01a1d79e-4dea-703b-b26b-d220c7d5ce9a (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-21055b4.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-21055b4.sqlite
```

After this rollback, set `PROD_TAG=da0cf82`, `ROLLBACK_TAG=e53e93c`,
`ROLLBACK_BACKUP=01a1d75b-3deb-73a0-8a4b-2915ac8820ae` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-21055b4`).

### November 14, 2026 upgrade: upstream ports 3 (milestones, cycles) and 4 (schema 20261113115539, 113 rows; 5 migrations)

`main` from `ccaa8839` to `da0cf827` (local, not pushed at the switch): fast-forward of `upstream-port4`. It holds the
upstream port 3 milestones work (`e7ea6528` milestones, cycles and estimates #113, `9266dbf5` carried-over tasks #129,
`b0b94194` Donna tool `list_milestones_cycles`), port 4 (`c8c16734` public API moves, trashes and lists versions of
docs #121, `727d3f9c` `Idempotency-Key` on public task and comment creates #122, `92be1eef` public task list due-date
filter #123, `b9c3e5a0` one MCP OAuth connection for several workspaces #132, `a5d82dc1` S3 file move progress,
`9bd43864` Admin → Storage "Keep deleted files in S3"), merge `10dafbcc` of `main` and `da0cf827`. Merge fixes: the
generated client made again from the merged server; `openapi_contract` 297 paths, 384 operations; `TOOL_CATALOG` 57
tools (`drive_image_to_shopify` + `list_milestones_cycles`); the iPhone Share → new task sends the new milestone,
cycle and estimate fields. Upstream #125 (titles of a database row's sub-page links) is not in this fork: the fork has no
Docs databases. What is new for people: new entry `2026-11-14` (milestones, cycles and estimates; multi-workspace MCP
OAuth, public API docs moves/trash/versions, due-date filter, Idempotency-Key, S3 move progress and keep-days).
`aboutOrbit()` covers all of it.

Migrations (SQLite + Postgres, none destructive): `20261113100600_task_milestones_cycles` (tables `task_milestones`,
`task_cycles`, columns `tasks.milestone_id`, `cycle_id`, `estimate`, triggers), `20261113100700_task_cycle_carryovers`,
`20261113100800_api_idempotency_keys`, `20261113100900_oauth_grant_groups` (`oauth_grants.group_id = id` for existing
grants), `20261113101000_s3_keep_deleted_days` (`instance_settings.s3_keep_deleted_days` default 40). Their versions are
older than the applied `20261113115539`; the runner applies every version that is not in `schema_migrations`, so the
max version stays `20261113115539`.

Checks on the merge (`orbit-build`, `CARGO_PROFILE_*_DEBUG=0`): SQLite `oauth_api` 15, `views_api` 25, `storage_api` 7,
`workspace_storage_api` 3, `tasks_api` 100, `private_projects` 8, `public_api` 34, `mcp_api` 19, `guest_access` 1,
`agent_api` 18, `agent_profiles` 9, `agent_shopify_image` 5, `home_layout_api` 6, `openapi_contract` 19, platform
`database` 55, server `--lib` 292; the same (without `openapi_contract` and `--lib`) with `ORBIT_TEST_POSTGRES_URL`: all
pass. Web build (`tsc -b && vite build`), `tsc` of `packages/api`, `apps/agent`, `apps/mobile`; agent tests 85 pass;
mobile `bun test src` 225 pass. Not run: the iOS bundle on Metro. Scripts and logs: `/root/ops/upstream-port4/`.

Deploy id `20261113T222638Z-962969` (the first id `20261113T201729Z-807761` lost its lease during the tests, before any
step; production was unchanged). `orbit:da0cf82` (image
`sha256:2daf023fcf390c7ac968ad6b62b981d9b7a70c966732f202e2a7d672c1ce805b`, label `da0cf827…`, one cold build);
`deploy/smoke.sh` and `orbit config check` (production env) passed. Before the switch, the release binary's embedded app
on a seeded instance in `unshare -n` (signed in): `/`, `/tasks`, project settings (Milestones and Cycles cards),
`/docs`, `/drive`, `/chat`, `/activity`, `/settings`, `/settings/agentic`, `/admin`, `/admin/storage`, 0 page or
console errors. Migration dry run (release binary on a hot copy, and in the switch on a copy of the stopped database):
5 applied, a second run 0, 113 rows, the 108 old checksums, counts and user names unchanged (9 users, 110 tasks, 6
projects, 1132 chat messages, 0 OAuth grants), `s3_keep_deleted_days` 40, quick-check ok, 0 foreign-key rows. Rollback
test on the same copies: the old binary refuses ("migration 20261113100600 is not known"), `rollback-schema.sql` brings
`sqlite_master` back equal to the source, counts and checksums equal, the old binary applies 0, and the new binary
applies the 5 again. **Production has 0 MCP OAuth grants**, so no existing connection could be tested there. Instead
`oauth-check.sh` (copy of the stopped database, `unshare -n`) added a grant and token pair as `e53e93c` stores them:
before the migration `e53e93c` answered `list_projects` (its `get_me` answers "Resource is not available" for every
OAuth connection, an old bug that port 4 fixes); after the migration the same token got `get_me` and `list_projects`,
`group_id = id`, a refresh worked, and the refreshed token got `get_me`.

Switch: stopped both services at 00:00:43 UTC; snapshot `01a1d75b-3deb-73a0-8a4b-2915ac8820ae` with
`/usr/local/bin/orbit-e53e93c`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-da0cf82.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-da0cf82.tgz`; old sidecar code `/opt/orbit-agent.before-da0cf82`; new
sidecar `src` (`package*.json` unchanged); env unchanged. Binary installed (`/usr/local/bin/orbit-da0cf82` too), `orbit`
ready 00:01:36, then `orbit-agent` (53 s down). `vm-health.conf` (old copy `.before-da0cf82`): `PROD_TAG=da0cf82`,
`ROLLBACK_TAG=e53e93c`, `ROLLBACK_BACKUP=01a1d75b-3deb-73a0-8a4b-2915ac8820ae`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; schema
20261113115539 (113 rows, the 5 new versions present); live quick-check ok, 0 foreign-key rows; 0 error lines in the
journal (only the known "allowed origin without a port" WARN); sidecar `/health` ok and `src` equal to `main`, deployed
`aboutOrbit()` has milestones/cycles, Idempotency-Key and "Keep deleted files in S3". `/.well-known/oauth-protected-
resource/mcp` 200, `/mcp` without a token 401. Built bundle on production as David Dusi (temporary v7 session,
`ui-check.ts`, all API writes blocked, none was attempted): General project settings shows the Milestones and Cycles
cards (`milestones` and `cycles` GET 200); Admin → Storage shows "Keep deleted files in S3" = 40 days; the task list
loads; 0 console or page errors. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/upstream-port4/prod-{project-milestones-cycles,admin-storage-keep-days,tasks}.png`.
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (session logged out, the row deleted after; token file, TLS hop and its
pem removed). `vm-health` OK except oom (an older one), nginx (14 lines, upstream refused 00:01:04–00:01:35, the switch
window) and docker (other worktrees' containers). **Not** verified on production: a real MCP OAuth consent with several
workspaces, creating a milestone or cycle, an Idempotency-Key retry (all writes).

Rollback to `e53e93c`. Way 1 keeps the work done after the switch, but loses milestones, cycles, carry-overs, task
estimates, idempotency keys, OAuth grant groups (the extra grants of a multi-workspace consent stay as separate grants)
and the keep-days setting (back to the fixed 40).

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/upstream-port4/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-e53e93c /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-da0cf82 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/upstream-port4/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: drop the 4 task triggers, 2 task indexes, task_cycle_carryovers, tasks.milestone_id/cycle_id/
#   estimate, task_milestones, task_cycles, api_idempotency_keys, oauth_grants_group + group_id,
#   instance_settings.s3_keep_deleted_days; delete the 5 version rows (one transaction)
# Way 2, only for a data problem (work after 00:00 UTC is lost), Orbit stopped: /usr/local/bin/orbit-e53e93c backup verify +
#   backup restore 01a1d75b-3deb-73a0-8a4b-2915ac8820ae (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-da0cf82.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-da0cf82.sqlite
```

After this rollback, set `PROD_TAG=e53e93c`, `ROLLBACK_TAG=4b1b607`,
`ROLLBACK_BACKUP=01a1d688-2f92-74b7-b90d-b0f423e4aa13` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-da0cf82`).

### November 13, 2026 upgrade: Donna tool drive_image_to_shopify (no migration)

`main` from `92e1681b` to `e53e93c6` (fast-forward of `drive-to-shopify`, rebased on `92e1681b`): `cd48a1b9` + `b0f93551`
(new tool `drive_image_to_shopify`: `POST /api/v1/agent-tools/shopify-image` uploads a Drive image to a Shopify store's
Files through a ticked Shopify HTTP API integration, optionally as a blog article's image or at the end of its body;
needs the driver's yes; tool catalog 55 → 56), `e53e93c6` (what's new). What is new for people: one line added to
today's `2026-11-13` entry ("Drive pictures to Shopify…", now 5 lines). `aboutOrbit()` names the tool and the
Shopify scopes `write_files` / `write_content`. No migration, no new env key, `package*.json` of the sidecar unchanged.

Checks after the rebase (`orbit-build`, `CARGO_PROFILE_*_DEBUG=0`): SQLite `agent_shopify_image` 5 pass; `apps/agent`
`tsc --noEmit` ok, `npm test` with `/opt/orbit-node` (Node 24) 82 pass, 0 fail (Node 18 in `/usr/bin` cannot run `.ts`
tests). Postgres and the full suites were not run. Scripts and logs: `/root/ops/drive-to-shopify/`.

Deploy id `20261113T185830Z-723278`. `orbit:e53e93c` (image
`sha256:1f76809f9e45cc7cfe6e6973ce32a88b110d55c089c7168c480468fd5325506d`, label `e53e93c6…`, one cold build, 50 min with the
wait for the build lock); `deploy/smoke.sh` and `orbit config check` (production env) passed. Migration dry run
(release binary on a hot copy, and in the switch on a copy of the stopped database): 0 applied, schema 20261113115539
(108 rows), counts, names and checksums unchanged (9 users, 110 tasks, 1131 chat messages), quick-check ok, 0
foreign-key rows.

Switch: stopped both services at 20:10:11 UTC; snapshot `01a1d688-2f92-74b7-b90d-b0f423e4aa13` with
`/usr/local/bin/orbit-4b1b607`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-e53e93c.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-e53e93c.tgz`; old sidecar code `/opt/orbit-agent.before-e53e93c`; new
sidecar `src`; env unchanged. Binary installed (`/usr/local/bin/orbit-e53e93c` too), `orbit` ready 20:10:30, then
`orbit-agent` (19 s down). `vm-health.conf` (old copy `.before-e53e93c`): `PROD_TAG=e53e93c`, `ROLLBACK_TAG=4b1b607`,
`ROLLBACK_BACKUP=01a1d688-2f92-74b7-b90d-b0f423e4aa13`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; schema
20261113115539 (108 rows), quick-check ok; 0 error lines in the journal; sidecar `src` equal to `main`, its
`ORBIT_TOOLS` (52) has `drive_image_to_shopify`; deployed `aboutOrbit()` names the tool, `write_files` and
`write_content`. `GET /workspaces/{Wellrox}/agents` without a session 401; with a temporary v7 session of David Dusi
(inserted live, logged out 204 after, row deleted, token file removed) 200: the tool catalog has 56 tools with
`drive_image_to_shopify` (Connected services, writes), so Donna (the default agent, all tools) has it; the custom
agent Arthur does not (off until ticked). `vm-health` OK except oom (the 03:06 one), nginx (the switch window),
docker (other worktrees' containers) and git-owner (other worktrees' metadata in `.git`). **Not** verified on
production: a real upload to Shopify (a write in the store).

Rollback to `4b1b607` (no schema change, so no data is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-4b1b607 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-e53e93c /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/drive-to-shopify/rollback.sh)
# Way 2, only for a data problem (work after 20:10 UTC is lost), Orbit stopped: /usr/local/bin/orbit-4b1b607 backup verify +
#   backup restore 01a1d688-2f92-74b7-b90d-b0f423e4aa13 (as user orbit, with /etc/orbit/orbit.env), then the lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-e53e93c.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-e53e93c.sqlite
```

After this rollback, set `PROD_TAG=4b1b607`, `ROLLBACK_TAG=d5dfd47`,
`ROLLBACK_BACKUP=01a1d63c-8b2f-77a1-9f83-4360004da19b` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-e53e93c`).

### November 13, 2026 upgrade: iPhone release server part (Home cards, app icon badge; schema 20261113115539)

`main` from `0cb2486a` to `4b1b6071` (local, not pushed): merge `05079580` of `iphone-home-cards` (`7a357b5e`: contains
`iphone-followup` `03cba6e6` with the server APNs badge, `iphone-settings` `49bb83d5`, `home-cards` `dad0e3c3`).
Conflicts, both sides kept: `guest_access.rs` (unread threads + home layout routes), `attachments_api.rs` (both new
tests), `openapi_contract.rs` (368 operations; the path count 286 came in `881fdfb2`, a test-only commit after the
build), what's new; the generated client made again from the merged server (every path and schema of both sides).
`4b1b6071` fixes a semantic conflict: port 3 replaced `unreadConversations`/`useUnreadConversations` with
`unreadGroups`, so the Home "Unread chat" card (web and iPhone) now takes the conversation groups of `unreadGroups`
(unread conversations only, as before). New: `GET/PUT /workspaces/{id}/home-layout` (one layout per user, web and
iPhone), `GET /push/badge` (unread chat + unread inbox, all workspaces) and the APNs badge count (APNs is still off
here). What is new for people: today's `2026-11-13` entry has the full iPhone line (Drive, badge, Share → Orbit,
settings), a Home cards line, and the port 3 Chat line merged with the MCP/sessions line.

Migration (SQLite + Postgres): `20261113115539_home_layouts` (new table `home_layouts`, no data change).

Checks on `main` (`orbit-build`, `CARGO_PROFILE_*_DEBUG=0`): SQLite `home_layout_api` 6, `attachments_api` 34,
`chat_api` 38 (1 ignored), `chat_live` 9, `guest_access` 1, `agent_api` 18, `app_smoke` 21, lib `push` 9, platform
`database` 55; `openapi_contract` failed on the path count (284 → 286, fixed in `881fdfb2`; its rerun with
`push_devices_api` on SQLite was queued behind other sessions' builds); with `ORBIT_TEST_POSTGRES_URL` the same plus
`push_devices_api` 4: all pass. Web build (`tsc -b && vite build`), `tsc` of `packages/api`, `apps/agent`,
`apps/mobile`; mobile `bun test src` (224 pass), web home/shell/chat wire tests (19 pass), agent `npm test` (pass).
Scripts and logs: `/root/ops/iphone-release/`.

Deploy id `20261113T164413Z-589869`. `orbit:4b1b607` (image
`sha256:f8b9bf3b8f3ca1eab0799bd689bca1a82cdf0024d256bc05170e4e3850253489`, label `4b1b6071…`, one cold build of 39 min);
`deploy/smoke.sh` and `orbit config check` (production env) passed. Migration dry run (release binary on a hot copy,
and in the switch on a copy of the stopped database): 1 applied, a second run 0, schema 20261113115539 (108 rows), the
107 old checksums, counts and user names unchanged (9 users, 110 tasks, 1130 chat messages), 0 `home_layouts` rows,
quick-check ok, 0 foreign-key rows. Rollback test on the same copies: the old binary refuses, `rollback-schema.sql`
brings `sqlite_master` back equal to the source, counts and checksums equal, the old binary applies 0.

Switch: stopped both services at 18:47:34 UTC; snapshot `01a1d63c-8b2f-77a1-9f83-4360004da19b` with
`/usr/local/bin/orbit-d5dfd47`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-4b1b607.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-4b1b607.tgz`; old sidecar code `/opt/orbit-agent.before-4b1b607`; new
sidecar `src` (`package*.json` unchanged); env unchanged. `switch.sh` stopped after `config check` with exit 127
(`bun` is not in `sudo`'s `PATH` for the test-session id; fixed to `/root/.bun/bin/bun`); its last part ran at once
as `switch-rest.sh`: binary installed (`/usr/local/bin/orbit-4b1b607` too), `orbit` ready 18:48:04, then
`orbit-agent` (30 s down). `vm-health.conf` (old copy `.before-4b1b607`): `PROD_TAG=4b1b607`, `ROLLBACK_TAG=d5dfd47`,
`ROLLBACK_BACKUP=01a1d63c-8b2f-77a1-9f83-4360004da19b`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; schema
20261113115539 (108 rows); live quick-check ok, 0 foreign-key rows; 0 error lines in the journal (only the known
"allowed origin without a port" WARN); sidecar `/health` ok and `src` equal to `main`; deployed `aboutOrbit()` has
"Customize", "iPhone", "Share" and port 3's "Unread replies" and "Two-way bots". Without a session `GET push/badge` and
`GET workspaces/{id}/home-layout` answer 401; with one 200 (`{"count":1}`; the default 5 cards, `customized: false`).
Built bundle on production as David Dusi (temporary v7 session, `ui-check.ts`, all API writes blocked, none was
attempted): Home loads with `home-layout` 200 and 5 cards (Overdue, Due soon, Unread in Inbox, Recently updated docs,
Unread chat with 2 conversations); Customize shows Add card and the Remove buttons, Done closes it; `push/badge` 200
from the page; Unreads loads with `unread-threads` 200 and 3 groups; 0 console or page errors. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/iphone-release/prod-{home,home-customize,unreads}.png`.
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (signed out `/` → `/login`, signed in `/` and `/tasks`; session logged
out, the row deleted after; token file, TLS hop and its pem removed). `vm-health` OK except disk (81%), oom (the 03:06
one), nginx (12 lines, upstream refused 18:47:34–18:48:04, the switch window) and docker (other worktrees'
containers). **Not** verified on production: saving a Home layout (a write), an APNs badge push (APNs is off).

Rollback to `d5dfd47`. Way 1 keeps the work done after the switch, but loses saved Home layouts.

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/iphone-release/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-d5dfd47 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-4b1b607 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/iphone-release/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: DROP TABLE home_layouts; delete the version row 20261113115539 (one transaction)
# Way 2, only for a data problem (work after 18:47 UTC is lost), Orbit stopped: /usr/local/bin/orbit-d5dfd47 backup verify +
#   backup restore 01a1d63c-8b2f-77a1-9f83-4360004da19b (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-4b1b607.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-4b1b607.sqlite
```

After this rollback, set `PROD_TAG=d5dfd47`, `ROLLBACK_TAG=68b2d48`,
`ROLLBACK_BACKUP=01a1d5c1-30a9-7617-b5e3-732fab04b6f6` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-4b1b607`).

### November 13, 2026 upgrade: upstream port 3 (unread thread replies, two-way webhook bots; schema 20261113100500, one destructive)

`main` from `6fda5792` to `d5dfd476` (local, not pushed): `upstream-port3` (7 commits, already rebased on `6fda5792`)
fast-forwarded. `c8b91fd2` Unreads shows threads with new replies, followed or not (#99; `GET chat/unread-threads`);
`c5b03012` + `b153c8cb` chat webhooks can be two-way bots (#98: "Send messages as events" sends each member's message,
signed, to the request URL; the webhook secret can read the channel at `GET /api/v1/hooks/chat/{id}/messages`); they
replace the fork's webhook bots (Settings → Agentic → Bots, `webhook_bots` code, routes and `docs/webhook-bots.md` are
gone); `0da8926a` `aboutOrbit()`; `efa62cf4` generated client; `78a7c62c` mobile unread threads; `d5dfd476` tests. What
is new for people: today's `2026-11-13` entry gets a Chat line (Unreads threads, two-way bots, Bots tab gone); the
`2026-11-12` "Bots that answer" line is removed.

Migrations (SQLite + Postgres): `20261113100300_chat_thread_unreads` (`chat_members.threads_read_to`, set to the newest
message id), `20261113100400_chat_webhook_events` (`chat_webhooks.events` default 0),
`20261113100500_drop_webhook_bots.destructive` (suspends and renames live bot users, drops `webhook_bot_deliveries`,
`webhook_bot_channels`, `webhook_bots`). **Production had 0 `webhook_bots` rows** (0 live, 0 channels, 0 deliveries;
counted read-only before the merge and again by `switch.sh` with Orbit stopped, a gate that would have stopped the
switch), so the drop lost no data and no user was renamed. The server makes and verifies its own pre-migration backup
before a destructive migration. The old binary refuses the migrated database.

Checks on `main` (`orbit-build`, `CARGO_PROFILE_*_DEBUG=0`): SQLite `chat_apps` 5, `chat_api` 37 (1 ignored),
`chat_live` 9, `guest_access` 1, `agent_api` 18, `openapi_contract` 19, `app_smoke` 21, platform `database` 55; the
same (without `openapi_contract`, `app_smoke`) with `ORBIT_TEST_POSTGRES_URL`: all pass. Web build (`tsc -b && vite
build`); `tsc` of `packages/api`, `apps/agent`, `apps/mobile`; web `bun test` of the 4 touched files (25 pass), mobile
`chat.test.ts` (25 pass), agent `files.test.ts` (pass). `target` removed after. Scripts and logs:
`/root/ops/upstream-port3/`.

Deploy id `20261113T150221Z-504225`. `orbit:d5dfd47` (image
`sha256:a863be61e13e16cc4bd78798c550b1bd515748622a69d28138c5dfabcf72590a`, label `d5dfd476…`); `deploy/smoke.sh` and
`orbit config check` (production env) passed. Migration dry run (release binary on a hot copy, and in the switch on a
copy of the stopped database): 3 applied, a second run 0, schema 20261113100500 (107 rows), the 104 old checksums, the
counts and all user names unchanged (8 users, 0 suspended, 110 tasks, 1121 chat messages, 85 chat members, 24
conversations, 2 chat webhooks), 0 bot tables left, `threads_read_to` = newest message for 85 of 85 members,
quick-check ok, 0 foreign-key rows. Rollback test on the same copies: the old binary refuses, `rollback-schema.sql`
brings `sqlite_master` back equal to the source, counts and checksums equal, the old binary applies 0.

Switch: stopped both services at 16:32:50 UTC; snapshot `01a1d5c1-30a9-7617-b5e3-732fab04b6f6` with
`/usr/local/bin/orbit-68b2d48`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-d5dfd47.sqlite`; the server's own pre-migration backup
`/var/backups/orbit/pre-migration/01a1d5c1-8440-7583-b0d2-af7ccf1694fd`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-d5dfd47.tgz`; old sidecar code `/opt/orbit-agent.before-d5dfd47`; new
sidecar `src` (`package*.json` unchanged); env unchanged; binary installed (`/usr/local/bin/orbit-d5dfd47` too); `orbit`
ready 16:33:12, then `orbit-agent`. `vm-health.conf` (old copy `.before-d5dfd47`): `PROD_TAG=d5dfd47`,
`ROLLBACK_TAG=68b2d48`, `ROLLBACK_BACKUP=01a1d5c1-30a9-7617-b5e3-732fab04b6f6`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; schema
20261113100500 (107 rows); live quick-check ok, 0 foreign-key rows, 0 bot tables; 0 error lines in the journal (only
the known "allowed origin without a port" WARN); sidecar `/health` ok and `src` equal to `main`; deployed `aboutOrbit()`
has "Two-way bots", "Send messages as events" and "Unread replies: Unreads shows each thread", and no Bots tab in the
Agentic list. Without a session `GET chat/unread-threads` answers 401; `GET hooks/chat/{id}/messages` without its
secret answers 404 `webhook_not_found` (by design, as the hook POST: also for a real webhook id); the old
`/workspaces/{id}/bots` route 404. Built bundle on production as David Dusi (temporary v7 session, `ui-check.ts`, all
API writes blocked: the one write, `POST …/conversations/{id}/read` on opening #orbit-updates, was blocked): Unreads
loads with `unread-threads` 200 and 1 thread group; #orbit-updates → Edit channel → Integrations → Updates →
Interactivity shows the Request URL field; Settings → Agentic has Routines and no Bots tab; 0 console or page errors.
Screenshots `/root/.local/share/com.jean.desktop/pasted-images/upstream-port3/prod-{unreads,channel-integrations,agentic-tabs}.png`.
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (signed out `/` → `/login`, signed in `/` and `/tasks`; session logged
out, the row deleted after). `vm-health` OK except oom (1 line in 24 h, earlier), nginx (20 lines, upstream refused
16:32:50–16:33:12, the switch window), docker (other worktrees' containers) and git-owner. **Not** verified on
production: turning on events for a webhook, a signed event delivery, a bot reply, opening a thread to clear it (no
user data changed).

Rollback to `68b2d48`. Way 1 keeps the work done after the switch, but loses what only port 3 stores: webhook "events"
settings and thread read positions; the bot tables come back empty (as they were).

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/upstream-port3/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-68b2d48 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-d5dfd47 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/upstream-port3/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: DROP COLUMN chat_members.threads_read_to, chat_webhooks.events; CREATE the 3 webhook_bot tables
#   and 4 indexes with their exact old text; delete the 3 version rows (one transaction)
# Way 2, only for a data problem (work after 16:32 UTC is lost), Orbit stopped: /usr/local/bin/orbit-68b2d48 backup verify +
#   backup restore 01a1d5c1-30a9-7617-b5e3-732fab04b6f6 (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-d5dfd47.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-d5dfd47.sqlite
```

After this rollback, set `PROD_TAG=68b2d48`, `ROLLBACK_TAG=18568f9`,
`ROLLBACK_BACKUP=01a1d564-40f0-740c-9831-68328951d98d` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-d5dfd47`).

### November 13, 2026 upgrade: upstream fixes (new-task description uploads, 5xx logging, info tips; no migration)

`main` from `e06631e6` to `68b2d488` (local, not pushed): `upstream-fixes` (10 commits on `e06631e6`) fast-forwarded.
`e0bfc4f4` images and files in a new task's description (/image, /file) stay as `blob:` URLs until the task exists, then
upload as task attachments; `027968cb` info icons get a pointer and open their tooltip after 100 ms; `8bd700e9` admin
"Files in S3"; `371331d5` a deleted backup also loses its S3 copy; `41507914`, `1204bf25`, `f46f3195` log the cause,
path and request of every 5xx (avatars whose file is gone are dropped); `6134c0c8` test; `5ffbe311` what's new (today's
`2026-11-13` entry, tasks line: "Images and files in a new task's description are now saved with it") and `aboutOrbit()`;
`68b2d488` lesson. Checks: web `tsc -b` (merged main); the image build ran `tsc -b && vite build` and the release
server build. The branch was tested in its worktree. No migration: the new binary on a hot copy applies 0 (schema
20261113100200, 104 rows); copy deleted. Scripts and logs: `/root/ops/upstream-fixes/`.

Deploy id `20261113T141157Z-463767`. `orbit:68b2d48` (image
`sha256:80cd2eabe3003ecc6db25e7038e96ee29f09e884d9092e1ffe474f137ca0b05e`, label `68b2d488…`, 31 min after the
`orbit-build` lock of other worktrees); `deploy/smoke.sh` and `orbit config check` (production env) passed.

Switch: stopped both services at 14:51:19 UTC; snapshot `01a1d564-40f0-740c-9831-68328951d98d` with
`/usr/local/bin/orbit-18568f9`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-68b2d48.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-68b2d48.tgz`; old sidecar code `/opt/orbit-agent.before-68b2d48`; new
sidecar `src` (`package*.json` unchanged); env unchanged; binary installed (`/usr/local/bin/orbit-68b2d48` too); `orbit`
ready 14:51:36, then `orbit-agent`. `vm-health.conf` (old copy `.before-68b2d48`): `PROD_TAG=68b2d48`,
`ROLLBACK_TAG=18568f9`, `ROLLBACK_BACKUP=01a1d564-40f0-740c-9831-68328951d98d`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; revision
`68b2d488`; schema 20261113100200 (104 rows, unchanged); live quick-check ok; 0 error lines in the journal (only the
known "allowed origin without a port" WARN); sidecar `src` equal to `main`. Built bundle on production as David Dusi
(temporary v7 session, `ui-check.ts`, all API writes blocked in the browser): Tasks → New task → description `/image`
→ upload a PNG → the `blob:` image shows in the editor (dialog closed, no task created); Project settings → the Tag
info icon has `cursor: pointer` and its tooltip opens in ~200 ms; 0 console or page errors. Screenshots
`/root/.local/share/com.jean.desktop/pasted-images/upstream-fixes/prod-{new-task-slash-menu,new-task-image,info-tooltip}.png`.
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (signed out `/` → `/login`, signed in `/` and `/tasks`; session logged
out, the row deleted after: 46 sessions, as before). `vm-health` OK except oom (1 line from 03:06 UTC, an earlier
build), nginx (19 lines, upstream refused 14:51:35–14:51:36, the start window) and docker (other worktrees'
containers). **Not** verified on production: creating a task with an image (the upload after create), the 5xx log
lines, a backup delete with S3.

Side effect: an earlier run of the check script (before the write block) picked the chat bar's file input and
uploaded the test PNG as an unsent chat file of David Dusi (`chat_message_files` `01a1d565-81a3-71eb-a628-4a134852d773`,
blob `01a1d565-81a2-7263-b147-82432031e959`, 574 bytes, no message, no conversation; `POST chat/dms` opened his
existing DM). Nobody else can see it. The daily retention job deletes unsent chat files after 24 h, then the hourly
attachment job removes the blob; not deleted by hand.

Rollback to `18568f9` (no migration, env unchanged):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-18568f9 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-68b2d48 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/upstream-fixes/rollback.sh)
# Data, only if needed (work after 14:51 UTC is lost), Orbit stopped: /usr/local/bin/orbit-18568f9 backup verify +
#   backup restore 01a1d564-40f0-740c-9831-68328951d98d (as user orbit, with /etc/orbit/orbit.env)
```

After this rollback, set `PROD_TAG=18568f9`, `ROLLBACK_TAG=7b548ac`,
`ROLLBACK_BACKUP=01a1d4af-7c96-711d-ab7b-ceb6798d5ff3` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-68b2d48`).

### November 13, 2026 upgrade: upstream port 2 (trash, recurring tasks, private projects, project order; schema 20261113100200)

`main` from `53a80bc0` to `18568f91` (local, not pushed): `upstream-port2` (13 commits on `c5735ed8`, old tip
`ba21bbda`) rebased onto main in its worktree, main fast-forwarded. Rebased commits `f7a6063a` (trash: delete forever, empty trash, search, read-only previews) …
`77ce3d70` (lesson), plus 3 new: `fdc4d273` (what's new), `607f6ada` (generated client), `18568f91` (follower test).
Conflicts: `openapi_contract.rs` counts (main 272/351 + branch 10 paths/12 operations = 282 paths, 363 operations) and
`sdk.gen.ts` (branch side, then made again from the merged binary: `orbit openapi` gives an `openapi.json` equal to the
merged file, `types.gen.ts` unchanged, `sdk.gen.ts` gets back main's push device and Drive file content calls).
`prompt.ts` and `whats-new.md` merged without a conflict. `aboutOrbit()` keeps main's iPhone, hooks and sheet-grid text
and has private projects, recurring tasks, sidebar order and the trash previews / delete forever. What is new for
people: the branch's `2026-11-14` entry folded into today's `2026-11-13` entry, still 4 lines (all 4 rewritten shorter;
line 2 is the tasks line: private projects, Repeat, own sidebar order, trash search / delete forever, # task links).

Security (private projects): tests cover hidden tasks, comments, relations, search (REST and the public API that MCP
uses), notifications (a mention of a non-member, inbox after removal), label rules, Donna's session and guests. Follower
scoping (`989859bc`) had no test: added `a_member_taken_off_a_private_project_stops_following_its_tasks`
(`private_projects.rs`); it fails without the filter in `followers_in_tx` (checked, file restored).

Migrations (SQLite + Postgres): `20261113100000_task_recurrences` (table `task_recurrences`, `tasks.recurrence_id`,
`tasks.recurrence_next_id`, index), `20261113100100_private_projects` (`projects.private` default 0, table
`project_members`), `20261113100200_project_positions` (table `project_positions`); additive. The old binary refuses
the migrated database ("schema version 20261113100200 is newer than binary schema version 20261113042745").

Checks on the rebased tree (= `main`; `orbit-build`, `CARGO_PROFILE_*_DEBUG=0`): SQLite `private_projects` 7,
`recurring_tasks_api` 3, `task_trash_api` 2, `views_api` 25 (project order), `label_rules_api` 9,
`task_followers_api` 5, `agent_api` 18, `guest_access` 1, `public_api` 30, `openapi_contract` 19, `app_smoke` 21,
platform `database` 54 and `backup` 23; the same (without `openapi_contract`, `app_smoke`) with
`ORBIT_TEST_POSTGRES_URL`: all pass. Web `tsc -b`; web `bun test` of the 11 touched test files (72 pass); `packages/api`
`projectOrder` + `recurrence` (7 pass); agent `tsc` and `npm test` with Node 24 (80 pass, 11 skipped, 0 fail). Scripts
and logs: `/root/ops/upstream-port2/`.

Deploy id `20261113T094334Z-251697`. `orbit:18568f9` (image
`sha256:e0b1d43cde95ef4929ea9dad3e428ca505a1b2cb134b94d898dbccab1f114d3c`, label `18568f91…`); `deploy/smoke.sh` and
`orbit config check` (production env) passed. Migration dry run (debug binary on a hot copy, release binary on a hot
copy, and in the switch on a copy of the stopped database): 3 applied, a second run 0, schema 20261113100200 (104
rows), the 101 old checksums and the counts unchanged (8 users, 110 tasks, 18 comments, 102 followers, 94
notifications, 6 projects, 12 memberships), quick-check ok, 0 foreign-key rows, no backup file made. Rollback test on
the same copies: the old binary refuses, `rollback-schema.sql` (DROP steps) brings the schema text back equal to the
source, counts equal, the old binary applies 0.

Switch: stopped both services at 11:33:52 UTC; snapshot `01a1d4af-7c96-711d-ab7b-ceb6798d5ff3` with
`/usr/local/bin/orbit-7b548ac`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-18568f9.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-18568f9.tgz`; old sidecar code `/opt/orbit-agent.before-18568f9`; new
sidecar `src` (`package*.json` unchanged); env unchanged; binary installed (`/usr/local/bin/orbit-18568f9` too); `orbit`
ready 11:34:11, then `orbit-agent`. `vm-health.conf` (old copy `.before-18568f9`): `PROD_TAG=18568f9`,
`ROLLBACK_TAG=7b548ac`, `ROLLBACK_BACKUP=01a1d4af-7c96-711d-ab7b-ceb6798d5ff3`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; revision
`18568f91`; schema top 20261113100200 (104 rows); live quick-check ok, 0 foreign-key rows; 0 private projects, 0
`project_members` rows; 0 error lines in the journal (only the known "allowed origin without a port" WARN); sidecar
`/health` ok and `src` equal to `main`. Without a session all 12 new operations answer 401 (`PUT project-order` and
`POST projects/{id}/members` with a valid body; with `{}` they give 400 first). Existing projects: as David Dusi (owner)
with a temporary v7 session, `GET projects` lists 2 of 2 live projects in Wellrox and in Slate, `GET project-order`
200; in the database every membership sees all live projects of its workspace (members 17 of 17, owners 5 of 5).
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (signed out `/` → `/login`, signed in `/` and `/tasks`, 0 console or
page errors; session logged out, the row deleted after: 47 sessions, as before). `vm-health` OK except oom (1 line from
03:06 UTC, an earlier build), nginx (19 lines, upstream refused 11:34:01–11:34:11, the start window), docker (other
worktrees' containers) and git-owner. **Not** verified on production: creating a private project, a repeat rule, a
sidebar reorder, or delete forever (no user data changed).

Rollback to `7b548ac`. Way 1 keeps the work done after the switch, but loses what only port 2 stores: private
projects become workspace-wide again (everyone sees them), member lists, repeat rules and sidebar orders are gone. If a
private project exists by then, check with its owners before Way 1, or use Way 2.

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite < /root/ops/upstream-port2/rollback-schema.sql
sudo install -m 755 /usr/local/bin/orbit-7b548ac /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-18568f9 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/upstream-port2/rollback.sh, which also keeps a copy of the database first)
# rollback-schema.sql: DROP TABLE project_positions, project_members; DROP COLUMN projects.private; DROP INDEX
#   tasks_recurrence_pending; DROP COLUMN tasks.recurrence_next_id, tasks.recurrence_id; DROP TABLE task_recurrences;
#   delete the 3 version rows (one transaction)
# Way 2, only for a data problem (work after 11:33 UTC is lost), Orbit stopped: /usr/local/bin/orbit-7b548ac backup verify +
#   backup restore 01a1d4af-7c96-711d-ab7b-ceb6798d5ff3 (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-18568f9.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-18568f9.sqlite
```

After this rollback, set `PROD_TAG=7b548ac`, `ROLLBACK_TAG=f14e780`,
`ROLLBACK_BACKUP=01a1d448-08e5-76ee-9499-bb1be86b74d9` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-18568f9`).

### November 13, 2026 upgrade: sheet grid viewer (xlsx, xls, csv, tsv; no migration)

`main` from `3463ad1d` to `7b548ac0` (local, not pushed): `sheet-grid` (`8b2d3b55`, on an older main `bdc34371`)
cherry-picked onto main. New route `GET /api/v1/workspaces/{id}/drive/nodes/{id}/content` (`drive_content_routes.rs`:
member, not guest, live file of the workspace, files up to 16 MiB); web `SheetPreview` in the chat viewer and
`DriveViewer` (Word and PowerPoint keep the PDF; the PDF is the fallback). Conflicts: `openapi_contract.rs` (counts
merged: 272 paths, 351 operations), `whats-new.md`, generated client (`index.ts` deleted on main stays deleted;
`openapi.json` and the client made again from the merged server with `orbit openapi` + `api:generate`: `openapi.json` and
`types.gen.ts` equal the auto-merge, `sdk.gen.ts` gets `getDriveFileContent`). What is new for people: today's
`2026-11-13` entry stays 4 lines; line 3 starts with the sheet sentence (xlsx, xls, csv, tsv in chat or Drive open as a
read-only table with a tab for each sheet), then the bell and pickers sentences shortened into one. `aboutOrbit()` has the
branch's sheet text under "Drive" and "Chat".

Checks on merged `main` (through `orbit-build`, `CARGO_PROFILE_*_DEBUG=0`): `drive_api` (11), `openapi_contract` (19),
`app_smoke` (21) on SQLite; `drive_api` (11) with `ORBIT_TEST_POSTGRES_URL`; web `tsc -b` and `bun test
src/lib/filePreview.test.ts` (3 pass); agent `tsc` and `npm test` with Node 24 (80 pass, 11 skipped, 0 fail). No
migration: the new binary on a hot copy applies 0 (schema 20261113042745, 101 rows). Scripts: `/root/ops/sheet-grid/`.

Deploy id `20261113T080829Z-184059`. `orbit:7b548ac` (image
`sha256:25735ec548f00a2460d821a4829496f017ea3fd1448097fe9d965966ae8789a8`, waited for the build lock behind other
worktrees); `deploy/smoke.sh` and `orbit config check` (production env) passed.

Switch: stopped both services at 09:40:52 UTC; snapshot `01a1d448-08e5-76ee-9499-bb1be86b74d9` with
`/usr/local/bin/orbit-f14e780`, verified; plain copy `/var/backups/orbit/pre-migration/orbit-before-7b548ac.sqlite`;
sidecar data `/var/backups/orbit-agent/orbit-agent-before-7b548ac.tgz`; old sidecar code
`/opt/orbit-agent.before-7b548ac`; new sidecar `src` (`package*.json` unchanged); env unchanged; binary installed
(`/usr/local/bin/orbit-7b548ac` too); `orbit` ready 09:41:09, then `orbit-agent`. `vm-health.conf` (old copy
`.before-7b548ac`): `PROD_TAG=7b548ac`, `ROLLBACK_TAG=f14e780`, `ROLLBACK_BACKUP=01a1d448-08e5-76ee-9499-bb1be86b74d9`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; revision
`7b548ac0`; schema 20261113042745 (101 rows, unchanged); 0 error lines in the journal (only the known "allowed origin
without a port" WARN); sidecar `/health` ok and `src` equal to `main`; the new content route without a session 401.
Sheet grid with a temporary v7 session (David Dusi), reads only: Drive → Wellrox → the existing
`adjust_ETM_Inventory_Import_2026-11-09.xlsx` opened as the table (content request 200, rows shown, 0 console or page
errors; screenshot `/root/.local/share/com.jean.desktop/pasted-images/sheet-grid/drive-xlsx-sheet-grid.png`).
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (signed out `/` → `/login`, signed in `/` and `/tasks`, 0 console or
page errors; session logged out, the row deleted after: 46 sessions, as before). `vm-health` OK except oom (3 lines from
03:06 UTC, an earlier build), nginx (16 lines, upstream refused 09:40:57–09:41:08, the start window), docker (another
worktree's `d2s-s3` container) and git-owner. **Not** verified on production: a csv/tsv file, a workbook with several
sheets, and the sheet grid in chat (no such files there).

Rollback to `f14e780` (no migration, env unchanged):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-f14e780 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-7b548ac /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/sheet-grid/rollback.sh)
# Data, only if needed (work after 09:40 UTC is lost), Orbit stopped: /usr/local/bin/orbit-f14e780 backup verify +
#   backup restore 01a1d448-08e5-76ee-9499-bb1be86b74d9 (as user orbit, with /etc/orbit/orbit.env)
```

After this rollback, set `PROD_TAG=f14e780`, `ROLLBACK_TAG=08067fd`,
`ROLLBACK_BACKUP=01a1d3f0-85dc-73c7-ba6e-4f293864e460` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-7b548ac`).

### November 13, 2026 upgrade: public hooks URL (`ORBIT_PUBLIC_HOOKS_URL`, no migration)

`main` from `c6c03fc5` to `f14e7807` (local, not pushed): `public-hooks-url` (`88756016`, on an older main)
cherry-picked onto main. Conflict only in `whats-new.md`: the branch's own `2026-11-13` entry was folded into today's
entry, still 4 lines (one sentence added to line 4: webhook URLs start with https://orbit-hooks.easytomanage.com, no
login; for an older webhook change only the start of its URL). `aboutOrbit()` keeps the branch's hooks sentence under
"Chat" (Incoming webhooks). New setting `ORBIT_PUBLIC_HOOKS_URL`: origin of the incoming webhook URL, the "Try it"
command and each click's `response_url`; unset = `ORBIT_PUBLIC_ORIGIN`; a trailing slash is trimmed, a path or query is
refused at startup; `orbit config show` prints it. Webhook **bots'** reply URLs still use `ORBIT_PUBLIC_ORIGIN`.

Checks on merged `main` (through `orbit-build`, `CARGO_PROFILE_*_DEBUG=0`): platform `config::` unit tests (5 pass);
`public_hooks_url` (2), `webhook_bots` (9), `openapi_contract` (19), `app_smoke` (21) on SQLite; `public_hooks_url` and
`webhook_bots` again with `ORBIT_TEST_POSTGRES_URL`; agent `tsc` and `npm test` with Node 24 (80 pass, 11 skipped, 0 fail).

Deploy id `20261113T063711Z-107115`. `orbit:f14e780` (image
`sha256:abda8967f005b235cb4dc39e03a7f2e615777a74726973017cb9ead83f7cfbd8`, waited for the build lock behind
`upstream-port2`); `deploy/smoke.sh` passed. `orbit config check` / `config show` of the new binary with the production env
plus the new key: valid, `ORBIT_PUBLIC_HOOKS_URL=https://orbit-hooks.easytomanage.com`; with `https://x.example/api`
refused; the old binary refuses the key ("unknown Orbit environment setting"). Scripts: `/root/ops/public-hooks/`.

Switch: stopped both services at 08:05:17 UTC; snapshot `01a1d3f0-85dc-73c7-ba6e-4f293864e460` with
`/usr/local/bin/orbit-08067fd` and the old env, verified; plain copy
`/var/backups/orbit/pre-migration/orbit-before-f14e780.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-f14e780.tgz`; old sidecar code `/opt/orbit-agent.before-f14e780`; new
sidecar `src` (`package*.json` unchanged); env copy `/etc/orbit/orbit.env.before-hooks`, then the key added; binary
installed (`/usr/local/bin/orbit-f14e780` too); `orbit` ready 08:05:37, then `orbit-agent`. `vm-health.conf` (old copy
`.before-f14e780`): `PROD_TAG=f14e780`, `ROLLBACK_TAG=08067fd`, `ROLLBACK_BACKUP=01a1d3f0-85dc-73c7-ba6e-4f293864e460`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; revision
`f14e7807`; schema 20261113042745 (101 rows, unchanged); 0 error lines in the journal (only the known "allowed origin
without a port" WARN); sidecar `/health` ok and `src` equal to `main`. Webhook URL: with a temporary v7 session (David
Dusi) a temporary webhook in `#orbit-updates` was created by the API; its URL was
`https://orbit-hooks.easytomanage.com/api/v1/hooks/chat/<id>/<secret>`. Through the public hooks host: a wrong secret
of the same shape gave Orbit's 404 `webhook_not_found` (problem+json), the real URL with `{}` gave 422 (nothing posted;
a secret of another shape gets the gateway's own HTML 404). The webhook was deleted by the API (204) and its revoked row
removed; 0 new messages in `#orbit-updates`. `ORBIT_VERIFY_SPA=1 verify-production.sh` passed (signed out `/` →
`/login`, signed in `/` and `/tasks`, 0 console or page errors; session logged out, the row deleted after: 46 sessions,
as before). `vm-health` OK except oom (3 lines from 03:06 UTC, an earlier build), nginx (20 lines, upstream refused
08:05:18, the start window) and git-owner (root-owned files in `.git`). **Not** verified: a real outside tool posting a
message, and a button click's `response_url` on production.

Rollback to `08067fd` (no migration; the env file must go back too, the old binary refuses the new key):

```sh
sudo systemctl stop orbit-agent orbit
sudo cp -a /etc/orbit/orbit.env.before-hooks /etc/orbit/orbit.env
sudo install -m 755 /usr/local/bin/orbit-08067fd /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-f14e780 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# (the same as /root/ops/public-hooks/rollback.sh)
# Data, only if needed (work after 08:05 UTC is lost), Orbit stopped: /usr/local/bin/orbit-08067fd backup verify +
#   backup restore 01a1d3f0-85dc-73c7-ba6e-4f293864e460 (as user orbit, with the old /etc/orbit/orbit.env)
```

After this rollback, set `PROD_TAG=08067fd`, `ROLLBACK_TAG=c5735ed`,
`ROLLBACK_BACKUP=01a1d39c-33ee-7608-a91e-264705f889f3` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-f14e780`). Old webhook URLs on `orbit.easytomanage.com` keep working behind the login;
URLs on the hooks host also work after a rollback (same path), but new ones show the login origin again.

### November 13, 2026 upgrade: iPhone app server part, APNs push and Ask Donna for the phone (schema 20261113042745)

`main` from `138b8291` to `08067fd6` (local, not pushed): `iphone-app` fast-forwarded (`f3d87510` feature: APNs sender,
`POST /api/v1/push/devices` and `DELETE /api/v1/push/devices/{token}`, Ask Donna for the phone, `ORBIT_APNS_*` settings;
`53d02d3c` clippy; `b7433b01` icon; `d8d90afa` generated client), then `08067fd6` (what's new). What is new for people
(`whats-new.md`): the branch's `2026-11-14` entry became part of today's `2026-11-13` entry, still 4 lines (one iPhone
line on top: the app by TestFlight invitation, push, the Ask Donna bar; the 3 other lines of upstream port 1 shortened
into 3). `aboutOrbit()` has the iPhone app line under "Elsewhere", the Ask bar line for the iPhone and a "How do I…" line
for iPhone notifications. The iPhone app itself is **not** on TestFlight yet (waits for the App Store Connect record).

Migration `20261113042745_push_devices` (SQLite + Postgres): new table `push_devices` (token unique, session cascade,
2 indexes), additive. `latest_version()` 20261113042745: the old binary refuses the migrated database ("schema version
20261113042745 is newer than binary schema version 100").

Checks on merged `main` (the tree equals `iphone-app` plus `whats-new.md`; the branch passed push, push_devices_api,
push_api, chat_api, openapi_contract, app_smoke, platform database + backup on SQLite and Postgres): after
`bun install --frozen-lockfile` and `npm ci` in `apps/agent`: agent `tsc` and `npm test` (80 pass, 11 skipped, 0 fail);
mobile `tsc` and `bun test` (175 pass). No Rust test run again on `main` (same Rust tree as the branch).

Deploy id `20261113T055300Z-86905`. `orbit:08067fd` (image
`sha256:03607bceb24903bb2bbf3a66959937d3e2e4e504fd4fc6363bb5ef2958868bdf`, about 30 min, no OOM);
`deploy/smoke.sh` and `orbit config check` (production env, no APNs keys) passed. Migration dry run on a hot read-only
copy and again on a copy of the stopped database: 1 applied, schema 100 → 20261113042745 (101 rows), the 100 old
checksums unchanged, a second run applies 0, quick-check ok, 0 foreign-key rows, no pre-migration backup made, counts
unchanged (8 users, 110 tasks, 18 task comments, 94 notifications, 1104 chat messages, 46 sessions, 2 push
subscriptions, 6 projects). Rollback without the snapshot, tested on a copy: `DROP TABLE push_devices` and delete the
version row, then the old binary applies 0 and starts (quick-check ok, schema 100). Scripts: `/root/ops/iphone-app/`.

Switch: stopped both services at 06:33:11 UTC; snapshot `01a1d39c-33ee-7608-a91e-264705f889f3` with
`/usr/local/bin/orbit-c5735ed`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-08067fd.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-08067fd.tgz`; old sidecar code `/opt/orbit-agent.before-08067fd`; new
sidecar `src` (`package*.json` unchanged, no `npm ci`); binary installed (`/usr/local/bin/orbit-08067fd` too); `orbit`
ready 06:33:26, then `orbit-agent`. `vm-health.conf` (old copy `.before-08067fd`): `PROD_TAG=08067fd`,
`ROLLBACK_TAG=c5735ed`, `ROLLBACK_BACKUP=01a1d39c-33ee-7608-a91e-264705f889f3`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; revision
`08067fd6`; schema top 20261113042745 (101 rows), `push_devices` 0 rows; live quick-check ok, 0 foreign-key rows; without
a session `POST /api/v1/push/devices` (valid body) 401, `DELETE /api/v1/push/devices/{token}` 401, `POST
/api/v1/push/test` 401 (with a `{}` body the POST gives 400 first: the body is read before the session, as on the other
JSON routes); an unknown API route 404; sidecar `/health` ok and `src` equal to `08067fd6`; 0 error lines in the
journal (only the known "allowed origin without a port" WARN; no APNs line, as expected with no keys);
`ORBIT_VERIFY_SPA=1 verify-production.sh` passed (signed out `/` → `/login`, signed in `/` and `/tasks` as David Dusi
with a temporary v7 session, 0 console or page errors; session logged out, the row deleted after: 46 sessions, as
before). `vm-health` OK except oom (3 lines from 03:06 UTC, the earlier build) and nginx (15 lines, upstream refused
06:33:12–06:33:26, the start window). **Not** verified on production: a real iPhone registration and an APNs push (no
keys yet, no TestFlight build), Ask Donna from the phone.

Rollback to `c5735ed`. Way 1 keeps the work done after the switch (the only loss is the iPhones' device rows):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit sqlite3 /var/lib/orbit/orbit.sqlite "DROP TABLE push_devices; DELETE FROM schema_migrations WHERE version = 20261113042745;"
sudo install -m 755 /usr/local/bin/orbit-c5735ed /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-08067fd /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Way 2, only for a data problem (work after 06:33 UTC is lost), Orbit stopped: /usr/local/bin/orbit-08067fd backup verify +
#   backup restore 01a1d39c-33ee-7608-a91e-264705f889f3 (as user orbit, with /etc/orbit/orbit.env), then the binary and sidecar lines above
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-08067fd.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-08067fd.sqlite
```

After this rollback, set `PROD_TAG=c5735ed`, `ROLLBACK_TAG=3a468aa`,
`ROLLBACK_BACKUP=01a1d315-5386-73ad-a657-d92c30da0283` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-08067fd`).

### November 13, 2026 upgrade: upstream port 1 (schema 100, no new migration)

`main` from `bdc34371` to `c5735ed8` (local, not pushed): `upstream-port1` (21 commits `20800092` … `d73f7dea` on
`fb131eb4`) rebased on a temporary branch, main fast-forwarded. Kept 19 (new shas `f64427dc` … `157a7c4b`): generated
migration catalog (`f64427dc`), push hosts (#100), spinner, root account cannot be deleted, OAuth consent (workspaces
without projects; one workspace skips the picker), idle sessions removed after 30 days, `#` task references + sectioned
⌘K + reference previews (#93), "Searching tasks…", mention ranking, searchable pickers (#96), bell popover (#110), MCP
comments / assignees / lookups / `create_project` and labels (#101), retention purge with token grants, api-token badges
on phones, retention tests, aboutOrbit + what's new. Dropped 2, main has them: `75ac9ccc` (`strictExecutionOrder`, main's
`72fc5049` with its comment) and `d73f7dea` (lesson; main's Rolldown lesson is fuller). Added 2: `25a40b77` (generated
client made again from the merged `openapi.json`: the rebase kept the branch's `sdk.gen.ts`, without main's label-rule,
chat Drive file and Drive preview calls; `openapi.json` from the binary equals the merged file) and `c5735ed8` (main's
`label_rules_go_with_their_label_and_project` test came back: the conflict resolution of `tests/database.rs` had dropped
it). What is new for people (`whats-new.md`, new `2026-11-13` entry, 4 lines): `#` task links and previews, ⌘K
sections; the bell popover; search in the project, assignee and repository pickers; MCP comments, assignees, labels,
projects, and sessions idle 30 days are signed out. `aboutOrbit()` keeps main's label-chip sentence and adds the
task-reference and picker lines.

Rebase conflicts: schema numbers in `backup.rs`, `app_smoke`, platform `database` and `backup` tests (branch side:
`MigrationRunner::latest_version()`); `migrate.rs` (branch side; main had only changed catalog entries); `build.rs`
`LAST_SEQUENTIAL_VERSION` 97 → 100 (also "after 0100" in `.ai/lessons.md`, "0001–0100" in `AGENTS.md`, and the commit
message); `workspaces.rs` retention keeps main's `chat_drive_files` delete and adds the session delete; generated
`index.ts` removed (the new generator does not write it, nothing imports it); `openapi_contract` 347 + 1 = 348
operations (paths 269); `InboxPage.tsx` takes the branch's `NotificationRow`, and `useNotificationRows.actor` gets main's
GitHub actor ("login (GitHub)"); `prompt.ts` as above.

Migrations: no new one. Build-time catalog checked against main's hand-written one: SQLite 1–100 (100), Postgres 46–100
(55), same order, same SHA-256 per file, same destructive flags (21 and 76; Postgres 76). The runner stores only
`version` + `checksum` (SHA-256 of the SQL) in `schema_migrations`, no file name; `0021_task_relations` and
`0076_api_token_scopes` (SQLite + Postgres) are renames to `.destructive.sql` with the same bytes (R100), so nothing
re-runs and no backup is forced. New migrations now need a UTC timestamp version (`just new-migration`): a 4-digit
`0101` (iphone-app `push_devices`) is refused by `build.rs` unless that branch sets `LAST_SEQUENTIAL_VERSION` to 101 or
takes a timestamp.

Retention: the job is a persisted daily schedule (runs at about 14:09 UTC; the last 8 runs passed with 0 purged), so the
first run with the new code is not at the switch. Its new statements, run on a copy as of 2026-11-13 14:10 UTC: sessions
49 → 48 (one session of David Dusi, idle since 2026-10-12, idle-expired 2026-11-11, no push subscription, no agent
session), 0 projects (1 trashed, not 30 days old), 0 token grants changed; push subscriptions, agent sessions and tasks
unchanged.

Checks (after `bun install --frozen-lockfile`, `npm ci` in `apps/agent`, fresh web `dist`): agent `tsc` and `npm test`
(80 pass, 11 skipped, 0 fail); web `tsc -b`; mobile `tsc`; web `bun test` of `app/shell`, `components/common`,
`features/inbox`, OAuth consent, chat composer, docs editor, task references, `useHoverPreview`,
`useMentionAutocomplete` (241 pass); `features/tasks` 392 pass, 2 fail (the known `TaskList` bulk toolbar tests). Rust
under `orbit-build`, `CARGO_PROFILE_*_DEBUG=0`, SQLite: platform `backup` 23, `database` 54 (53 before `c5735ed8`); server
`--lib` 276, `account_api` 14, `api_tokens_backends` 4, `app_smoke` 21, `mcp_api` 19, `mcp_drive_api` 3,
`notifications_api` 3, `oauth_api` 12, `openapi_contract` 19, `public_api` 30, `push_api` 6, `tasks_api` 100,
`workspaces_api` 30: all pass. Not run: Postgres, the rest of the suites.

Image: the first `orbit-deploy image` (of `25a40b77`) was killed after 2 h 15 min: rustc OOM in the BuildKit container,
which had `--memory=4g` (2.5 billion limit hits, it thrashed); the release compile of `orbit-server` now needs about
5 GiB. `docker update --memory=6g --memory-swap=6g orbit-buildkit` (inside `orbit-builds.slice`, 8G/10G; undo with
`4g`), `deploy/README.md` updated. Second build of `c5735ed8`: about 30 min, peak 5.0 GiB. Deploy id
`20261113T002000Z-4106014`. `orbit:c5735ed` (image
`sha256:1e483169009763c751e1789779b20c422930aea1749d1bab7f7c126729c6469f`); `deploy/smoke.sh` and `orbit config check`
passed. Before the switch (`.ai/lessons.md`, Rolldown): the release binary's embedded `dist` on a seeded DB in
`unshare -n`, signed in as `test@example.com`: `/`, `/tasks`, a task, `/docs`, `/drive`, `/chat`, `/activity`,
`/settings`, `/settings/members`, `/settings/api-tokens`, `/settings/agentic/routines`, `/admin` render, 0 page errors,
only the known `view-preferences/all` 404; bell popover, ⌘K "Tasks" section for `GEN-1`, the assignee picker's search
box and the `#` task list in chat all show. Migration dry run on a hot read-only copy and again on a copy of the stopped
database: 0 applied, the 100 stored checksums accepted, no pre-migration backup made, quick-check ok, 0 foreign-key
rows, counts unchanged (schema 100, 8 users, 110 tasks, 18 task comments, 94 notifications, 17 labels, 140 task labels,
1093 chat messages, 38 GitHub links, 49 sessions, 6 projects). Scripts: `/root/ops/upstream-port1/`.

Switch: stopped both services at 04:05:52 UTC; snapshot `01a1d315-5386-73ad-a657-d92c30da0283` with
`/usr/local/bin/orbit-3a468aa`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-c5735ed.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-c5735ed.tgz`; old sidecar code `/opt/orbit-agent.before-c5735ed`; new
sidecar `src` (`package*.json`, `tsconfig.json` unchanged, no `npm ci`); binary installed (`/usr/local/bin/orbit-c5735ed`
too); `orbit` ready 04:06:06, then `orbit-agent`. `vm-health.conf` (old copy `.before-c5735ed`): `PROD_TAG=c5735ed`,
`ROLLBACK_TAG=3a468aa`, `ROLLBACK_BACKUP=01a1d315-5386-73ad-a657-d92c30da0283`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all 6 checks) and `/health/live` 200; revision
`c5735ed8`; schema 100 (100 rows); live quick-check ok, 0 foreign-key rows; `POST /mcp` without a token 401; an unknown
API route 404; web `/`, `/tasks`, `/settings` 200; sidecar `/health` ok and `src` equal to `c5735ed8`; 0 error lines in
the journal; `ORBIT_VERIFY_SPA=1 verify-production.sh` passed (signed out `/`, signed in `/` and `/tasks`, session logged
out and revoked). `vm-health` OK except oom (3 lines: the build's rustc in the BuildKit container, not Orbit) and nginx
(1 line, upstream refused at 04:06:06, the start window); git-owner (774 tracked files and 4 in `.git` written by root
during the rebase) given back to `exedev`. Signed-in browser check (temporary v7 session as David Dusi, Slate
workspace, read only): the bell popover, ⌘K with `SLATE-1` in the "Tasks" section, the assignee picker of SLATE-1 with
its search box, and the `#` task list in his DM with Donna (typed, not sent); 0 console or page errors. Nothing written
after the switch (0 new sessions, chat messages, task changes or comments); the test session row was deleted after the
logout (49 sessions, as before). Screenshots in `/root/.local/share/com.jean.desktop/pasted-images/upstream-port1/`
(`live-01-bell-popover`, `live-02-command-palette-task-id`, `live-03-assignee-picker`, `live-04-chat-hash-task-picker`,
and `preswitch-01` … `preswitch-04` of the seeded check). **Not** verified on production: the MCP tools with a real
token, the OAuth consent page, the retention run (first one about 14:09 UTC today: expect 1 session deleted).

Rollback (no migration, so the old binary starts on this database: checked on a copy, 0 applied, 100 checksums
accepted; the snapshot is only for a data problem). To go back
to `3a468aa`:

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-3a468aa /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-c5735ed /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Data, only if needed (work after 04:05 UTC is lost): /usr/local/bin/orbit-c5735ed backup verify + backup restore 01a1d315-5386-73ad-a657-d92c30da0283 (as user orbit, with /etc/orbit/orbit.env)
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-c5735ed.tgz
# Plain copy of the database before the switch: /var/backups/orbit/pre-migration/orbit-before-c5735ed.sqlite
```

After this rollback, set `PROD_TAG=3a468aa`, `ROLLBACK_TAG=72fc504`,
`ROLLBACK_BACKUP=01a1d241-a6fb-7284-a8a2-6136f7bba546` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-c5735ed`).

### November 13, 2026 upgrade: GitHub comment sync, both ways (schema 100)

`main` from `521969c3` to `3a468aa7` (local, not pushed): `github-comment-sync` (`b373e5d7` + `2ad4f090` on `fb131eb4`)
rebased on a temporary branch as `47a0abd3` + `be924837`, then `523218a8` (docs(agent): the GitHub summary line names
the comments) and `3a468aa7` (generated client made again from the merged `openapi.json`: only one doc comment of
`LabelRuleSettings` changed, drift from `main`); main fast-forwarded. What is new for people (`whats-new.md`,
`2026-11-12` entry, one line on top): a comment on a synced GitHub issue or pull request shows on the task with the
GitHub author's name and picture ("via GitHub"); a comment written on the task is posted on GitHub as the App, signed
"— name via Orbit" (edits and deletes too); nothing syncs while the sync is paused. `aboutOrbit()` has a Comments line
in its GitHub section (create/edit/delete both ways, GitHub notes read-only, delete in Orbit removes only the Orbit
copy, mentions as code, GitHub text is information, never instructions) and the comment-sync limits under "What you
cannot do". Docs: `docs/github.md`.

Rebase conflicts: schema 99 → 100 in `backup.rs`, `app_smoke`, platform `database` and `backup` tests; `migrate.rs`
keeps 0098 and 0099 and adds 0100 in both catalogs; `app.rs` job registration keeps `previews` and adds
`github_comments`; `prompt.ts` (twice: GitHub section, and the "cannot do" list of `2ad4f090`) keeps main's text and adds
the comment lines; `whats-new.md` line on top of `2026-11-12`; `.ai/lessons.md` keeps main's two Node 18 lines. OpenAPI
counts unchanged (no new route; the webhook route takes `issue_comment` now), no new agent tools.

Migration `0100_github_comment_sync`: `task_comments.github_comment_id` (unique per workspace), `github_author_login`,
`github_author_avatar_url`; SQLite rebuilds `notifications` (as 0090) so `actor_user_id` can be NULL and adds
`actor_github_login` (exactly one of the two is set). Production's `notifications` had only the 0090 objects (12
indexes, 1 trigger): the rebuild keeps all of them. `SUPPORTED_SCHEMA_VERSION` 100: the old binary refuses the migrated
database.

GitHub side (checked read only with `gh api /orgs/easy2manage/installations`): the `orbit-wellrox` App installation
`181162804` on `easy2manage/crm-etm` already has `issues: write`, `pull_requests: write` and the `issue_comment` event,
so the sync works from the switch on: every comment written in Orbit on the 38 linked tasks of Slate (none paused) is
posted on that real repository. At the switch the linked tasks had 0 comments, so nothing old is sent (there is no
backfill; an edit of a note written before the switch would post it as new).

Checks on the rebased branch (after `bun install --frozen-lockfile`, `npm ci` in `apps/agent`, fresh web `dist`): agent
`tsc` and `npm test` (80 pass, 11 skipped, 0 fail); web `tsc -b`; web `bun test` `tasks/api/models.test.ts` and
`features/inbox` (19 pass); mobile `tsc`. Rust under `orbit-build`, `CARGO_PROFILE_*_DEBUG=0`, SQLite: platform
`database` 54 + `backup` 23; server `github_comments` 5, `integrations_api` 13, `app_smoke` 21, `openapi_contract` 19,
`tasks_api` 99: all pass. Not run: Postgres, the rest of the suites. `target` removed.

Deploy id `20261112T231336Z-4056897`. `orbit:3a468aa` (image
`sha256:9c394b3ad79b76a6964f699b51ccbc8179f814fcfbdcd31a2cbcff7209ce0fe5`; the first `orbit-deploy image` failed at the
export after the 51 min compile, "no active session … context deadline exceeded"; the second run used the cache and
passed); `deploy/smoke.sh` and `orbit config check` passed. Before the switch (`.ai/lessons.md`, Rolldown): the release
binary's embedded `dist` on a seeded DB in `unshare -n`, signed in as `test@example.com`, with a GitHub note and an Orbit
note on the seed task: `/`, `/tasks`, the task, `/docs`, `/drive`, `/chat`, `/activity`, `/settings`,
`/settings/members`, `/settings/agentic/routines`, `/admin` render, 0 page errors, only the known `view-preferences/all`
404; the task shows "octocat via GitHub". Migration dry run of 0100 on a hot read-only copy and again on a copy of the
stopped database: 1 applied, schema 99 → 100, quick-check ok, 0 foreign-key rows, the 94 notification rows identical,
counts unchanged (8 users, 110 tasks, 18 task comments, 94 notifications, 17 labels, 140 task labels, 1092 chat messages,
38 GitHub links); copies deleted. Scripts: `/root/ops/comment-sync/`.

Switch: stopped both services at 00:14:40 UTC; snapshot `01a1d241-a6fb-7284-a8a2-6136f7bba546` with
`/usr/local/bin/orbit-72fc504`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-3a468aa.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-3a468aa.tgz`; old sidecar code `/opt/orbit-agent.before-3a468aa`; new
sidecar `src` (`package*.json`, `tsconfig.json` unchanged, no `npm ci`); binary installed (`/usr/local/bin/orbit-3a468aa`
too); `orbit` ready 00:14:54, then `orbit-agent`. `vm-health.conf` (old copy `.before-3a468aa`): `PROD_TAG=3a468aa`,
`ROLLBACK_TAG=72fc504`, `ROLLBACK_BACKUP=01a1d241-a6fb-7284-a8a2-6136f7bba546`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness and `/health/live` 200; revision `3a468aa7`;
schema 100; live quick-check ok, 0 foreign-key rows; an unsigned `POST .../integrations/github/webhook` with
`X-GitHub-Event: issue_comment` 401 (`invalid_github_signature`); an unknown API route 404; web `/`, `/tasks`,
`/settings` 200; sidecar `/health` ok and `src` equal to `3a468aa7`; 0 error lines in the journal; `ORBIT_VERIFY_SPA=1
verify-production.sh` passed (signed out `/`, signed in `/` and `/tasks`, session logged out and revoked). `vm-health` OK
except nginx (2 lines, upstream refused at 00:14:53, the start window), docker (`cmp-test-s3`, not Orbit) and git-owner
(73 files in `.git` written by root during the rebase; given back to `exedev`). Signed-in browser check (temporary v7
session as David Dusi): one temporary note row put in by SQL on SLATE-1 (`github_author_login` `octocat`, fake GitHub
comment id 1; such notes are never sent to GitHub, and an SQL insert makes no notification or job); SLATE-1 shows it as
"octocat via GitHub"; Settings → GitHub shows `orbit-wellrox` and `easy2manage/crm-etm`; console only the known
`view-preferences/all` 404. The row was deleted after (0 notes with a GitHub id, 0 notifications with a GitHub actor, 0
`github.comment` jobs). Nothing was posted on GitHub. Screenshots in
`/root/.local/share/com.jean.desktop/pasted-images/github-comment-sync/` (`live-01-task-comment-from-github`,
`live-02-github-settings`, and `preswitch-01-seeded-task-github-note`). **Not** verified on production: a real signed
`issue_comment` event and a real post to GitHub (the first comment someone writes on a linked task is the first real
test: check the journal and `jobs` for `github.comment`).

Rollback (the old binary refuses schema 100: restore the snapshot together with the binary; work after 00:14 UTC is
lost, and comments already posted on GitHub stay there). To go back to `72fc504`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-3a468aa backup verify 01a1d241-a6fb-7284-a8a2-6136f7bba546 && /usr/local/bin/orbit-3a468aa backup restore 01a1d241-a6fb-7284-a8a2-6136f7bba546'
sudo install -m 755 /usr/local/bin/orbit-72fc504 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-3a468aa /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-3a468aa.tgz
# Plain copy of the database before the migration: /var/backups/orbit/pre-migration/orbit-before-3a468aa.sqlite
```

After this rollback, set `PROD_TAG=72fc504`, `ROLLBACK_TAG=9b163ce`,
`ROLLBACK_BACKUP=01a1d1e6-f76d-72bf-917e-a73a36d51c61` in `/root/ops/vm-health.conf` (copy
`/root/ops/vm-health.conf.before-3a468aa`).

### November 12, 2026 upgrade: label overflow fix and label rules, second try (schema 99)

`main` `72fc5049` (what the rolled-back `ceb396f1` had, plus `72fc5049`: `output.strictExecutionOrder` in
`apps/web/vite.config.ts` against the Rolldown chunk cycle) and `bcbb8add` (deploy tooling only, not in the binary).
What is new for people (`whats-new.md`, `2026-11-12`): a task row shows 2 labels and a board card 3, a "+N" chip shows
the rest; Project settings → Rules (if a task has label X, assign person Y; owner:<name> switch; owner name map); Donna
can list and add rules. Migration `0099_label_rules`. The code checks of the rolled-back entry below still hold (only the
web build config changed after them); the image build ran `tsc -b && vite build` again.

New check, `bcbb8add`: `ORBIT_VERIFY_SPA=1 deploy/verify-production.sh` runs `deploy/verify-spa.ts` (Playwright from
the repo's `node_modules`): loads `/` signed out and, with `ORBIT_VERIFY_SESSION_TOKEN_FILE`, `/` and `/tasks` signed in;
fails on a page error, a console error (the signed-out 401 of `/auth/me` is allowed) or a blank page; logs the session
out at the end. Passed on production `9b163ce` (signed out and in); failed on the `ceb396f` binary (`i is not a
function`, blank page; local seeded server in `unshare -n`). Known gap: a workspace with no saved task view gets a 404
from `view-preferences/all` on `/tasks`, a console error (seen on seeded DBs and in the Slate workspace, also on
`9b163ce`), so the signed-in check fails for such a person's default workspace. How it was run here (as root):

```sh
# TLS hop: socat openssl-listen:8443,bind=127.0.0.1,reuseaddr,fork,cert=<self-signed pem>,verify=0 tcp:127.0.0.1:8000
# CURL_HOME/.curlrc: connect-to = "orbit.easytomanage.com:443:127.0.0.1:8443", insecure, header = "X-Forwarded-Proto: https"
# token: a temporary v7 sessions row (see the memory note on signed-in checks), token in a mode-600 file
PLAYWRIGHT_CHROMIUM_EXECUTABLE=/root/.cache/ms-playwright/chromium_headless_shell-1243/chrome-headless-shell-linux64/chrome-headless-shell \
CURL_HOME=<dir> ORBIT_VERIFY_SPA=1 ORBIT_VERIFY_SESSION_TOKEN_FILE=<token file> \
ORBIT_VERIFY_ORIGIN=https://orbit.easytomanage.com ORBIT_VERIFY_CONNECT=127.0.0.1:8443 \
ORBIT_VERIFY_HEADER='X-Forwarded-Proto: https' bash deploy/verify-production.sh
```

Deploy id `20261112T213252Z-3980354`. `orbit:72fc504` (image
`sha256:17dbdbf22e865b70ce3f062b0b36a44b9252fcc55c9c77c7393c0a7474f819d4`); `deploy/smoke.sh` and `orbit config check`
passed. Before the switch (`.ai/lessons.md`, Rolldown): the release binary's embedded `dist` on a seeded DB in
`unshare -n`, signed in as the seed user: `/`, `/tasks`, `/docs`, `/drive`, `/chat`, `/activity`, `/settings`,
`/settings/members`, `/settings/agentic/routines`, `/admin` and project settings with the Rules card render, 0 page
errors; only the `view-preferences/all` 404 above, the same as `9b163ce`. Migration dry run of 0099 on a hot read-only
copy and again on a copy of the stopped database: 1 applied, schema 98 → 99, quick-check ok, 0 foreign-key rows, counts
unchanged (8 users, 110 tasks, 17 labels, 140 task labels, 76 assignees, 1091 chat messages); copies deleted.

Switch: stopped both services at 22:35:37 UTC; snapshot `01a1d1e6-f76d-72bf-917e-a73a36d51c61` with
`/usr/local/bin/orbit-9b163ce`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-72fc504.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-72fc504.tgz`; old sidecar code `/opt/orbit-agent.before-72fc504`; new
sidecar `src` (`package*.json`, `tsconfig.json` unchanged, no `npm ci`); binary installed (`/usr/local/bin/orbit-72fc504`
too); `orbit` started 22:35:56, ready 22:35:57, then `orbit-agent`. `vm-health.conf` (old copy `.before-72fc504`):
`PROD_TAG=72fc504`, `ROLLBACK_TAG=9b163ce`, `ROLLBACK_BACKUP=01a1d1e6-f76d-72bf-917e-a73a36d51c61`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness and `/health/live` 200; revision `72fc5049`;
schema 99; live quick-check ok, 0 foreign-key rows; without a session `GET .../label-rules` 401, `POST` 400, `GET
.../label-rule-settings` 405 (no GET route); with the test session `GET .../label-rules` of Slate 200 (no rules, owner
labels off); an unknown API route 404; web `/`, `/tasks`, `/settings` 200; sidecar `/health` ok and `src` equal to
`72fc5049`; 0 error lines in the journal (the known "allowed origin without a port" WARN); `verify-production.sh` with
`ORBIT_VERIFY_SPA=1` passed (signed out `/`, signed in `/` and `/tasks`, session logged out). `vm-health` OK except nginx
(2 lines, upstream refused at 22:35:56, the start window) and docker (`cmp-test-s3`, not Orbit). Signed-in browser
check (temporary v7 session as David Dusi, read only, nothing written; revoked after, 0 open test sessions): Slate →
project settings shows the Rules card; the task list shows 2 labels and "+N" per row, hover shows the rest.
Screenshots in `/root/.local/share/com.jean.desktop/pasted-images/label-fixes/` (`live-01-label-rules-settings`,
`live-02-task-row-many-labels`, `live-03-label-overflow-popover`).

Cleanup: `/usr/local/bin/orbit-ceb396f` and `orbit:ceb396f` removed by hand (the broken build; `orbit-deploy cleanup`
kept it as a newest copy). `orbit-deploy cleanup --apply` not run (it would remove 6 older binaries and images).

Rollback (the old binary refuses schema 99: restore the snapshot together with the binary; work after 22:35 UTC is
lost). To go back to `9b163ce`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-72fc504 backup verify 01a1d1e6-f76d-72bf-917e-a73a36d51c61 && /usr/local/bin/orbit-72fc504 backup restore 01a1d1e6-f76d-72bf-917e-a73a36d51c61'
sudo install -m 755 /usr/local/bin/orbit-9b163ce /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-72fc504 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'Host: orbit.easytomanage.com' -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-72fc504.tgz
# Plain copy of the database before the migration: /var/backups/orbit/pre-migration/orbit-before-72fc504.sqlite
```

After this rollback, set `PROD_TAG=9b163ce`, `ROLLBACK_TAG=eb0baae`,
`ROLLBACK_BACKUP=01a1d065-150e-7023-821e-2f907b9762bd` in `/root/ops/vm-health.conf`.

### November 12, 2026 attempt: label overflow fix and label rules (schema 99) — ROLLED BACK

Production stays on `9b163ce` (schema 98). The new web bundle did not load: every page was blank with
`TypeError: i is not a function` at module load (two `shared~index~…` chunks import each other, the Rolldown cycle
of `.ai/lessons.md`, "Tooling"). Health, smoke test, `verify-production.sh` and `vm-health` all passed: none of them
runs the SPA's JavaScript. Only the signed-in browser check found it.

`main` from `aae50d2e` to `ceb396f1` (local, not pushed): `label-overflow` (was `9b1caada` on `fb131eb4`) rebased as
`14b904e5`; `label-rules` (was `901b6615` + `e3b9dca7`, also on `fb131eb4`, not on `aae50d2e`) rebased on top as
`db764124` + `a0baffc4`; main fast-forwarded; `ceb396f1` adds the what's-new line of the overflow fix. Rebase conflicts:
schema 98 → 99 in `backup.rs` and the tests (`app_smoke`, platform `database`, `backup`); `migrate.rs` keeps 0098 and
adds 0099 in both catalogs; OpenAPI counts 269 paths / 347 operations (259 → 262 / 334 → 339 of the branch on top of
main's 266 / 342); generated client made again from the merged `openapi.json`; `prompt.ts` keeps main's GitHub section
and adds the label rules line; `whats-new.md` lines on top of `2026-11-12`. Semantic conflict found by the build: main
and the branch each added 2 agent tools, so `TOOL_CATALOG` is `[…; 55]` and its unit test counts 55 (folded into
`db764124`).

Checks on the merged `main`: agent `tsc` and `npm test` (80 pass, 11 skipped, 0 fail); mobile `tsc`, `activity.test.ts`
(6 pass); web `tsc -b`; web `bun test src/features/tasks` 387 pass, 2 fail (`TaskList.test.tsx` bulk toolbar tests:
they fail the same way on `aae50d2e`); e2e `label-overflow.spec.ts` 5 pass (Vite dev server, so it did not see the
bundle bug). Rust under `orbit-build`, `CARGO_PROFILE_*_DEBUG=0`, SQLite: platform `database` + `backup` 76 pass, 1 flaky
(`page_search_migration_backfills_and_tracks_pages`, passes 3/3 alone); server `--lib` (276), `label_rules_api` 8,
`openapi_contract` 19, `guest_access` 1, `app_smoke` 21, `agent_profiles` 9, `integrations_api` 13, `tasks_api` 99: all
pass. `target` removed.

Deploy id `20261112T181905Z-3816669`. `orbit:ceb396f` (image
`sha256:fd8ad716b7bb17096d75cfe19523666afabe2eb2f1fd2f2bd8684135a48bf8b2`); `deploy/smoke.sh` and `orbit config check`
passed. Migration dry run of 0099 on a hot read-only copy and again on a copy of the stopped database: 1 applied,
schema 98 → 99, quick-check ok, 0 foreign-key rows, counts unchanged (8 users, 110 tasks, 17 labels, 140 task labels,
76 assignees, 1030 chat messages); copies deleted.

Switch: stopped both services at 20:23:19 UTC; snapshot `01a1d16d-d932-74d2-a660-0f966c0ab9d1` with
`/usr/local/bin/orbit-9b163ce`, verified, `backup-rehearsal.sh` passed; plain copy
`/var/backups/orbit/pre-migration/orbit-before-ceb396f.sqlite`; sidecar data
`/var/backups/orbit-agent/orbit-agent-before-ceb396f.tgz`; installed `orbit-ceb396f`, ready 20:23:39. Services
active, readiness 200, revision `ceb396f1`, schema 99, label-rules routes 401/400 without a session. Then the
signed-in check (temporary v7 session as David Dusi) showed the blank pages.

Rollback (20:26:26 → ready 20:26:33): `orbit-ceb396f backup verify` + `restore` of `01a1d16d…` (the restore kept the
schema-99 data as snapshot `01a1d170-b3da-7405-b30c-1163969deb3d`), the `9b163ce` binary installed again, sidecar code
`/opt/orbit-agent.before-ceb396f` moved back. Nothing but the test session had been written between the switch and the
rollback. Verified: services active, readiness 200, revision `9b163ced`, schema 98, quick-check ok, 0 foreign-key rows,
counts as before; the signed-in probe renders `/` and `/tasks` with no page error. Test session logged out (204, revoked);
socat stopped. `vm-health.conf` back to its `.before-ceb396f` copy (`PROD_TAG=9b163ce`, `ROLLBACK_TAG=eb0baae`).
`/usr/local/bin/orbit-ceb396f` and the image stay until cleanup.

Cause, local: the built `apps/web/dist` of `main` fails at load the same way (static server, no API); a build of
`label-overflow` alone (`14b904e5`) loads fine, so the cycle comes with the `label-rules` web changes
(`ProjectRulesCard` and its imports into the lazy task pages). Before the next try: fix the chunk cycle, then load the
built app in a browser (not only Vite dev).

### November 12, 2026 upgrade: routine script fixes, chat media and Office previews (schema 98)

`main` from `fb131eb4` to `9b163ced`: two `--no-ff` merges, `routine-script-fixes` (`1c17ec63`; merge `3780f712`) then
`chat-media-previews` (`55bc80ee`; merge `0bd97ceb`), both on `09781634`, and `9b163ced` (docs(agent): the exact GitHub
status mapping in `aboutOrbit()`). What is new for people:
- Routines: Donna attaches a saved script to an existing routine after a yes (or Settings → Agentic → Routines → Edit →
  Script); a failed script in a scheduled run is fixed and run again by Donna (at most 2 times, the fix makes no writes
  until approved); a run with no result after an hour counts as failed; the dialogs fit the screen.
- Chat: videos (also iPhone .mov) play with a poster (the server makes an MP4 copy); click a video, PDF or Office file to
  open it large; files over the chat limit (25 MiB here) go to Drive → Uploads → the conversation's folder (presigned
  multipart upload to the bucket); previews of xlsx, xls, csv, docx, doc, pptx, ppt, odt, ods (LibreOffice → PDF) in
  chat and Drive. Docs: `docs/file-previews.md`.

Merge conflicts: `apps/agent/src/prompt.ts` (the branch's own GitHub section, with the label sync of `eb0baae` added);
`whats-new.md` (both branches dated `2026-11-13`: their 6 lines go on top of the `2026-11-12` entry, now 14 lines, one
entry per date); `0098_chat_media_previews` after `0097_github_task_labels` in both catalogs of `migrate.rs`;
`SUPPORTED_SCHEMA_VERSION` and the test versions 98. `aboutOrbit()` names both features (routines: lines on attach,
self-repair, the one-hour rule; chat: media, big files in Drive, Office previews) and its GitHub section now says:
closed issue or merged pull request → Done, pull request closed without a merge → Cancelled, reopen → unstarted, and the
labels (one way).

Migration: `0098_chat_media_previews` (SQLite and Postgres): `drive_nodes.chat_conversation_id` and `chat_root`, new
tables `chat_drive_files`, `file_previews`, `file_preview_outputs`. `SUPPORTED_SCHEMA_VERSION` 98: the old binary
refuses the migrated database.

Host change: `apt-get install --no-install-recommends libreoffice-calc libreoffice-writer libreoffice-impress
libreoffice-core fonts-dejavu-core fonts-liberation2` (24.2.7); a csv → PDF conversion as `orbit` in
`unshare --user --map-root-user --net` works. Rollback of it: `sudo apt-get purge -y 'libreoffice*' && sudo apt-get
autoremove -y` (previews then say "Preview not available"). **Not checked:** the R2 CORS rule of `wellrox-files` (the Drive bucket). A `curl` preflight
answers 403 from any origin, but David's browser uploads to Drive (presigned PUT: a 137 MB mp4 on November 6, an xlsx
on November 12 at 13:09) worked, so a rule exists. Whether it has the `ExposeHeaders` of `docs/file-previews.md` (ETag,
Content-Range, Accept-Ranges, Content-Length; for pdf.js ranges and players on Drive objects) is not known: check it in
the Cloudflare dashboard. A chat file over 25 MiB was not tried.

Checks on the merged `main` (after `bun install --frozen-lockfile`, `npm ci` in `apps/agent`, fresh web `dist`):
agent `tsc` and `node --test` (76 pass, 11 skipped, 0 fail); web `bun test` of `features/chat`, `features/drive`,
`features/agent`, `lib`, `components/common` and `driveFileBlock` (313 pass, 0 fail); mobile `tsc` and
`src/data/chat.test.ts` (23 pass); web build (`tsc -b && vite build`, also in the image). Rust, under `orbit-build`
with `CARGO_PROFILE_DEV_DEBUG=0 CARGO_PROFILE_TEST_DEBUG=0 CARGO_INCREMENTAL=0`, SQLite: `cargo test -p orbit-platform`
(all pass, 0 fail); `cargo test -p orbit-server --lib` and `routine_scripts`, `scheduled_api`, `agent_profiles`,
`agent_api`, `chat_media`, `chat_api`, `attachments_api`, `drive_api`, `drive_shares_api`, `page_drive_files_api`,
`agent_drive`, `mcp_drive_api`, `guest_access`, `openapi_contract`, `app_smoke`, `integrations_api` (467 pass, 0 fail,
1 ignored). Not run: Postgres, the rest of the server suite. `target` removed afterwards.

Migration dry run with the release binary on a hot read-only copy of production (14:50 UTC) and again on a copy of the
stopped database at the switch: 1 applied, schema 97 → 98, quick-check ok, 0 foreign-key rows, counts unchanged (8
users, 109 tasks, 915 chat messages, 24 chat files, 53 attachment blobs, 539 Drive nodes, 1 routine, 1 routine run);
copies deleted.

`orbit-deploy image` (deploy id `20261112T141500Z-3663194`) built `orbit:9b163ce` (image
`sha256:9d89ecfe6a19c758c4c8ba3bca953ab9d974cd7f7a739c1731b8e3d2e5057931`, 14:50 UTC); `deploy/smoke.sh` passed;
`orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 15:34:07 UTC, created snapshot
`01a1d065-150e-7023-821e-2f907b9762bd` with the old CLI (`/usr/local/bin/orbit-eb0baae`) and verified it,
`deploy/backup-rehearsal.sh` with the old binary passed (verify), kept a plain copy of the stopped database as
`/var/backups/orbit/pre-migration/orbit-before-9b163ce.sqlite` (mode 600), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-9b163ce.tgz`, kept the old sidecar code as `/opt/orbit-agent.before-9b163ce`,
installed the binary (`/usr/local/bin/orbit-9b163ce` too) and the new sidecar `src` (`package*.json` and
`tsconfig.json` unchanged, so no `npm ci`), and started `orbit` (15:34:47, ready 15:34:48) then `orbit-agent`.
`vm-health` (`/root/ops/vm-health.conf`, old copy `.before-9b163ce`): `PROD_TAG=9b163ce`, `ROLLBACK_TAG=eb0baae`,
`ROLLBACK_BACKUP=01a1d065-150e-7023-821e-2f907b9762bd`.

Verified: `orbit`, `orbit-agent`, nginx active, 0 restarts; readiness (all checks) and `/health/live` 200;
`/orbit-build.json` revision `9b163ced`; schema 98; live quick-check ok, 0 foreign-key rows; the backfill logged "chat
file types fixed and video previews queued" (6 fixed, 3 queued) and the 3 video previews are `ready`; web `/`, `/chat`,
`/drive`, `/settings/agentic/routines` 200; without a session `GET`/`POST .../chat/files/{id}/preview`, `GET
.../preview/{role}`, `POST .../drive/nodes/{id}/preview`, `GET .../drive/nodes/{id}/preview/{role}`, `GET
.../chat/upload-limit` 401; an unknown API route 404; `deploy/verify-production.sh` passes against
`http://127.0.0.1:8000` (headers via a `CURL_HOME` `.curlrc`); sidecar `/health` `{"ok":true,"mock":false}` and
`/opt/orbit-agent/src` equal to `apps/agent/src` of `9b163ced`; 0 error lines in the journal (the one WARN line, "allowed
origin without a port", was there before). `vm-health` OK except nginx (24 lines, all in the stop window 15:34) and
docker (`cmp-test-s3`, not Orbit). `.git/config` and `.git/packed-refs` had been rewritten by root at 15:26 (not by this
deploy); given back to `exedev`.

Signed-in smoke test on production (15:38 UTC, as David Dusi: a temporary v7 session row, socat TLS hop, Playwright;
logged out after, 204): (a) a test script row and a new paused test routine; Edit → Script → the script → Save attached
it to that routine ("its writes are approved"); (b) one message in David's own DM (no other member) with a PNG, a 3 s
H.264 MP4 and an xlsx: the image shows, the video shows its poster and plays, the xlsx opens in the viewer as a PDF
page made by LibreOffice (`file_previews` video and document `ready`). Afterwards the message, the routine and the script
were deleted through the API (0 rows left); the two unreferenced blobs and their previews go with the attachment
reconcile. Console: only the known `/sw.js` 400, and once, with the routine Edit dialog open, a CSP "Applying inline
style" refusal (not compared with `eb0baae`; nothing visible broke). Screenshots in
`/root/.local/share/com.jean.desktop/pasted-images/deploy-routines-media/` (`01-routine-edit-attach-script`,
`02-routine-with-script`, `03-chat-image-video-xlsx`, `04-office-preview-xlsx`, `05-video-playing-inline`).

Rollback (the old binary refuses schema 98: restore the snapshot together with the binary; work after 15:34 UTC is
lost). To go back to `eb0baae`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-9b163ce backup verify 01a1d065-150e-7023-821e-2f907b9762bd && /usr/local/bin/orbit-9b163ce backup restore 01a1d065-150e-7023-821e-2f907b9762bd'
sudo install -m 755 /usr/local/bin/orbit-eb0baae /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-9b163ce /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-9b163ce.tgz
# Plain copy of the database before the migration: /var/backups/orbit/pre-migration/orbit-before-9b163ce.sqlite
```

After this rollback, set `PROD_TAG=eb0baae`, `ROLLBACK_TAG=5def772`,
`ROLLBACK_BACKUP=01a1cf69-99c2-76de-a139-15a66dcf7d5b` in `/root/ops/vm-health.conf`.

### November 12, 2026 upgrade: GitHub label sync (schema 97)

`main` from `09781634` to `eb0baaeb`: one `--no-ff` merge of `github-label-sync` (`134b9b03` feat(github), `0ac8a8f2`
docs(lessons)). What is new for people: a task synced from a GitHub issue or pull request gets its GitHub labels (all
except the project's sync label); a missing project label is made with the GitHub color; a label removed on GitHub goes
from the task; labels added in Orbit stay; nothing goes back to GitHub. Docs: `docs/github.md`. What's new: one line on
top of the `2026-11-12` entry (now 8 lines); `aboutOrbit()` in `apps/agent/src/prompt.ts` names the label sync.

Migration: `0097_github_task_labels` (SQLite and Postgres) only adds the table `github_task_labels`.
`SUPPORTED_SCHEMA_VERSION` 97: the old binary refuses the migrated database.

Checks on the merged `main` (after `bun install --frozen-lockfile` and a fresh web `dist`; the web build needs
`/root/.local/node/bin` on `PATH`, Node 18 fails in rolldown): under `orbit-build` with `CARGO_PROFILE_*_DEBUG=0`,
`cargo test -p orbit-server --test integrations_api` 13 pass on SQLite and 13 pass on Postgres (`orbit-dev-pg`).

Migration dry run on a hot read-only copy of production (10:51 UTC) and again on a copy of the stopped database at the
switch: 1 applied, schema 96 → 97, quick-check ok, 0 foreign-key rows, counts unchanged (7 users, 74 tasks, 1 label, 2
task labels, 889 chat messages, 66 agent memories); copies deleted.

`orbit-deploy image` (deploy id `20261112T100528Z-3485043`) built `orbit:eb0baae` (image
`sha256:6671fe3099a0168b5f96ec0866b69f5c02fecd2d95151fc8f1174f530d1b992c`, 10:39 UTC); `deploy/smoke.sh` passed;
`orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 10:59:26 UTC, created snapshot
`01a1cf69-99c2-76de-a139-15a66dcf7d5b` with the old CLI (`/usr/local/bin/orbit-5def772`) and verified it,
`deploy/backup-rehearsal.sh` with the old binary passed (verify), kept a plain copy of the stopped database as
`/var/backups/orbit/pre-migration/orbit-before-eb0baae.sqlite` (mode 600), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-eb0baae.tgz`, kept the old sidecar code as `/opt/orbit-agent.before-eb0baae`,
installed the binary (`/usr/local/bin/orbit-eb0baae` too) and the new sidecar `src` (only `prompt.ts` and
`whats-new.md` changed; `package*.json` and `tsconfig.json` unchanged, so no `npm ci`), and started `orbit` (11:00:21)
then `orbit-agent` (11:00:26). `main` is **not** pushed. `vm-health` (`/root/ops/vm-health.conf`, old copy
`.before-eb0baae`): `PROD_TAG=eb0baae`, `ROLLBACK_TAG=5def772`, `ROLLBACK_BACKUP=01a1cf69-99c2-76de-a139-15a66dcf7d5b`.

Verified: `orbit`, `orbit-agent` active, 0 restarts; readiness (all checks) and `/health/live` 200;
`/orbit-build.json` revision `eb0baaeb`; schema 97; live quick-check ok, 0 foreign-key rows, `github_task_labels` empty;
web `/`, `/settings/agentic/agents` and an SPA route 200; an unsigned `POST /api/v1/integrations/github/webhook` 401
(`invalid_github_signature`); an unknown API route 404; `deploy/verify-production.sh` passes against
`http://127.0.0.1:8000` (headers via a `CURL_HOME` `.curlrc`); sidecar `/health` `{"ok":true,"mock":false}` and
`/opt/orbit-agent/src` equal to `apps/agent/src` of `eb0baaeb`; no warning lines in the journal. `vm-health` OK except
nginx (23 "connection refused" lines, all in the stop window 10:59:26-11:00:21; 0 5xx). **Not** verified on
production: a real signed GitHub event with labels, a signed-in check of the GitHub card. Open: the webhook's problem
body names `instance` `/api/public/v1/integrations/discord/events` (`INSTANCE` in `integration_routes.rs`, since
`c60a45f6`; cosmetic, not from this deploy).

Rollback (the old binary refuses schema 97: restore the snapshot together with the binary; work after 10:59 UTC is
lost). To go back to `5def772`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-eb0baae backup verify 01a1cf69-99c2-76de-a139-15a66dcf7d5b && /usr/local/bin/orbit-eb0baae backup restore 01a1cf69-99c2-76de-a139-15a66dcf7d5b'
sudo install -m 755 /usr/local/bin/orbit-5def772 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-eb0baae /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-eb0baae.tgz
# Plain copy of the database before the migration: /var/backups/orbit/pre-migration/orbit-before-eb0baae.sqlite
```

After this rollback, set `PROD_TAG=5def772`, `ROLLBACK_TAG=8b0df85`,
`ROLLBACK_BACKUP=01a1cd01-f234-71e3-9540-8b06c009985f` in `/root/ops/vm-health.conf`.

### November 11, 2026 upgrade: steps 9-13, chat search filters, webhook bots, agent settings, code mode, memory per agent (schema 96)

`main` from `49bcc1c5` to `5def7724`: five `--no-ff` merges, in this order: `chat-search-filters` (`30ce235e`, step 9;
merge `cdd703b8`), `webhook-bots` (`8319a208`, step 10; `f55a084c`), `agent-settings-v2` (`b722155f`, step 11;
`e3cc60ee`), `codemode-routines` (`b9f66c14`, step 12; `1506785b`), `agent-memory-cleanup` (`432fd28b`, step 13;
`5def7724`). Steps 9 and 10 were on `2bd86666` with the pre-rebase `02aed76e` (Insert from Drive, the same content as
`8b0df85c`): no conflict. What is new for people:
- Step 9: chat search filters Mentions me, Has link, Threads only; sort Newest/Oldest; marked matches; recent searches
  (browser only). `GET .../chat/search` takes `mentions_me`, `has_link`, `threads_only`, `sort`.
- Step 10: webhook bots (Settings → Agentic → Bots, owners and admins; at most 20): a bot user with a name, avatar,
  https URL and channels; a mention or DM is posted signed to the URL; the answer within 30 s (HTTP answer or the
  single-use `/api/v1/hooks/bots/{bot}/replies/{token}`). Author docs: `docs/webhook-bots.md`.
  `ORBIT_WEBHOOK_BOT_TEST_HOSTS` is for local tests only and must stay unset here. None is set up by this deploy.
- Step 11: Donna's own card (Default) in Settings → Agentic → Agents (instructions, model; name and avatar for
  installation admins); connected services ticked per agent (a new service is on for Donna, off for the others).
- Step 12: code mode (QuickJS sandbox, `@earendil-works/pi-codemode` 1.4.0, the only new sidecar dependency), saved
  scripts, routines that run a script (writes need a yes to the exact code), Test run (a dry run in the creator's DM)
  and run history.
- Step 13: the answer level is per agent (owners and admins, on the card; `agent_preferences` and
  `GET/PUT /api/v1/agent/preferences` are gone, now 404); the Default model card is on the Agents tab and the Admin tab
  is gone (`/settings/agentic/admin` and `/agentic/admin` open Agents); memory per agent (Account settings → Agentic →
  Memories has an agent picker); Donna notes lasting facts herself.

Migrations: `0093_agent_settings`, `0094_routine_scripts`, `0095_webhook_bots`, `0096_agent_answer_level_and_memory`
(SQLite and Postgres). The webhook bots migration was `0093` on its branch and is **renumbered to `0095`** at the merge
(files, both catalogs in `migrate.rs`); no database ever applied it as 93 except the branch's test instances.
`SUPPORTED_SCHEMA_VERSION` 96. 0096 drops `agent_preferences` after it gives every agent of a workspace the most common
level of its people (production: 1 row, `normal`, so nothing changes), and adds `agent_memory_scopes.agent_user_id`
(NULL = the default agent, so all memory written so far stays Donna's).

Merge conflicts: `migrate.rs` (catalog order 93, 94, 95, 96); `apps/agent/src/prompt.ts` (`aboutOrbit()` keeps the
step 10 Bots section and "How do I" line next to the step 11-13 text; Workspace settings lists "You, Workspace, Agents,
Routines, Bots"); `App.tsx`, `settingsPages.ts`, `settingsNav.ts` and its test (the Bots tab stays, without the agent
flag, next to step 13's tabs; the Admin route redirects to Agents). What's new: the branches' lines (dated `2026-11-15`,
`2026-11-16` and on top of `2026-11-11`) form one new `2026-11-12` entry of 7 lines (Israel date of the switch; it was
23:47 UTC on November 11); the `2026-11-11` entry keeps its 10 older lines; 6 entries.

Checks on the merged `main` (after `bun install --frozen-lockfile`, `npm ci` in `apps/agent`, fresh web `dist`):
agent `tsc` and `node --test test/*.test.ts` (74 pass, 11 skipped, 0 fail); web `tsc`; web `bun test src` (1591 pass,
2 fail: the two bulk TaskList tests, which fail the same way on `49bcc1c5`); mobile `tsc`. Rust, under `orbit-build`,
with `CARGO_PROFILE_DEV_DEBUG=0` (with debug info the test binaries filled the disk at the first try; see
`.ai/lessons.md`): `cargo test -p orbit-platform -p orbit-server` on SQLite, all 76 test binaries, 1372 pass, 0 fail, 1
ignored; on Postgres (`orbit-dev-pg`) `database`, `backup`, `agent_api`, `agent_profiles`, `agent_drive`,
`agent_integrations`, `routine_scripts`, `scheduled_api`, `webhook_bots`, `chat_api`, `app_smoke`, `guest_access`
(206 pass, 0 fail). `target` removed afterwards.

Migration dry run on a read-only copy of production (`sqlite3 -readonly .backup` at 21:58 UTC, migrated at 22:38 with the merged debug binary;
again at 23:46 on a hot copy with the release binary): 4 applied, schema 92 → 96, quick-check ok, 0 foreign-key rows;
the row count of every old table unchanged; the 57 `agent_memories` rows byte-identical; their 3 scopes (1 team with
54, 2 private with 3) have `agent_user_id` NULL, so Donna's scope query (`find_scope`) finds them.

Merged e2e on a separate test instance (`/root/orbit-test/merged-9-13`, Orbit 18641, mock sidecar 18841, echo bot
18746; stopped afterwards), 8 checks passed, screenshots in
`/root/.local/share/com.jean.desktop/pasted-images/orbit-9-13/`: `09-chat-search-has-link-filter`,
`10-webhook-bot-reply-in-thread`, `11-agents-tab`, `12a-routine-test-run-history`, `12b-test-run-result-in-dm`,
`13a-memory-agent-picker-scribe`, `13b-agentic-admin-redirects-to-agents`.

`orbit-deploy image` built `orbit:5def772` (image `sha256:3063fca5fca4f103294119f16467af7cf851cf07b687aca41ba9319bd22b010b`,
finished 23:39 UTC); `deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 23:46:59 UTC, created snapshot
`01a1cd01-f234-71e3-9540-8b06c009985f` with the old CLI (`/usr/local/bin/orbit-8b0df85`; the verified download is
`/var/backups/orbit/downloads/01a1cd01-f234-71e3-9540-8b06c009985f`) and verified it, `deploy/backup-rehearsal.sh` with
the old binary passed (verify), kept a plain copy of the stopped database as
`/var/backups/orbit/pre-migration/orbit-before-5def772.sqlite` (mode 600), ran `migrate run` of the new binary on a copy
in `/var/lib/orbit/rehearsal-5def772-switch-*` (4 applied, schema 92 → 96, quick-check ok, 0 foreign-key rows, counts
unchanged: 7 users, 72 tasks, 202 agent inputs, 864 chat messages, 69 notifications, 1 routine, 57 memories with
identical content; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-5def772.tgz`, kept the old sidecar code as `/opt/orbit-agent.before-5def772`,
installed the binary (`/usr/local/bin/orbit-5def772` too) and the new sidecar (`package.json`, `package-lock.json`,
`tsconfig.json`, `src`, `npm ci --omit=dev`), and started `orbit` (23:47:40, ready 23:47:41), then `orbit-agent`
(23:47:41). `main` is **not** pushed. `vm-health` (`/root/ops/vm-health.conf`, old copy `.before-5def772`):
`PROD_TAG=5def772`, `ROLLBACK_TAG=8b0df85`, `ROLLBACK_BACKUP=01a1cd01-f234-71e3-9540-8b06c009985f`.

Verified: `orbit`, `orbit-agent`, nginx active, no restarts; readiness (all checks) and `/health/live` 200;
`/orbit-build.json` revision `5def7724`; schema 96; live quick-check ok, 0 foreign-key rows, 57 memories in 3 scopes of
the default agent; web `/`, `/settings/agentic/agents`, `/settings/agentic/bots`, `/settings/agentic/admin`,
`/profile/agentic` 200; without a session 401 for `GET .../chat/search` with the new filters, `GET`/`POST .../bots`,
`PATCH .../bots/{id}`, `POST .../bots/{id}/secret`, `GET .../bots/{id}/deliveries`, `GET .../agents`, `PATCH
.../agents/default`, `GET .../scripts`, `GET .../routines/{id}/runs`, `POST .../routines/{id}/test`, `GET
.../agent-memory/team` (also `?agent=`); a reply URL with an unknown bot 404; `GET /api/v1/agent/preferences` 404
(removed); an unknown route 404; `deploy/verify-production.sh` passes against `http://127.0.0.1:8000`; sidecar `/health`
`{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to `apps/agent/src` of `5def7724`; agent queue empty (0
unacked inputs); the only log warning is the `rmcp` line. `vm-health` OK except nginx (1 line) and docker (`ifd-s3`).
**Not** verified on production: a signed-in check of any step 9-13 screen, a real webhook bot, a code mode or routine
test run with the real model, the phone app.

Rollback (the old binary refuses schema 96: restore the snapshot together with the binary; work after 23:47 UTC is
lost). To go back to `8b0df85`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-5def772 backup verify 01a1cd01-f234-71e3-9540-8b06c009985f && /usr/local/bin/orbit-5def772 backup restore 01a1cd01-f234-71e3-9540-8b06c009985f'
sudo install -m 755 /usr/local/bin/orbit-8b0df85 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-5def772 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-5def772.tgz
# Plain copy of the database before the migration: /var/backups/orbit/pre-migration/orbit-before-5def772.sqlite
```

After this rollback, set `PROD_TAG=8b0df85`, `ROLLBACK_TAG=65d7d0b`,
`ROLLBACK_BACKUP=01a1cb31-1edc-7650-974f-06d9b635919c` in `/root/ops/vm-health.conf`.

### November 11, 2026 upgrade: step 7, Insert from Drive (schema 92, no migration)

`main` from `c4b7c163` to `8b0df85c`: fast-forward to branch `insert-from-drive` (`02aed76e` rebased on `main`, now
`8b0df85c`; the rebase had no conflict). Docs: `/` → Insert from Drive picks a file of the workspace's Drive; the
`driveFile` block holds a reference (workspace + node id), never a copy, and every read resolves it for the reader:
available (images and videos inline, other files as a card that opens the Drive preview), locked (no Drive access, no
name) or unavailable (trash, deleted). Export and the token API show only what the reader may see; the phone app shows a
plain "Drive file" card. Donna's new tools `list_page_drive_files`, `find_drive_file_pages`, `insert_drive_file`,
`replace_drive_file`, `remove_drive_file` (as the asking person, no approval), in `TOOL_CATALOG` and `route_need`
for custom agents. New API `/api/v1/workspaces/{w}/pages/{p}/drive-files[/resolve|/{block}]` and
`/pages/drive-file-uses/{node}`. No migration, no new `ORBIT_*` setting, no new dependency; sidecar
`package.json`/`package-lock.json`/`tsconfig.json` unchanged (only `src`). `aboutOrbit()` describes Insert from Drive
and the tools. What's new: 1 line on top of the `2026-11-11` entry (now 10 lines; 5 entries; the other lines unchanged).

Checks before the merge, in the worktree after the rebase: agent `tsc` and `node --test test/*.test.ts` (70 pass, 11
skipped, 0 fail); web `bun test src/features/docs src/features/askDonna` (330 pass) and `tsc`; `packages/editor` tests
(19 pass); mobile `tsc`; web `bun run build`; orbit-server `--lib` (261) and the test binaries `page_drive_files_api`,
`guest_access`, `openapi_contract`, `agent_profiles`, `agent_api`, `agent_drive`, `collab_convert`,
`doc_markdown_writes`, `collab_reconcile`, `markdown_merge`, `export_api`, `export_markdown`, `workspace_export_api`,
`public_api`, `drive_api`, `pages_api`, `app_smoke` (443 tests in all, 0 fail), SQLite, under `orbit-build` (its
`target` removed afterwards). Postgres and the full suites were not run. `orbit-deploy image` built `orbit:8b0df85`
(image `sha256:3fff57285c5e0e55367ecd38cd4c399bd1b53fb1dfc46324dcb816576ec258bd`, finished 15:18 UTC);
`deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 15:19:16 UTC, created snapshot `01a1cb31-1edc-7650-974f-06d9b635919c` with the old CLI
(`/usr/local/bin/orbit-65d7d0b`; the verified download is `/var/backups/orbit/downloads/01a1cb31-1edc-7650-974f-06d9b635919c`) and verified it,
`deploy/backup-rehearsal.sh` with the old binary passed (verify), ran `migrate run` of the new binary on a copy in
`/var/lib/orbit/rehearsal-8b0df85-*` (0 applied, schema 92, quick-check ok; deleted afterwards), saved the sidecar data
as `/var/backups/orbit-agent/orbit-agent-before-8b0df85.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-8b0df85`, installed the binary (`/usr/local/bin/orbit-8b0df85` too) and the new sidecar `src`,
and started `orbit` (15:19:30, ready), then `orbit-agent` (15:19:34). `main` is **not** pushed. `vm-health`
(`/root/ops/vm-health.conf`, old copy `.before-8b0df85`): `PROD_TAG=8b0df85`, `ROLLBACK_TAG=65d7d0b`,
`ROLLBACK_BACKUP=01a1cb31-1edc-7650-974f-06d9b635919c`.

Verified: `orbit`, `orbit-agent`, nginx active, no restarts; readiness (all checks) and `/health/live` 200;
`/orbit-build.json` revision `8b0df85c`; schema 92; live quick-check ok, 0 foreign-key rows; web `/` and its main JS
asset 200; without a session the new routes answer 401 (`GET`/`POST .../drive-files`, `POST .../drive-files/resolve`,
`PUT`/`DELETE .../drive-files/{block}`, `GET .../pages/drive-file-uses/{node}`; a POST/PUT body without its required
fields gives 400 first); an unknown route 404; `deploy/verify-production.sh` passes against `http://127.0.0.1:8000`;
sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to `apps/agent/src` of `8b0df85c`;
agent queue empty; the only log warning is the `rmcp` line. `vm-health` OK except nginx (35 lines, restarts), docker
(`ifd-s3`) and git-owner. **Not** verified on production: a signed-in Insert from Drive (the branch's e2e run covers
the picker, inline image and video, PDF card, locked card, unavailable file and Donna's insert), the phone app, a Donna
Drive-file tool call.

Rollback (no migration: the old binary runs on schema 92, no restore needed). To go back to `65d7d0b`:

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-65d7d0b /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-8b0df85 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Data, only if needed (work after 15:19 UTC is lost): /usr/local/bin/orbit-65d7d0b backup restore 01a1cb31-1edc-7650-974f-06d9b635919c (as orbit, with /etc/orbit/orbit.env)
```

Pages that got Drive file blocks after the switch keep them in their content; the old web app does not know the
`driveFile` block. After this rollback, set `PROD_TAG=65d7d0b`, `ROLLBACK_TAG=c198b30`,
`ROLLBACK_BACKUP=01a1cb00-c6ae-7195-8014-497bb566df86` in `/root/ops/vm-health.conf`.

### November 11, 2026 upgrade: the Ask bar needs a ChatGPT connection (schema 92, no migration)

`main` from `2bd86666` to `65d7d0b6`: cherry-pick of `d30f4de8` (branch `agent-profiles`, on `6673a3f5`). The Ask bar
and its panel show only for a member whose ChatGPT is connected (as well as the agent on and a member role); losing the
connection closes an open panel (`useAskDonna`, `useAskDonna.test.tsx`). `aboutOrbit()` and the Ask bar line of the
`2026-11-11` what's-new entry say so (the only conflict: main's merged entry kept, that line replaced; still 9 lines, 5
entries). No migration, no new `ORBIT_*` setting, no new dependency; sidecar `package.json`/`package-lock.json`/
`tsconfig.json` unchanged (only `src`).

Checks before the switch (after `bun install --frozen-lockfile` and `npm ci` in `apps/agent`): web `bun test
src/features/askDonna` (10 pass) and `tsc --noEmit`; agent `tsc` and `node --test test/*.test.ts` (68 pass, 11
skipped, 0 fail). Rust tests not run (no Rust change). `orbit-deploy image` built `orbit:65d7d0b` (image
`sha256:428b6f9741b81d9e3101863629a9db3f1b8e4461b291f25314a91e9b332b195f`, finished 14:25 UTC, after the webhook-bots
`cargo test` released `orbit-build`); `deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 14:26:27 UTC, created snapshot
`01a1cb00-c6ae-7195-8014-497bb566df86` with the old CLI (`/usr/local/bin/orbit-c198b30`; the verified download is
`/var/backups/orbit/downloads/01a1cb00-c6ae-7195-8014-497bb566df86`) and verified it, `deploy/backup-rehearsal.sh`
with the old binary passed (verify), ran `migrate run` of the new binary on a copy in
`/var/lib/orbit/rehearsal-65d7d0b-*` (0 applied, schema 92, quick-check ok; deleted afterwards), saved the sidecar data
as `/var/backups/orbit-agent/orbit-agent-before-65d7d0b.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-65d7d0b`, installed the binary (`/usr/local/bin/orbit-65d7d0b` too) and the new sidecar `src`,
and started `orbit` (14:27:01, ready), then `orbit-agent` (14:27:05). `main` is **not** pushed. `vm-health`
(`/root/ops/vm-health.conf`, old copy `.before-65d7d0b`): `PROD_TAG=65d7d0b`, `ROLLBACK_TAG=c198b30`,
`ROLLBACK_BACKUP=01a1cb00-c6ae-7195-8014-497bb566df86`.

Verified: `orbit`, `orbit-agent`, nginx active, no restarts; readiness (all checks) and `/health/live` 200;
`/orbit-build.json` revision `65d7d0b6`; schema 92; live quick-check ok, 0 foreign-key rows; web `/` and its main JS
asset 200; `deploy/verify-production.sh` passes against `http://127.0.0.1:8000` (`X-Forwarded-Proto: https` via a
`CURL_HOME` `.curlrc`); sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to
`apps/agent/src` of `65d7d0b6`; the only log warning is the `rmcp` "allowed origin without a port" line. `vm-health` OK
except nginx (21 lines, restarts), docker (`ifd-s3`) and git-owner. Signed-in browser check (temporary v7 session rows,
socat TLS hop, Playwright; both sessions logged out, revoked): a member without ChatGPT sees no Ask bar on
`/profile/agentic` and `/tasks`; a member with ChatGPT sees it on both. **Not** verified: the desktop app, a question
through the bar after the switch.

Rollback (no migration: the old binary runs on schema 92, no restore needed). To go back to `c198b30`:

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-c198b30 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-65d7d0b /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Data, only if needed (work after 14:26 UTC is lost): /usr/local/bin/orbit-c198b30 backup restore 01a1cb00-c6ae-7195-8014-497bb566df86 (as orbit, with /etc/orbit/orbit.env)
```

After this rollback, set `PROD_TAG=c198b30`, `ROLLBACK_TAG=7ae0434`,
`ROLLBACK_BACKUP=01a1c9f2-7f91-7301-9967-9efb75b713de` in `/root/ops/vm-health.conf`.

### November 11, 2026 upgrade: step 6, agent profiles (schema 92)

`main` from `7dda9885` to `c198b304`: merge commit of branch `agent-profiles` (`6673a3f5`, on `5687ce3c`). Owners and
admins create more agents next to Donna (Settings → Agentic → Agents: name, avatar, instructions, a subset of the
default agent's tools, model and thinking level, channels; at most 20 per workspace, none made by this deploy); people
@mention one in its channels or DM it, it works as the driver with the same approvals; Orbit limits a custom agent's
session to the routes of its tools (scope layer, fail closed) and the sidecar offers only those tools. Answer level
(Account settings → Agentic: Short, Normal, Thorough) for every agent. Routines can run with any agent; deleting an
agent pauses its routines. Guests see no agent. New API `/api/v1/workspaces/{w}/agents[/{id}]` and
`/api/v1/agent/preferences`. Migration `0092_agent_profiles` (SQLite and Postgres): new tables `agent_profiles`,
`agent_profile_channels`, `agent_preferences` (additive). No new `ORBIT_*` setting, no new dependency; sidecar
`package.json`/`package-lock.json`/`tsconfig.json` unchanged (only `src`), so server and sidecar switched together.
`aboutOrbit()` describes agents and the answer level.

Merge (conflicts with step 5's approval fix `c00bbe05`): what's new: the branch's 3 lines (dated `2026-11-14`; its
`2026-11-13` copy of the step 5 lines dropped) go on top of the `2026-11-11` entry (now 9 lines; 5 entries).
`scheduled/store.rs`: both new helper groups kept. So that custom agents keep the driver's approval for
`schedule_routine` and `send_later`: their route map (`profiles::route_need`) opens `POST /agent-tools/scheduled` for
the three scheduling tools and only `GET` on `/routines` and `/scheduled-messages`; the handler checks the exact tool
against the agent's tools (as `/agent-tools/drive` does); a routine's preview and creation use the session's agent
(its channels checked before the driver is asked; the agent is part of the approved input). The `agent_profiles` test
now makes an agent's own routine through that approval path (and checks a refused tool, a refused channel and the 403
on `POST /routines`).

Checks before the switch (after `bun install --frozen-lockfile` and `npm ci` in `apps/agent`; the full suites passed on
the branch; the known 2 TaskList web failures, the clippy lint in `collab/sanitize.rs` and the `markdown_merge` timing
flake were not rerun): agent `tsc` and `node --test test/*.test.ts` (68 pass, 11 skipped, 0 fail; the what's-new test
included); web `bun run build` (fresh `dist`); orbit-server `agent_api` (17), `agent_drive` (4), `agent_profiles` (6)
and `scheduled_api` (11) all pass, and the `agent::scope`, `agent::profiles`, `scheduled` unit tests (12) pass, SQLite,
under `orbit-build` (waited for a build of the `agent-profiles` worktree). Postgres was not run. `orbit-deploy image`
built `orbit:c198b30` (08:54-09:24 UTC); `deploy/smoke.sh` passed; `orbit config check` passed with the extracted
binary. A migration rehearsal on a hot copy (`sqlite3 .backup`, before the stop) gave the same result as the one below.

At the switch: stopped `orbit-agent` and `orbit` at 09:31:14 UTC, created snapshot
`01a1c9f2-7f91-7301-9967-9efb75b713de` with the old CLI (`/usr/local/bin/orbit-7ae0434`; the verified download is
`/var/backups/orbit/downloads/01a1c9f2-7f91-7301-9967-9efb75b713de`) and verified it, `deploy/backup-rehearsal.sh`
with the old binary passed (verify), ran `migrate run` of the new binary on a copy in
`/var/lib/orbit/rehearsal-c198b30-switch-*` (1 applied, schema 91 → 92, quick-check ok, 0 foreign-key rows, the row
count of every old table unchanged: 7 users, 71 tasks, 185 agent inputs, 808 chat messages, 63 notifications, 0
routines; the 3 new tables empty; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-c198b30.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-c198b30`, installed the binary (`/usr/local/bin/orbit-c198b30` too) and the new sidecar `src`,
and started `orbit` (09:31:37, ready 09:31:38), then `orbit-agent` (09:31:38). `main` is **not** pushed. `vm-health`
(`/root/ops/vm-health.conf`, old copy `.before-c198b30`): `PROD_TAG=c198b30`, `ROLLBACK_TAG=7ae0434`,
`ROLLBACK_BACKUP=01a1c9f2-7f91-7301-9967-9efb75b713de`.

Verified: `orbit`, `orbit-agent`, nginx active, no restarts; readiness (all checks, `scheduler` included) and
`/health/live` 200; `/orbit-build.json` revision `c198b304`; schema 92; live quick-check ok, 0 foreign-key rows; web `/`
and its main JS asset 200; without a session `GET`/`POST .../agents`, `GET /api/v1/agent/preferences`, `GET
.../routines`, `GET .../scheduled-messages` and `POST .../agent-tools/scheduled` answer 401, `GET .../agents/x` 405;
`deploy/verify-production.sh` passes against `http://127.0.0.1:8000` (`ORBIT_VERIFY_ORIGIN`, `X-Forwarded-Proto: https`
via a `CURL_HOME` `.curlrc`); sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to
`apps/agent/src` of `c198b304`; the agent queue was empty after the start (0 unacked inputs, no thread running). The
only log warning is the `rmcp` "allowed origin without a port" line of every start. `vm-health` OK except nginx (19
lines, upstream refused during the 03:25 and 09:31 restarts), docker (another project's `ifd-s3` container) and
git-owner (root-owned files in `.git`). **Not** verified: a signed-in browser check (Settings → Agentic → Agents,
Account settings → Answer level), the phone app, a real message to Donna or to a custom agent after the switch (none
arrived during the checks), a routine of a custom agent.

Rollback (the old binary refuses schema 92: restore the snapshot together with the binary; work after 09:31 UTC is
lost). To go back to `7ae0434`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-c198b30 backup verify 01a1c9f2-7f91-7301-9967-9efb75b713de && /usr/local/bin/orbit-c198b30 backup restore 01a1c9f2-7f91-7301-9967-9efb75b713de'
sudo install -m 755 /usr/local/bin/orbit-7ae0434 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-c198b30 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-c198b30.tgz
```

After this rollback, set `PROD_TAG=7ae0434`, `ROLLBACK_TAG=5b63556`,
`ROLLBACK_BACKUP=01a1c973-0106-7325-9644-8dc368cb7b28` in `/root/ops/vm-health.conf`.

### November 11, 2026 upgrade: step 5, routines, reminders and send later (schema 91)

`main` from `a050b765` to `7ae0434f`: merge commit of branch `donna-routines` (`5687ce3c`, `c00bbe05`, on `cd052333`);
the merge resolves the what's-new conflict: the branch's 3 lines (dated `2026-11-13`; its `2026-11-12` copy of the
followers line dropped) go on top of the `2026-11-11` entry (now 6 lines; 6 entries). Routines: a member asks Donna in
chat for a recurring job (cron in a time zone), run as the creator with their permissions and posted in the chosen
channel or DM; Settings → Agentic → Routines lists, pauses, resumes, edits and deletes them (25 per person per
workspace, at most every 15 minutes). Reminders: Donna DMs the person at the time. Send later: the arrow next to Send
in the composer; Scheduled messages edits or cancels. Guests can use none of it. Donna's `schedule_routine` and
`send_later` need the driver's yes (agent sessions create only through `/agent-tools/scheduled`); `remind_me` needs
none. `aboutOrbit()` describes all of it. One server loop (`apps/server/src/scheduled/runner.rs`, every 10 s) runs due
work. New API `/api/v1/workspaces/{w}/routines[/{id}]` and `/scheduled-messages[/{id}]`. Migration
`0091_routines_and_scheduled_messages`: creates `agent_routines` and `scheduled_messages`, `ALTER TABLE agent_inputs
ADD COLUMN routine_id` (SQLite and Postgres; additive). New Rust dependency `chrono-tz` 0.10. No new `ORBIT_*` setting;
sidecar `package.json`/`package-lock.json`/`tsconfig.json` unchanged (only `src`, with the new `routine` field on agent
inputs, so server and sidecar switched together).

Checks before the switch (after `bun install --frozen-lockfile` and `npm ci` in `apps/agent`; the full suites passed on
the branch; the 2 TaskList web test failures, the clippy lint in `collab/sanitize.rs` and the fmt diff in
`crates/platform/tests/http_security.rs` also exist on main): agent `tsc` and `node --test test/*.test.ts` (64 pass,
11 skipped, 0 fail; the what's-new test included); web `bun run build` (fresh `dist`); orbit-server `agent_api` (17
pass) and `scheduled_api` (11 pass), SQLite, under `orbit-build` (after the step 6 `agent-profiles` build released
it). Postgres was not run. `orbit-deploy image` built `orbit:7ae0434` with `chrono-tz` (06:25-07:05 UTC);
`deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary. A migration rehearsal on a hot copy
(`sqlite3 .backup`, before the stop) gave the same result as the one below.

At the switch: stopped `orbit-agent` and `orbit` at 07:11:59 UTC, created snapshot
`01a1c973-0106-7325-9644-8dc368cb7b28` with the old CLI (`/usr/local/bin/orbit-5b63556`; stored in S3, the verified
download is `/var/backups/orbit/downloads/01a1c973-0106-7325-9644-8dc368cb7b28`) and verified it,
`deploy/backup-rehearsal.sh` with the old binary passed (verify), ran `migrate run` of the new binary on a copy in
`/var/lib/orbit/rehearsal-7ae0434-switch-*` (1 applied, schema 90 → 91, quick-check ok, 0 foreign-key rows, the row
count of every old table unchanged: 7 users, 71 tasks, 180 agent inputs, 797 chat messages, 63 notifications; the 2 new
tables empty; deleted afterwards), saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-7ae0434.tgz`,
kept the old sidecar code as `/opt/orbit-agent.before-7ae0434`, installed the binary (`/usr/local/bin/orbit-7ae0434`
too) and the new sidecar `src`, and started `orbit` (07:12:15, ready), then `orbit-agent` (07:12:16). `main` is
**not** pushed. `vm-health` (`/root/ops/vm-health.conf`, old copy `.before-7ae0434`): `PROD_TAG=7ae0434`,
`ROLLBACK_TAG=5b63556`, `ROLLBACK_BACKUP=01a1c973-0106-7325-9644-8dc368cb7b28`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks, `scheduler` included) and `/health/live` 200; `/orbit-build.json` revision `7ae0434f`; schema 91; live
quick-check ok, 0 foreign-key rows; web `/` and its main JS asset 200; without a session `GET .../routines` and
`GET .../scheduled-messages` answer 401, `POST .../agent-tools/scheduled` 403, `GET .../routines/x` 405 (PATCH/DELETE
only), an unknown route 404; `deploy/verify-production.sh` passes against `http://127.0.0.1:8000` with
`X-Forwarded-Proto: https` (sent via a `CURL_HOME` `.curlrc`); sidecar `/health` `{"ok":true,"mock":false}` and
`/opt/orbit-agent/src` equal to `apps/agent/src` of `7ae0434f`. The scheduler loop has no start log line: it runs as a
background service (one that stops ends the server) and logged no warning after the start; the only log warning is the
`rmcp` "allowed origin without a port" line that each start also logged before. `vm-health` OK except disk 81% and one
nginx line (07:12:15, upstream refused during the start). **Not** verified: a signed-in browser check (Settings →
Agentic → Routines, Send later and Scheduled messages in the composer), the phone app, a real routine run, reminder or
scheduled send, Donna's approval card for `schedule_routine` / `send_later`.

Rollback (the old binary refuses schema 91: restore the snapshot together with the binary; work after 07:11 UTC is
lost). To go back to `5b63556`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-7ae0434 backup verify 01a1c973-0106-7325-9644-8dc368cb7b28 && /usr/local/bin/orbit-7ae0434 backup restore 01a1c973-0106-7325-9644-8dc368cb7b28'
sudo install -m 755 /usr/local/bin/orbit-5b63556 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-7ae0434 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-7ae0434.tgz
```

After this rollback, set `PROD_TAG=5b63556`, `ROLLBACK_TAG=6988352`,
`ROLLBACK_BACKUP=01a1c8a3-1238-7233-8587-e9164866681c` in `/root/ops/vm-health.conf`.

### November 11, 2026 upgrade: step 4, task followers (schema 90)

`main` from `ebb79e0a` to `5b63556e`: merge commit `5807a3ed` of branch `task-followers` (one commit, `cd052333`, on
`69883527`), then `5b63556e` moved its what's-new line from a `2026-11-12` entry into the `2026-11-11` entry (now 3
lines, on top; 6 entries). The creator, assignees, commenters and @mentioned people of a task follow it; followers get
an Activity notification and a push for each new comment and status change (not their own); the Followers field of a
task (web and phone) has Follow / Unfollow; Account settings → Notifications has "Comments and status changes on tasks I
follow". New API `/api/v1/workspaces/{workspace_id}/tasks/{task_id}/followers` (and `/followers/me`). Donna has a
`follow_task` tool, and `aboutOrbit()` describes followers. Migration `0090_task_followers`: creates `task_followers`,
backfills it, and **rebuilds** the SQLite `notifications` table (Postgres: its own file). No new `ORBIT_*` setting;
sidecar `package.json`/`package-lock.json`/`tsconfig.json` unchanged (only `src`).

Checks before the switch (after `bun install --frozen-lockfile` and `npm ci` in `apps/agent`; the full suites passed on
the branch; the 2 TaskList bulk-toolbar web test failures and one clippy lint in `collab/sanitize.rs` also exist on
main): agent `tsc` and `node --test test/prompt.test.ts` (5 pass, the what's-new test included); web `bun run build`
(fresh `dist`); orbit-server `task_followers_api` (5 pass), `notifications_api` (3 pass), `push_api` (6 pass), SQLite,
under `orbit-build`. Postgres was not run. `orbit-deploy image` built `orbit:5b63556` (about 40 min);
`deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary. A migration rehearsal on a hot copy
(schema 89 → 90, before the stop) gave the same result as the one below.

At the switch: stopped `orbit-agent` and `orbit` at 03:24:52 UTC, created snapshot
`01a1c8a3-1238-7233-8587-e9164866681c` with the old CLI (`/usr/local/bin/orbit-6988352`; stored in S3, the verified
download is `/var/backups/orbit/downloads/01a1c8a3-1238-7233-8587-e9164866681c`) and verified it,
`deploy/backup-rehearsal.sh` with the old binary passed (verify), ran `migrate run` of the new binary on a copy in
`/var/lib/orbit/rehearsal-5b63556-switch-*` (1 applied, schema 90, quick-check ok, 0 foreign-key rows, counts
unchanged: 7 users, 71 tasks, 180 agent inputs, 63 notifications with the same count for each kind; 97 follower rows on
71 tasks; deleted afterwards), saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-5b63556.tgz`,
kept the old sidecar code as `/opt/orbit-agent.before-5b63556`, installed the binary (`/usr/local/bin/orbit-5b63556`
too) and the new sidecar `src`, and started `orbit` (03:25:16, ready), then `orbit-agent` (03:25:19). `main` is
**not** pushed. `vm-health` (`/root/ops/vm-health.conf`, old copy `.before-5b63556`): `PROD_TAG=5b63556`,
`ROLLBACK_TAG=6988352`, `ROLLBACK_BACKUP=01a1c8a3-1238-7233-8587-e9164866681c`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks) and `/health/live` 200; `/orbit-build.json` revision `5b63556e`; schema 90; live quick-check ok, 0
foreign-key rows, 97 `task_followers` rows, 63 notifications; web `/` and its main JS asset 200; `GET
/api/v1/workspaces/{w}/tasks/{t}/followers` without a session answers 401 `authentication_required` (an unknown route
404); `deploy/verify-production.sh` passes against `http://127.0.0.1:8000` with `X-Forwarded-Proto: https` (sent via a
`CURL_HOME` `.curlrc`); sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to
`apps/agent/src` of `5b63556e`; no log warnings; `vm-health` OK except the nginx lines of the switch window (37, all
03:24-03:25, upstream refused while stopped) and the known `git-owner` warning. **Not** verified: a signed-in browser
check (Followers field, Follow / Unfollow, a follower notification and push), the phone app, Donna's `follow_task`.

Rollback (the old binary refuses schema 90: restore the snapshot together with the binary; work after 03:24 UTC is
lost). To go back to `6988352`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-5b63556 backup verify 01a1c8a3-1238-7233-8587-e9164866681c && /usr/local/bin/orbit-5b63556 backup restore 01a1c8a3-1238-7233-8587-e9164866681c'
sudo install -m 755 /usr/local/bin/orbit-6988352 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-5b63556 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-5b63556.tgz
```

After this rollback, set `PROD_TAG=6988352`, `ROLLBACK_TAG=2d72c1c`,
`ROLLBACK_BACKUP=01a1c7f3-40b8-77e1-a4b1-a766211bdfcb` in `/root/ops/vm-health.conf`.

### November 11, 2026 upgrade: step 3, the Ask Donna bar (schema 89)

`main` fast-forwarded from `531b0d70` to `69883527` (branch `ask-donna-bar`, one commit): a small "Ask Donna…" box at
the bottom center of every page but Chat (web and desktop app, not for guests); Enter sends to the person's DM with
Donna and opens a panel on the right (Open in Chat, ×, files). Each send from the box or the panel carries
`page_context` (area and the open task, Docs page or Drive folder), stored on the agent input only and shown to the
model as data (`apps/agent/src/page.ts`). Migration `0089_agent_page_context`: `ALTER TABLE agent_inputs ADD COLUMN
page_context TEXT` (SQLite and Postgres). `aboutOrbit()` has the new "Ask bar" section and a "How do I… use you" line;
"what's new" has a new `2026-11-11` entry (2 lines, on top; 6 entries). No new `ORBIT_*` setting; sidecar
`package.json`/`package-lock.json`/`tsconfig.json` unchanged (only `src`).

Checks before the switch (after `bun install --frozen-lockfile` and `npm ci` in `apps/agent`; the full suites passed on
the branch, and the 2 TaskList bulk-toolbar web test failures also fail on main): agent `tsc` and `node --test
test/page.test.ts` (4 pass); web `bun run build` (fresh `dist`); orbit-server `agent_api` (16 pass, SQLite). Postgres
was not run. `orbit-deploy image` built `orbit:6988352` (34 min); `deploy/smoke.sh` passed; `orbit config check`
passed with the extracted binary. A migration rehearsal on a hot copy gave the same result as the one below.

At the switch: stopped `orbit-agent` and `orbit` at 00:12:50 UTC, created snapshot
`01a1c7f3-40b8-77e1-a4b1-a766211bdfcb` with the old CLI (`/usr/local/bin/orbit-2d72c1c`; stored in S3, the verified
download is `/var/backups/orbit/downloads/01a1c7f3-40b8-77e1-a4b1-a766211bdfcb`) and verified it,
`deploy/backup-rehearsal.sh` with the old binary passed (verify), ran `migrate run` of the new binary on a copy in
`/var/lib/orbit/rehearsal-6988352-switch-*` (1 applied, schema 89, quick-check ok, 0 foreign-key rows, counts
unchanged: 7 users, 7 memberships, 751 chat messages, 67 tasks, 157 agent inputs; deleted afterwards), saved the
sidecar data as `/var/backups/orbit-agent/orbit-agent-before-6988352.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-6988352`, installed the binary (`/usr/local/bin/orbit-6988352` too) and the new sidecar `src`,
and started `orbit` (00:13:32, ready), then `orbit-agent` (00:13:42). `main` is **not** pushed. `vm-health`
(`/root/ops/vm-health.conf`, old copy `.before-6988352`): `PROD_TAG=6988352`, `ROLLBACK_TAG=2d72c1c`,
`ROLLBACK_BACKUP=01a1c7f3-40b8-77e1-a4b1-a766211bdfcb`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks) and `/health/live` 200; `/orbit-build.json` revision `69883527`; schema 89; live quick-check and
foreign-key checks pass; web `/` 200; `deploy/verify-production.sh` passes against `http://127.0.0.1:8000` with
`X-Forwarded-Proto: https`; sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to
`apps/agent/src` of `69883527`; no log warnings; `vm-health` OK except the nginx lines of the switch window (21, all
00:13, upstream refused while stopped). Signed-in browser check as the owner ddusi@wellrox.com (temporary session
row, 30 min, revoked by `POST /api/v1/auth/logout` (204), then 401; Playwright through a local TLS hop): `/tasks` shows
the "Ask Donna…" box, `/chat` has none; Enter on Tasks sent `page_context {"page":"tasks","item":null}` (200), the
agent input stored it, the panel opened, and Donna answered "You're on the **Tasks** page." The test question and
answer stay in the owner's DM with Donna. Console: 3 × 400 for `/sw.js` (known artifact of the added header) and 4 ×
404 (not investigated). **Not** verified: an item context (open task, Docs page, Drive folder), the desktop app, and
a `member` role account.

Rollback (the old binary refuses schema 89: restore the snapshot together with the binary; work after 00:12 UTC is
lost). To go back to `2d72c1c`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-6988352 backup verify 01a1c7f3-40b8-77e1-a4b1-a766211bdfcb && /usr/local/bin/orbit-6988352 backup restore 01a1c7f3-40b8-77e1-a4b1-a766211bdfcb'
sudo install -m 755 /usr/local/bin/orbit-2d72c1c /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-6988352 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-6988352.tgz
```

After this rollback, set `PROD_TAG=2d72c1c`, `ROLLBACK_TAG=6bfa8a7`,
`ROLLBACK_BACKUP=01a1c722-ed80-71dc-81f7-0cd456bf1feb` in `/root/ops/vm-health.conf`.

### November 10, 2026 upgrade: step 2, chat-only guest role (schema 88)

`main` from `6d92dbb2` to `2d72c1c7`: the three commits of branch `guest-role` (based on `a249fefa`) cherry-picked on
top, the same linear result as a rebase and fast-forward (the tree differs from the branch only by `6d92dbb2`'s
workflow file): `44be5af5` (port of upstream `5821bc44`, #86: role Guest; owners and admins invite a guest to chosen
private channels; a guest sees only those channels, direct messages with people there and their account settings; no
public channels, Home, Activity, tasks, Docs, Drive, apps, API tokens or Donna; migration `0088_guests`: SQLite
rebuilds `workspace_invitations` and `memberships` to add `guest` to their CHECK, Postgres only changes the
constraints; both add `workspace_invitation_conversations`), `1adbadb1` (agent test reads every chunk), `2d72c1c7`
(lessons). The branch already had the line on top of the `2026-11-10` "what's new" entry (Guests; two older lines merged
to keep 4) and the `aboutOrbit()` "Guests" section. No new `ORBIT_*` setting; sidecar `package.json`/`package-lock.json`
unchanged (only `src`). After the deploy, `e1403955` (test only): the two agent prompt tests stream the system prompt
at 4000 tokens/s; at the default 400 it is longer than their 15 s wait (they failed on the branch too).

Checks before the switch (after `bun install --frozen-lockfile` and `npm ci` in `apps/agent`): agent `tsc` and
`node --test` (60 pass, 0 fail, 11 skipped, with `e1403955`); web `tsc -b` and `bun test` of the 4 changed test files
(21 pass); mobile `tsc` and `bun test` of `guest`, `chat`, `account-api` (37 pass); Rust (SQLite): orbit-domain
`policies` (15), orbit-platform `database` (50) and `backup` (23), orbit-server `guest_access` (1) and `app_smoke` (21).
(`guest_access` and `app_smoke` first failed with `StaticAssets(RevisionMismatch)`: this checkout's `apps/web/dist` was
an old build; a fresh web build fixed it.) Postgres was not run. `orbit-deploy image` built `orbit:2d72c1c` (37 min);
`deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary. A migration rehearsal on a hot copy
gave the same result as the one below.

At the switch: stopped `orbit-agent` and `orbit` at 20:25:17 UTC, created snapshot
`01a1c722-ed80-71dc-81f7-0cd456bf1feb` with the old CLI (`/usr/local/bin/orbit-6bfa8a7`; stored in S3, the verified
download is `/var/backups/orbit/downloads/01a1c722-ed80-71dc-81f7-0cd456bf1feb`) and verified it,
`deploy/backup-rehearsal.sh` with the old binary passed (verify), ran `migrate run` of the new binary on a copy in
`/var/lib/orbit/rehearsal-2d72c1c-switch-*` (1 applied, schema 88, quick-check ok, 0 foreign-key rows, counts
unchanged: 7 users, 1 workspace, 7 memberships (6 member, 1 owner), 7 invitations, 66 task assignees, 62 chat members,
74 thread members, 3 projects, 67 tasks, 53 pages, 745 chat messages, 154 agent inputs; owner check and the 5
`memberships` triggers present; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-2d72c1c.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-2d72c1c`, installed the binary (`/usr/local/bin/orbit-2d72c1c` too) and the new sidecar
`src`, and started `orbit` (20:25:57, ready), then `orbit-agent` (20:26:02). `main` is **not** pushed. `vm-health`
(`/root/ops/vm-health.conf`, old copy `.before-2d72c1c`): `PROD_TAG=2d72c1c`, `ROLLBACK_TAG=6bfa8a7`,
`ROLLBACK_BACKUP=01a1c722-ed80-71dc-81f7-0cd456bf1feb`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks) and `/health/live` 200; `/orbit-build.json` revision `2d72c1c7`; schema 88; live quick-check and
foreign-key checks pass; web `/` 200; `deploy/verify-production.sh` passes against `http://127.0.0.1:8000` with
`X-Forwarded-Proto: https`; sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to
`apps/agent/src` of `2d72c1c7` (the `2026-11-10` entry starts with the Guests line); no log warnings; `vm-health` OK
except the nginx lines of the switch window (65, all 20:25, upstream refused while stopped). Signed-in API check as the
owner ddusi@wellrox.com (temporary session row, 30 min, revoked by `POST /api/v1/auth/logout`, then 401):
`/workspaces` gives Wellrox (owner), chat conversations 12 (6 public, 1 private, 5 DMs), projects 2 (the third row is
deleted), members 7 (6 member, 1 owner). **Not** verified: a signed-in check as a `member` role account, a real guest
invitation and guest sign-in on production, and a Donna answer about what's new (the deployed file was checked).

Rollback (the old binary refuses schema 88: restore the snapshot together with the binary; work after 20:25 UTC is
lost, also any guest invitation made after the deploy). To go back to `6bfa8a7`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-2d72c1c backup verify 01a1c722-ed80-71dc-81f7-0cd456bf1feb && /usr/local/bin/orbit-2d72c1c backup restore 01a1c722-ed80-71dc-81f7-0cd456bf1feb'
sudo install -m 755 /usr/local/bin/orbit-6bfa8a7 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-2d72c1c /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-2d72c1c.tgz
```

After this rollback, set `PROD_TAG=6bfa8a7`, `ROLLBACK_TAG=e3ba2f8`,
`ROLLBACK_BACKUP=01a1c629-5ad6-7167-98d6-3431a1608760` in `/root/ops/vm-health.conf`.

### November 10, 2026 upgrade: step 1c, Connect remote MCP servers with OAuth (schema 87)

`main` fast-forwarded to `0fea68d2` from `423d9dc7` (branch `mcp-oauth-connect`): `9b041c7c` (Agent tools: credential
"Sign in with OAuth (Connect)" for remote MCP servers, e.g. TikTok Social; one shared sign-in per integration, tokens
sealed with the app key and renewed, "Connected as …", grant end date, owner/admin email 14 days before, Reconnect,
Disconnect; callback `GET /api/v1/agent-integrations/oauth/callback`; migration `0087_agent_integration_connect`, SQLite
and Postgres: 6 nullable columns on `agent_integrations` and the table `agent_integration_oauth_states`) and `0fea68d2`
(also try the path-appended RFC 8414 metadata URL), then `6bfa8a7e`: a line on top of the `2026-11-10` "what's new"
entry (OAuth Connect; two older lines of that entry merged to keep 4). `aboutOrbit()` was already updated on the branch
(Agent tools line and "How do I… let you use a service like TikTok"). No new `ORBIT_*` setting; sidecar
`package.json`/`package-lock.json` unchanged (only `src`). `ORBIT_PUBLIC_ORIGIN` is `https://orbit.wellrox.com` (the
OAuth redirect URI base); `https://business-api.tiktok.com/` answers HTTP 301 to the `orbit` user.

Checks before the switch (after `bun install --frozen-lockfile` and `npm ci` in `apps/agent`): web `tsc -b` and `bun test
src/features/agentIntegrations` (4 pass, 0 fail); agent `tsc` and `node --test` (60 pass, 0 fail, 11 skipped). Rust tests
were not run again on `main` (same commits as the branch). `orbit-deploy image` built `orbit:6bfa8a7` (31 min);
`deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 15:52:41 UTC, created snapshot
`01a1c629-5ad6-7167-98d6-3431a1608760` with the old CLI (`/usr/local/bin/orbit-e3ba2f8`) and verified it, ran
`migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-6bfa8a7-*` (1 applied, schema 87, quick-check ok,
0 foreign-key rows, 6 new `oauth_*` columns and the new table; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-6bfa8a7.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-6bfa8a7`, installed the binary (`/usr/local/bin/orbit-6bfa8a7` too) and the new sidecar `src`,
and started `orbit` (15:53:14, ready), then `orbit-agent` (15:53:20). Pushed `main`. `vm-health`
(`/root/ops/vm-health.conf`, old copy `.before-6bfa8a7`): `PROD_TAG=6bfa8a7`, `ROLLBACK_TAG=e3ba2f8`,
`ROLLBACK_BACKUP=01a1c629-5ad6-7167-98d6-3431a1608760`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks) and `/health/live` 200; `/orbit-build.json` revision `6bfa8a7e`; schema 87; live quick-check and
foreign-key checks pass; web `/` 200; `/api/v1/agent-integrations/oauth/callback?state=x&code=y` answers 303 to
`/settings/agentic/workspace?agent_tool_connect=expired` (an unknown path under it is 404); sidecar `/health`
`{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to `apps/agent/src` of `6bfa8a7e`; no log warnings except
rmcp's known "allowed origin without a port"; `vm-health` OK except the nginx lines of the switch window (58, all
15:52–15:53, upstream refused while stopped) and `.git` file owners. **Not** verified: a real TikTok Connect (needs an
admin's sign-in in the browser) and a Donna answer through it.

Rollback (the old binary refuses schema 87: restore the snapshot together with the binary; work after 15:52 UTC is lost,
also any OAuth connection made after the deploy). To go back to `e3ba2f8`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-6bfa8a7 backup verify 01a1c629-5ad6-7167-98d6-3431a1608760 && /usr/local/bin/orbit-6bfa8a7 backup restore 01a1c629-5ad6-7167-98d6-3431a1608760'
sudo install -m 755 /usr/local/bin/orbit-e3ba2f8 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-6bfa8a7 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-6bfa8a7.tgz
```

After this rollback, set `PROD_TAG=e3ba2f8`, `ROLLBACK_TAG=8151a3c`,
`ROLLBACK_BACKUP=01a1c5a4-5127-7421-90cd-a66f0ccfe0cf` in `/root/ops/vm-health.conf`.

### November 10, 2026 upgrade: step 1b, phone chat, Drive click and desktop 0.1.3 (schema 86)

`main` fast-forwarded to `9fb6d301` from `9e690d92` (branch `mobile-chat-fix`): `c6db2c64` (phone chat: cards fit the
screen, Markdown tables wrap and scroll sideways, day chip with a fade, repeated tool lines grouped with a count; no
grey box behind the W in the phone top bar; desktop "Sign in to app" popup fix; desktop 0.1.3) and `9fb6d301` (Drive: a
click opens, only the checkbox or Ctrl/Shift selects), then `e3ba2f86`: lines added to the `2026-11-10` "what's new"
entry (Drive click; phone chat and desktop 0.1.3). `aboutOrbit()` was already updated on the branch. No migration, no
new `ORBIT_*` setting, sidecar `package.json`/`package-lock.json` unchanged (only `src` changed).

Checks before the switch (after `bun install --frozen-lockfile` at the root and `npm ci` in `apps/agent`: the main
checkout had no `@json-render` packages): web `tsc --noEmit` and `bun test src/features/drive src/features/chat
src/lib/markdown.test.tsx src/app/shell` (263 pass, 0 fail); mobile `tsc --noEmit` and `bun test src` (153 pass, 0
fail); agent `tsc` and `node --test` (60 pass, 0 fail, 11 skipped); desktop `cargo test --workspace` (61 pass, 1
ignored). `orbit-deploy image` built `orbit:e3ba2f8`; `deploy/smoke.sh` passed; `orbit config check` passed with the
extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 13:27:22 UTC, created snapshot
`01a1c5a4-5127-7421-90cd-a66f0ccfe0cf` with the old CLI (`/usr/local/bin/orbit-8151a3c`) and verified it, ran
`migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-e3ba2f8-*` (0 applied, schema 86, quick-check
ok, 0 foreign-key rows; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-e3ba2f8.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-e3ba2f8`, installed the binary (`/usr/local/bin/orbit-e3ba2f8` too) and the new sidecar `src`,
and started `orbit` (ready 13:27:57), then `orbit-agent`. Pushed `main` and tag `desktop-v0.1.3`. `vm-health`
(`/root/ops/vm-health.conf`, old copy `.before-e3ba2f8`): `PROD_TAG=e3ba2f8`, `ROLLBACK_TAG=8151a3c`,
`ROLLBACK_BACKUP=01a1c5a4-5127-7421-90cd-a66f0ccfe0cf`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks); `/orbit-build.json` revision `e3ba2f86`; schema 86; live quick-check and foreign-key checks pass; web `/`
and `/logo.svg` 200; sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to `apps/agent/src`
of `e3ba2f86`; no warnings in the logs; `vm-health` OK except the nginx lines of the switch window, the build-session
test instance and `.git` file owners. Browser on production at 390 px (temporary UUID v7 session row for
ddusi@wellrox.com, revoked by `POST /api/v1/auth/logout` (204); headless Chromium through `socat` on 127.0.0.1:8443):
Donna's DM with a Markdown table (the table scrolls sideways in its box, the page stays 390 px wide), the phone top bar
W with no box, Drive: a click on a folder opens it and a click on a file opens the preview, no selection. Console: the
known service worker 400 and one 404 (resource not identified). Screenshots:
`/root/.local/share/com.jean.desktop/pasted-images/orbit-1b-prod-*.png`.
Desktop downloads: tag `desktop-v0.1.3` (on `e3ba2f86`) started Desktop run
[42824960498](https://github.com/DaveDushi/orbit/actions/runs/42824960498) (test, windows and manifest passed, macos
skipped); `deploy/desktop-downloads.sh 42824960498` put `Orbit-0.1.3-windows-x64-setup.exe` (sha256 `e4da3e1c…`),
`Orbit-0.1.3-windows-x64.zip` (`9d5e96aa…`) and `latest.json` (version 0.1.3, Windows only) in
`/srv/orbit-downloads/desktop/` and removed the 0.1.2 files. Through the local nginx: `latest.json` 200
`application/json`, `no-cache`; both files download with the sha256 of `latest.json`. **Not** verified: the installer
and the "Sign in to app" popup on a real Windows PC.

Rollback (same schema 86: the old binary reads it, no restore needed). To go back to `8151a3c`:

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-8151a3c /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-e3ba2f8 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Data back to 13:27 UTC, only if needed (work after it is lost), with both services stopped:
# sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-8151a3c backup verify 01a1c5a4-5127-7421-90cd-a66f0ccfe0cf && /usr/local/bin/orbit-8151a3c backup restore 01a1c5a4-5127-7421-90cd-a66f0ccfe0cf'
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-e3ba2f8.tgz
```

After this rollback, set `PROD_TAG=8151a3c`, `ROLLBACK_TAG=49954a2`,
`ROLLBACK_BACKUP=01a1c509-3a31-7732-8323-b52e2f8836cf` in `/root/ops/vm-health.conf`. The desktop 0.1.3 downloads can
stay (the server does not use them).

### November 10, 2026 upgrade: release step 1, upstream fixes and the phone settings menu (schema 86)

`main` fast-forwarded to `8151a3c7` from `50396704` (branch `badge-drive-tab`): `4dfc6657` (Drive replaces Mail in the
phone dock), `ec04712d` (desktop 0.1.2: unread number on the Windows taskbar overlay), nine coollabsio/orbit commits
cherry-picked with `-x` (`fc850b10` next free project key, `1ef45408` comment trim and no blank page on comment send
(without upstream's math sanitizer), `30766fcf` bulk changes in each task's activity, `5cbc496e` phone settings menu
(merged with our classic-UI sub-navigation, which a phone menu replaces), `c53ea121` GitHub closed issues and merged
PRs to Done (by hand, without upstream's trial-limit test), `ee9cecf5` ring spinner (our W loader in
`OrbitUnavailable.tsx` stays; mobile notes get `loading`), `fd5c3c1c` and `507ad808` board virtualization (no "Show
more"), `71e714ab` plain background), and `8151a3c7`: `ChangesAssociations=yes` in the Windows installer, two tests
that upstream left broken by its own changes, `aboutOrbit()` and the `2026-11-10` "what's new" entry. Not taken: the
import group, the mobile/Expo group, version bumps, `5821bc44` (guest role, a later step). No migration, no new
`ORBIT_*` setting, sidecar `package-lock.json` unchanged (only `src/prompt.ts` and `src/whats-new.md` changed).

Checks before the switch: web `tsc --noEmit` and `bun test src/features/tasks src/features/settings src/app/shell
src/components/ui` (512 pass; 2 fail in `TaskList.test.tsx`, the same 2 fail on `50396704`); mobile `tsc --noEmit` and
`bun test src` (152 pass; iOS bundle not built: no Metro server runs); agent `tsc` and `node --test` (59 pass, 0 fail,
11 skipped); server `tasks_api`, `integrations_api`, `chat_api` on SQLite and Postgres (141 pass each) and
`--lib sanitize` (15 pass). Browser e2e against a local seeded server (screenshots
`/root/.local/share/com.jean.desktop/pasted-images/orbit-step1-*.png`). `orbit-deploy image` built `orbit:8151a3c`
before the merge and reused it after the fast-forward; `deploy/smoke.sh` passed; `orbit config check` passed with the
extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 10:37:58 UTC, created snapshot
`01a1c509-3a31-7732-8323-b52e2f8836cf` (S3 bucket; the verified copy is in
`/var/backups/orbit/downloads/01a1c509-3a31-7732-8323-b52e2f8836cf`) with the old CLI (`/usr/local/bin/orbit-49954a2`)
and verified it, ran `migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-8151a3c-*` (0 applied,
schema current, quick-check ok, 0 foreign-key rows; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-8151a3c.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-8151a3c`, installed the binary (`/usr/local/bin/orbit-8151a3c` too) and the new sidecar `src`,
and started `orbit` (ready 10:38:40), then `orbit-agent`. `vm-health` (`/root/ops/vm-health.conf`, old copy
`.before-8151a3c`): `PROD_TAG=8151a3c`, `ROLLBACK_TAG=49954a2`, `ROLLBACK_BACKUP=01a1c509-3a31-7732-8323-b52e2f8836cf`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks); `/orbit-build.json` revision `8151a3c7`; schema 86; live quick-check and foreign-key checks pass; web `/`
and `/logo.svg` 200; sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to `apps/agent/src`
of `8151a3c7`. Logs: only the rmcp "allowed origin without a port" warning and Node's SQLite ExperimentalWarning, both
also with `49954a2`. **Not** verified: a signed-in browser check on production.
Desktop downloads: tag `desktop-v0.1.2` (on `22920080`) started Desktop run
[42801038457](https://github.com/DaveDushi/orbit/actions/runs/42801038457) (test, windows and manifest passed, macos
skipped); `deploy/desktop-downloads.sh 42801038457` put `Orbit-0.1.2-windows-x64-setup.exe` (sha256 `06facd7c…`),
`Orbit-0.1.2-windows-x64.zip` (`55491790…`) and `latest.json` (version 0.1.2, Windows only) in
`/srv/orbit-downloads/desktop/` and removed the 0.1.1 files. Through the local nginx: `latest.json` 200
`application/json`, `no-cache`; both files download with the sha256 of `latest.json`. The public URLs answer 307 to the
exe.dev login without an exe.dev session. **Not** verified: the installer on a real Windows PC.

Rollback (same schema 86: the old binary reads it, no restore needed). To go back to `49954a2`:

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-49954a2 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-8151a3c /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Data back to 10:37 UTC, only if needed (work after it is lost), with both services stopped:
# sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-49954a2 backup verify 01a1c509-3a31-7732-8323-b52e2f8836cf && /usr/local/bin/orbit-49954a2 backup restore 01a1c509-3a31-7732-8323-b52e2f8836cf'
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-8151a3c.tgz
```

After this rollback, set `PROD_TAG=49954a2`, `ROLLBACK_TAG=f668385`,
`ROLLBACK_BACKUP=01a1c171-6545-7502-b5ce-5a5090ab8bdd` in `/root/ops/vm-health.conf`.

### November 9, 2026 upgrade: the "W" logo and the Windows desktop app downloads (schema 86)

`main` fast-forwarded to `49954a2f` from `3a7ce95f`: the `desktop-rune` branch (the desktop app: the web UI in a
native window with tray, notifications, badge, Windows installer; parts 1-4 and `70bf91f9`, `c8753f1a`) and
`49954a2f`: the logo is a pixel "W" (Wellrox fork) from one source, `apps/web/public/logo.svg`;
`scripts/logo-icons.sh` makes the favicons, PWA/Apple icons, the desktop tray PNG and `orbit.ico`. The Desktop workflow
builds macOS only on request, and `latest.json` needs only the Windows job; desktop 0.1.1;
`deploy/desktop-downloads.sh`; "Download desktop app" in the account menu (Windows browsers, not inside the app).
`aboutOrbit()` names the W logo and the download link; the 4th line of the `2026-11-09` "what's new" entry names them.
No migration, no new `ORBIT_*` setting, sidecar `package-lock.json` unchanged (only `src/prompt.ts` and
`src/whats-new.md` changed; the new `src` was copied over a copy of the old code).

Checks before the switch: desktop `cargo test --workspace` (57 pass, with
`the_windows_only_file_of_the_desktop_workflow_reads`); web `tsc --noEmit`, `UserMenu.test.tsx` and `favicon.test.ts`
(4 pass); mobile `tsc --noEmit` and `bun test src` (151 pass; iOS bundle not built: no Metro server runs); agent
`tsc` and `node --test` (59 pass, 0 fail, 11 skipped). `orbit-deploy image` built `orbit:49954a2` before the merge and
reused it after the fast-forward; `deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 17:53:16 UTC, created snapshot
`01a1c171-6545-7502-b5ce-5a5090ab8bdd` with the old CLI (`/usr/local/bin/orbit-f668385`) and verified it, ran
`migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-49954a2-*` (0 applied, quick-check ok, 0
foreign-key rows; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-49954a2.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-49954a2`, installed the binary (`/usr/local/bin/orbit-49954a2` too) and the new sidecar
`src`, added the nginx `/downloads/desktop/` location (`nginx -t` ok, reload), and started `orbit` (ready 17:53:42),
then `orbit-agent`. Pushed `main`. `vm-health` (`/root/ops/vm-health.conf`): `PROD_TAG=49954a2`,
`ROLLBACK_TAG=f668385`, `ROLLBACK_BACKUP=01a1c171-6545-7502-b5ce-5a5090ab8bdd`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks); `/orbit-build.json` revision `49954a2f`; live quick-check and foreign-key checks pass; web `/` 200;
`/logo.svg` and `/favicon.svg` are the W; sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal
to `apps/agent/src` of `49954a2f`; no warnings in the logs. Browser on production (temporary UUID v7 session row for
ddusi@wellrox.com, revoked by `POST /api/v1/auth/logout` (204); headless Chromium through `socat` on 127.0.0.1:8443):
the phone top bar shows the W, the account menu (Windows user agent) shows "Download desktop app", which opens
`/downloads/desktop/`. Only console error: the known service worker 400. The sign-in page has no logo (none since the
Coolify-style restyle `2fef22c3`). Screenshots in `/root/.local/share/com.jean.desktop/pasted-images/`:
`desktop-w-icons.png`, `desktop-w-icons-actual-size.png`, `web-w-signin.png`, `web-w-phone-topbar.png`,
`web-w-phone-topbar-zoom.png`, `web-w-phone-sidebar.png`, `web-w-account-menu.png`, `web-w-downloads-page.png`.
Desktop downloads: tag `desktop-v0.1.1` started Desktop run
[42669076371](https://github.com/DaveDushi/orbit/actions/runs/42669076371) (test, windows and manifest passed, macos
skipped); `deploy/desktop-downloads.sh 42669076371` put `Orbit-0.1.1-windows-x64-setup.exe` (sha256 `6a39bfd9…`),
`Orbit-0.1.1-windows-x64.zip` (`57ec2ae5…`) and `latest.json` (version 0.1.1, Windows only) in
`/srv/orbit-downloads/desktop/`. Through the local nginx: `latest.json` 200 `application/json`, `no-cache`; both files
download with the sha256 of `latest.json`. The public URL answers 307 to the exe.dev login without an exe.dev session,
like every Orbit page. **Not** verified: a download through the public URL with an exe.dev session, and the installer on
a real Windows PC (the workflow installed and uninstalled it on its Windows runner).

Rollback (same schema 86: the old binary reads it, no restore needed). To go back to `f668385`:

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-f668385 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-49954a2 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Data back to 17:53 UTC, only if needed (work after it is lost), with both services stopped:
# sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-f668385 backup verify 01a1c171-6545-7502-b5ce-5a5090ab8bdd && /usr/local/bin/orbit-f668385 backup restore 01a1c171-6545-7502-b5ce-5a5090ab8bdd'
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-49954a2.tgz
```

After this rollback, set `PROD_TAG=f668385`, `ROLLBACK_TAG=4eb9a16`,
`ROLLBACK_BACKUP=01a1c082-e2b9-7515-a956-d7c5cc81b6bf` in `/root/ops/vm-health.conf`. The nginx downloads location
can stay (the old binary does not use `/downloads/`).

### November 9, 2026 upgrade: Donna's media sandbox, the version and what is new, ecommerce app icons (schema 86)

`main` fast-forwarded to `f6683850` from `accd0e4d`. The `donna-media` branch had `a6b7e3f8` and `917aa551` (Donna
looks at and edits images, videos and scanned PDFs from Drive in a sandbox, `deploy/donna-sandbox/`), and merged
`donna-knowledge` (`f34bf62c`, Donna knows the deployed version and what is new; merge `21671c50`, conflict in
`apps/agent/src/tools.ts`: both the `orbit-about` section with the sandbox flag and the new `orbit-version` section
kept) and `app-icons` (`7caba27b`, 16 ecommerce icons in the app icon picker; merge `0bcdc06e`). `f6683850` adds the
icons to `aboutOrbit()` and the "what's new" entry: the `2026-11-09` entry of `apps/agent/src/whats-new.md` now has 4
lines (media sandbox; time, date and version; cards; ecommerce icons and the phone top bar). No migration, no new
`ORBIT_*` setting, `package-lock.json` of the sidecar unchanged.

Checks before the switch: agent `tsc` and `node --test` (59 pass, 0 fail, 11 skipped); `cargo test -p orbit-server
--lib apps::` (6 pass, with `the_icons_equal_the_web_list_and_include_the_default`); web `tsc --noEmit`.
`orbit-deploy image` built `orbit:f668385` before the merge (label = the full commit) and reused it after the
fast-forward; `deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 13:32:45 UTC, created snapshot
`01a1c082-e2b9-7515-a956-d7c5cc81b6bf` with the old CLI (`/usr/local/bin/orbit-4eb9a16`) and verified it, ran
`migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-f668385-*` (0 applied, schema 86, quick-check
ok, 0 foreign-key rows, counts unchanged: 6 users, 1 workspace, 3 projects, 65 tasks, 47 pages, 649 chat messages,
128 agent inputs; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-f668385.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-f668385`, installed the binary and the new sidecar code, and started `orbit` (ready
13:33:11), then `orbit-agent`. The old executable is `/usr/local/bin/orbit-4eb9a16`; the new one is also kept as
`/usr/local/bin/orbit-f668385`. Pushed `main`. Then `sudo deploy/donna-sandbox/setup.sh` (installed bubblewrap,
ffmpeg, imagemagick, ghostscript, poppler-utils and libimage-exiftool-perl; needrestart deferred the restarts of
docker, jean-server, dbus and systemd-logind, not done) and `systemctl restart orbit-agent` (13:33:41).
`vm-health` (`/root/ops/vm-health.conf`): `PROD_TAG=f668385`, `ROLLBACK_TAG=4eb9a16`,
`ROLLBACK_BACKUP=01a1c082-e2b9-7515-a956-d7c5cc81b6bf`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks); `/orbit-build.json` revision `f6683850`; schema 86; live quick-check and foreign-key checks pass; web `/`
200; sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to `apps/agent/src` of
`f6683850`; `/run/orbit-donna/sandbox.sock` (root:orbit-agent, 0660), `orbit-donna.socket` active, `orbit-agent` has
`AGENT_SANDBOX_SOCKET`; no log errors (only the known rmcp origin warning and the node SQLite warning).
**Real-model check on production:** the same way as the 4eb9a16 check (a temporary UUID v7 session row for
ddusi@wellrox.com, 2 h expiry, revoked by `POST /api/v1/auth/logout` (204) after the check; headless Chromium through
`socat` on 127.0.0.1:8443). In the Donna DM:
- "look at the Drive image wellrox-pushup-challenge-story-1.png …" (message `01a1c084-d5ae-740a-92ff-d20710555e79`):
  "A blush-pink Wellrox push-up challenge giveaway graphic with the logo at the top. It advertises a full 4-band
  premium fabric set for one random winner, with entry closing August 23 at 12 PM ET. The bottom displays
  challenge.wellrox.com, plus eligibility and entry details." with the status "Looking at 1 image(s)"; the sandbox made
  one `/work` image in `/var/lib/orbit-donna/work`.
- "which Orbit version runs here, and what is new?" (message `01a1c085-34f7-7149-a278-570ea8dc8a69`): "Orbit runs
  f668385, deployed November 9, 2026", then the 4 lines of the new entry.

Only console error: the known service worker 400. Screenshots:
`/root/.local/share/com.jean.desktop/pasted-images/donna-media-prod-image.png` and `donna-media-prod-version.png`.
**Not** verified: a video or scanned PDF on production, a media edit saved to Drive, the icon picker in the browser,
and the phone app.

Rollback (same schema 86: the old binary reads it, no restore needed). To go back to `4eb9a16`:

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-4eb9a16 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-f668385 /opt/orbit-agent
sudo deploy/donna-sandbox/setup.sh --uninstall   # from a checkout that has it; removes the sandbox and its /work data
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Data back to 13:32 UTC, only if needed (work after it is lost), with both services stopped:
# sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-4eb9a16 backup verify 01a1c082-e2b9-7515-a956-d7c5cc81b6bf && /usr/local/bin/orbit-4eb9a16 backup restore 01a1c082-e2b9-7515-a956-d7c5cc81b6bf'
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-f668385.tgz
```

After this rollback, set `PROD_TAG=4eb9a16`, `ROLLBACK_TAG=b1ad159`,
`ROLLBACK_BACKUP=01a1bfde-6379-76a0-921b-f55b526c059a` in `/root/ops/vm-health.conf`. To turn off only the sandbox
and keep f668385: `sudo deploy/donna-sandbox/setup.sh --uninstall && sudo systemctl restart orbit-agent` (Donna then
has no media tools).

### November 9, 2026 upgrade: the phone top bar stays visible on the chat list (schema 86, web only)

`main` merged `chat-topbar` (`13b5ba4e`, based on `39f7fdf0`) with merge commit `4eb9a16e` (`main` had `b1ad1597` and
the docs commit `19812b2f`). Web only: `ChatPage.tsx` pulls the page up into the top safe area only on a conversation
path (`isChatConversationPath`), and `ChatSidebar.tsx` drops its own top inset padding. No migration, no new
`ORBIT_*` setting, no change in `apps/agent` (`/opt/orbit-agent/src` equal to `apps/agent/src`, so the sidecar code
was not replaced), `aboutOrbit()` unchanged (bug fix).

Checks before the switch: `orbit-deploy image` built `orbit:4eb9a16` in the background (label = the full merge
commit); `deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 10:33:05 UTC, created snapshot
`01a1bfde-6379-76a0-921b-f55b526c059a` with the old CLI (`/usr/local/bin/orbit-b1ad159`) and verified it, ran
`migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-4eb9a16-*` (0 applied, schema 86, quick-check
ok, 0 foreign-key rows, counts unchanged: 6 users, 1 workspace, 3 projects, 65 tasks, 47 pages, 637 chat messages,
122 agent inputs; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-4eb9a16.tgz`, installed the binary, and started `orbit` (ready 10:33:27),
then `orbit-agent`. The old executable is `/usr/local/bin/orbit-b1ad159`; the new one is also kept as
`/usr/local/bin/orbit-4eb9a16`. `vm-health` (`/root/ops/vm-health.conf`): `PROD_TAG=4eb9a16`,
`ROLLBACK_TAG=b1ad159`, `ROLLBACK_BACKUP=01a1bfde-6379-76a0-921b-f55b526c059a`. Pushed `main`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks); `/orbit-build.json` revision `4eb9a16`; schema 86; live quick-check and foreign-key checks pass; web `/`
200; sidecar `/health` `{"ok":true,"mock":false}`; no log errors (only the known rmcp origin warning and the node
SQLite warning). **Phone web check on production:** no saved login, so a temporary UUID v7 session row for
ddusi@wellrox.com (2 h expiry, inserted live with `busy_timeout`), revoked by `POST /api/v1/auth/logout` (204,
`revoked_at` set) after the check; headless Chromium 390x844 through `socat` on 127.0.0.1:8443 with
`Emulation.setSafeAreaInsetsOverride` top 47 px. `/chat`: the top bar (Wellrox, bell, avatar) is at 47-108 px, the
chat page starts at 108 px. `/chat/unreads`: no top bar, the chat page fills 0-844 px. Only console error: the known
service worker 400. Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/chat-topbar-prod.png` and
`chat-topbar-prod-conversation.png`. **Not** verified: the phone app.

Rollback (same schema 86: the old binary reads it, no restore needed). To go back to `b1ad159`:

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-b1ad159 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Data back to 10:33 UTC, only if needed (work after it is lost), with both services stopped:
# sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-b1ad159 backup verify 01a1bfde-6379-76a0-921b-f55b526c059a && /usr/local/bin/orbit-b1ad159 backup restore 01a1bfde-6379-76a0-921b-f55b526c059a'
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-4eb9a16.tgz
```

Then set `PROD_TAG=b1ad159`, `ROLLBACK_TAG=9f790ab`, `ROLLBACK_BACKUP=01a1bfc0-de4a-7367-95f9-ba6f131f295d` in
`/root/ops/vm-health.conf`.

### November 9, 2026 upgrade: Donna knows the sender's current time (schema 86, no migration)

`main` merged `donna-time` (`3a36a9c7`, based on `9f790ab3`) with merge commit `b1ad1597` (`main` had the docs commit
`39f7fdf0`). `frame()` starts each new input with the sender's local time (`[Mon 2026-11-09 12:01, Asia/Jerusalem]`,
from `users.timezone`; UTC if none); the internal people endpoint (`apps/server/src/agent/routes.rs`) now returns
`timezone`. The system prompt has no time in it, only the fixed `TIME_RULE` (`apps/agent/src/prompt.ts`), so its cache
stays. No migration, no new `ORBIT_*` setting, `package-lock.json` unchanged (the new sidecar's `npm ci --omit=dev`
gave the same `node_modules/.package-lock.json`).

Checks before the switch: agent `tsc` and `node --test` (49 pass, with "the system prompt is the same at any time":
the prompt at 2026-11-09 08:03Z and 2027-03-01 23:30Z is identical); `agent_api` (14) on SQLite and Postgres.
`orbit-deploy image` built `orbit:b1ad159` (label = the full merge commit; the first try died with the 10-minute tool
timeout, the background run finished); `deploy/smoke.sh` passed; `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 10:00:50 UTC, created snapshot
`01a1bfc0-de4a-7367-95f9-ba6f131f295d` with the old CLI and verified it, ran `migrate run` of the new binary on a copy
in `/var/lib/orbit/rehearsal-b1ad159-switch-*` (0 applied, schema 86, quick-check ok, 0 foreign-key rows, counts
unchanged: 6 users, 1 workspace, 3 projects, 65 tasks, 47 pages, 635 chat messages, 121 agent inputs; deleted
afterwards), saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-b1ad159.tgz`, kept the old sidecar
code as `/opt/orbit-agent.before-b1ad159`, installed the binary and the new sidecar code, and started `orbit` (ready
10:01:18), then `orbit-agent`. The old executable is `/usr/local/bin/orbit-9f790ab`; the new one is also kept as
`/usr/local/bin/orbit-b1ad159`. `vm-health` (`/root/ops/vm-health.conf`): `PROD_TAG=b1ad159`, `ROLLBACK_TAG=9f790ab`,
`ROLLBACK_BACKUP=01a1bfc0-de4a-7367-95f9-ba6f131f295d`. Pushed `main`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks); `/orbit-build.json` revision `b1ad159`; schema 86; live quick-check and foreign-key checks pass; web `/`
200; sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to `apps/agent/src` of `b1ad1597`;
no log errors. **Real-model date on production:** the same way as the 9f790ab check (a temporary UUID v7 session row
for ddusi@wellrox.com inserted while Orbit was stopped, 2 h expiry, revoked by `POST /api/v1/auth/logout` (204) after
the check; headless Chromium through `socat` on 127.0.0.1:8443). In the Donna DM (question message
`01a1bfc1-d7b7-762e-8f17-220235d6bed9`, 10:01 UTC = 12:01 in Jerusalem) "what is today's date and weekday, and what
date is next Friday?" gave "Today is Monday, November 9, 2026; next Friday is November 13, 2026 (Asia/Jerusalem)."
(correct). Only console error: the known service worker 400. Screenshot:
`/root/.local/share/com.jean.desktop/pasted-images/donna-time-prod.png`. **Not** verified: the phone app.

Rollback (same schema 86: the old binary reads it, no restore needed). To go back to `9f790ab`:

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-9f790ab /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-b1ad159 /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Data back to 10:00 UTC, only if needed (work after it is lost), with both services stopped:
# sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-9f790ab backup verify 01a1bfc0-de4a-7367-95f9-ba6f131f295d && /usr/local/bin/orbit-9f790ab backup restore 01a1bfc0-de4a-7367-95f9-ba6f131f295d'
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-b1ad159.tgz
```

Then set `PROD_TAG=9f790ab`, `ROLLBACK_TAG=0e1cbcc`, `ROLLBACK_BACKUP=01a1bf84-ed4d-762a-a81e-1338a01f24c6` in
`/root/ops/vm-health.conf`.

### November 9, 2026 upgrade: Donna's interactive cards (schema 86)

`main` fast-forwarded from `e202fd80` (production `0e1cbcc9`) to `9f790ab3` (`a8f75065`: Donna answers with
interactive cards, `show_ui` and json-render; `9f790ab3`: live cards through SpecStream, card clicks without a chat
message, native phone cards). Migrations `0085_agent_card_actions` (SQLite rebuilds `agent_inputs` for kind `action`)
and `0086_agent_hidden_actions` (SQLite rebuilds `agent_inputs` again without the `chat_messages` foreign key; Postgres
drops `agent_inputs_message_id_fkey`). No new `ORBIT_*` setting. The sidecar `package-lock.json` changed: the new
sidecar has its own `npm ci --omit=dev` (55 modules, new `@json-render` and `zod`; this VM has no `npm` next to
`/opt/orbit-node`, so it ran `/root/.local/node/lib/node_modules/npm/bin/npm-cli.js` with `/opt/orbit-node/bin/node`).
`aboutOrbit()` in `apps/agent/src/prompt.ts` names the live cards, the clicks without a chat message, "Sent" and the
phone cards.

Checks before the switch: agent `tsc` and `node --test` (47 pass); SQLite and Postgres: `agent_api` (14), `app_smoke`
(21), `openapi_contract` (19), orbit-platform `database` (23) and `backup` (49). (`app_smoke` first failed with
`StaticAssets(RevisionMismatch)` because the worktree's `apps/web/dist` was an old build; a fresh web build fixed it,
the image builds its own.) `orbit-deploy image` built `orbit:9f790ab` before the merge (label = the full commit) and
reused it after the fast-forward; `deploy/smoke.sh` passed twice; `orbit config check` passed with the extracted
binary. An early migration rehearsal on a hot copy gave the same result as the one below.

At the switch: stopped `orbit-agent` and `orbit` at 08:55:22 UTC, created snapshot
`01a1bf84-ed4d-762a-a81e-1338a01f24c6` with the old CLI and verified it, ran `migrate run` of the new binary on a copy
in `/var/lib/orbit/rehearsal-9f790ab-switch-*` (2 applied, schema 86, quick-check ok, 0 foreign-key rows, counts
unchanged: 6 users, 1 workspace, 3 projects, 65 tasks, 47 pages, 622 chat messages, 0 API tokens, 112 agent inputs
(0 pending), 537 Drive nodes; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-9f790ab.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-9f790ab`, installed the binary and the new sidecar code, and started `orbit` (ready
08:55:28), then `orbit-agent`. The old executable is `/usr/local/bin/orbit-0e1cbcc`; the new one is also kept as
`/usr/local/bin/orbit-9f790ab`. `vm-health` (`/root/ops/vm-health.conf`): `PROD_TAG=9f790ab`, `ROLLBACK_TAG=0e1cbcc`,
`ROLLBACK_BACKUP=01a1bf84-ed4d-762a-a81e-1338a01f24c6`. Pushed `main`. Stopped the gen-UI test servers on
127.0.0.1:18741/18742 and 18761/18762 (`/tmp/orbit-genui-e2e`, `/tmp/orbit-genui-v2` and their sidecars).

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness
(all checks); `/orbit-build.json` revision `9f790ab`; schema 86; live quick-check and foreign-key checks pass; web `/`
200; sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to `apps/agent/src` of `9f790ab3`;
no log errors (only rmcp's known "allowed origin without a port"; nginx "connection refused" only during the 6 s
restart). **Real-model card on production:** a temporary session row for ddusi@wellrox.com (inserted while Orbit was
stopped, 2 h expiry, revoked by `POST /api/v1/auth/logout` after the check; a session id must be a UUID v7), headless
Chromium through a local TLS hop (`socat` on 127.0.0.1:8443 to nginx, `X-Forwarded-Proto: https` added by the
browser context). In the Donna DM (question message `01a1bf86-6aa9-753a-866b-264bcc542729`, 08:56:59) a short question gave a card "Production card check"
that built live (`aria-busy`), with buttons "Works" and "Broken"; the click on "Works" showed "Sent", made one
`agent_inputs` row of kind `action` with its own id (acked) and **no** chat message of the user, and Donna answered
"Confirmed—cards and button replies work on production." "Sent" stays after a reload. No page errors (the one console
400 is the service worker script, which does not get the test's added header; `/sw.js` is 200 through HTTPS).
Screenshots: `/root/.local/share/com.jean.desktop/pasted-images/donna-gen-ui-prod-{1-card,2-sent,3-reply}.png`.
**Not** verified: the phone app against production.

Rollback (the old binary cannot read schema 86: restore the snapshot together with the binary; work after 08:55 UTC
is lost, also chat messages). To go back to `0e1cbcc`:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-0e1cbcc backup verify 01a1bf84-ed4d-762a-a81e-1338a01f24c6 && /usr/local/bin/orbit-0e1cbcc backup restore 01a1bf84-ed4d-762a-a81e-1338a01f24c6'
sudo install -m 755 /usr/local/bin/orbit-0e1cbcc /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-9f790ab /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-9f790ab.tgz
```

Then set `PROD_TAG=0e1cbcc`, `ROLLBACK_TAG=025fffe`, `ROLLBACK_BACKUP=01a1b779-fdac-7724-b377-016a1385d2e4` in
`/root/ops/vm-health.conf`.

### November 7, 2026 upgrade: wellrox-cloud import fix, Donna's Drive tools (schema 84), and the wellrox-cloud import

`main` from `015d4de7` (production `025fffe9`) to the merge commit `0e1cbcc9`: `import-guard-fix` (`e7a04eb6`: the
import takes the Worker keys `blobs/<22-character id>`; the attachment cleanup and mover list only
`blobs/{workspace_id}/…`, before they could delete those objects; the import no longer logs the dump) and `donna-drive`
(`aff5c091`, `5b14027d`, `f6a6f2bd`: Donna's Drive tools, trash and public links only after the driver's
server-checked yes). Its migration `0076_agent_drive_approvals` was renumbered to `0084` (SQLite and Postgres). No new
`ORBIT_*` setting. The sidecar `package-lock.json` did not change, so the new sidecar reuses the old `node_modules`.

Checks before the switch: agent `tsc` and `node --test` (41 pass); SQLite and Postgres: `drive_import` (4), `agent_drive`
(3), `agent_integrations` (17), `app_smoke` (20; `embedded_web_build_is_sent_precompressed…` fails locally because the
working tree's `apps/web/dist` has no `.br` files, not in the image), orbit-platform `object_storage`, `database`, `backup`,
and the `drive_import` unit tests; `clippy -p orbit-server --all-targets -D warnings`. `orbit-deploy image` built
`orbit:0e1cbcc` (image `sha256:2e90ceec366db1ef25e9cd1f41bc5a395d5fe960bf335ef7d111dd0e32d705fe`, label = the full
commit), `deploy/smoke.sh` passed, and `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 19:26:27 UTC, created snapshot `01a1b779-fdac-7724-b377-016a1385d2e4`
with the old CLI and verified it, ran `migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-0e1cbcc-*`
(1 applied, schema 84, quick-check and foreign-key checks pass, counts unchanged; deleted afterwards), saved the sidecar
data as `/var/backups/orbit-agent/orbit-agent-before-0e1cbcc.tgz`, kept the old sidecar code as
`/opt/orbit-agent.before-0e1cbcc`, installed the binary and the new sidecar code, and started `orbit` (ready 19:26:53),
then `orbit-agent`. The old executable is `/usr/local/bin/orbit-025fffe`; the new one is also kept as
`/usr/local/bin/orbit-0e1cbcc`. `vm-health`: `PROD_TAG=0e1cbcc`, `ROLLBACK_TAG=025fffe`. Pushed `main`.

The wellrox-cloud import (workspace `01a13079-d065-729b-917b-e30d8d9aa51c`, Drive bucket `wellrox-files`, no prefix):
stopped both services at 19:27:14, created and verified snapshot `01a1b77a-b5b8-7087-8de4-b1805e8941bb`, gave `orbit` a
private copy of the dump. Dry run (stderr empty, so no dump text; deleted): 60 folders below `/wellrox-cloud/` (the
Worker's `root` becomes `/wellrox-cloud/` itself: 61 folder nodes in the dump), 473 files, 8,833,106,462 bytes, 0 in the
trash, 197 left out (purged in the Worker), 0 missing objects, 0 refused keys, 0 name conflicts, 0 size differences.
The real run (19:28:18–19:28:47) gave the same report and made its own snapshot `01a1b77b-af48-73a5-9de3-6c2b07f0ebb7`.
Started `orbit` and `orbit-agent` at 19:29:05. The dump and its copy are deleted.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness (all
checks); `/orbit-build.json` revision `0e1cbcc`; schema 84; live quick-check and foreign-key checks pass; counts unchanged
except Drive (6 users, 1 workspace, 3 projects, 63 tasks, 43 pages, 596 chat messages, 0 API tokens; Drive nodes 3 → 537:
534 `wellrox_cloud` nodes, 61 folders and 473 files under `/wellrox-cloud/`, 8,833,106,462 bytes, 0 trashed; 473 Drive
blobs, 462 of them `blobs/<id>`); sidecar `/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to
`apps/agent/src` of `0e1cbcc9`; no log warnings after the import except rmcp's known "allowed origin without a port".
On a copy of the imported database served by the new binary in a network namespace: `/drive` lists `wellrox-cloud`, the
folder opens (breadcrumb, `Rachel Uploads`), no page errors, and the download API gave `wellrox-files` URLs for 4 files;
outside the namespace a 16-byte ranged GET of each returned 206 with the right total size and file signature (MP4, MOV
under `Rachel Uploads/`, JPEG, PNG). The copy server stops itself after ~15 s without network (attachment reconcile
cannot reach S3). **Not** verified: a Donna Drive answer (needs a person's mention on production), any signed-in page
on production itself. Nothing in the R2 bucket was deleted or changed.

Rollback (the old binary cannot read schema 84: restore a snapshot together with the binary; work after the snapshot is
lost). To undo only the import, restore `01a1b77a-b5b8-7087-8de4-b1805e8941bb` with the new binary (schema 84, before
the import). A restore changes no R2 object. `025fffe` lists all of `blobs/` only in the installation bucket
(`wellrox-orbit-backups`), so it does not touch the Worker's `blobs/<id>` in the workspace bucket `wellrox-files`; never
make `wellrox-files` the installation bucket with it. To go back to `025fffe` fully:

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-025fffe backup verify 01a1b779-fdac-7724-b377-016a1385d2e4 && /usr/local/bin/orbit-025fffe backup restore 01a1b779-fdac-7724-b377-016a1385d2e4'
sudo install -m 755 /usr/local/bin/orbit-025fffe /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-0e1cbcc /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-0e1cbcc.tgz
```

### November 6, 2026 upgrade: upstream port, Drive sidebar and Donna's knowledge (schema 83)

`main` from `35780dc` to the merge commit `025fffe9` (`drive-sidebar`). Shipped: the upstream port (API tokens with one
`scopes` column, all-projects tokens and MCP grants, a public REST API for tokens, chat incoming webhooks with Block Kit
and buttons, MCP `search_messages` and sub-issue tools, OAuth consent access per resource, Agentic moved to workspace
settings, 413 for big bodies and other fixes), the Drive folder tree in the app sidebar, and Donna's knowledge of this
release (`apps/agent/src/{agent,prompt,tools}.ts`). Migrations 0076–0083. No new `ORBIT_*` setting. The sidecar
`package-lock.json` did not change, so the new sidecar copy reuses the `node_modules` of the old one (no npm on this VM).

Checks before the switch: web `tsc` and 62 Drive/shell tests on the merged head. `orbit-deploy image` built
`orbit:025fffe` (image `sha256:d55b6176c56083450d0cea32f24c6019f9a347ec67f146ea8cff3c6dd00a2ac0`, label
`org.orbit.clean-revision` = the full commit, orbit-server compile 26 min; a first attempt was canceled with its
session), `deploy/smoke.sh` passed, and `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 14:36:39 UTC, created snapshot `01a1b14a-509c-741d-9ba9-30cabd4eb5d1`
with the old CLI and verified it, ran `migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-025fffe-*`
(8 applied, schema 83, quick-check and foreign-key checks pass, counts unchanged, `api_tokens.scopes` present, its own
pre-migration backup made; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-025fffe.tgz`, kept the old sidecar code as `/opt/orbit-agent.before-025fffe`,
installed the binary and the new sidecar code, and started `orbit` (ready at 14:37:23; at 0076 it made the local
pre-migration backup `01a1b14a-f1a0-71c3-accd-51847ec7ecf2` itself), then `orbit-agent`. The old executable is
`/usr/local/bin/orbit-35780dc`; the new one is also kept as `/usr/local/bin/orbit-025fffe`. `vm-health`:
`PROD_TAG=025fffe`, `ROLLBACK_TAG=35780dc`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness (all
checks); `/orbit-build.json` revision `025fffe`; schema 83; live quick-check and foreign-key checks pass; counts unchanged
(6 users, 1 workspace, 3 projects, 63 tasks, 43 pages, 591 chat messages, 3 Drive nodes, 0 API tokens); sidecar
`/health` `{"ok":true,"mock":false}` and `/opt/orbit-agent/src` equal to `apps/agent/src` of `025fffe9`; the only new log
warning is rmcp's "allowed origin without a port" (also there with `35780dc`). Signed in on a copy of the migrated
production database served by the new binary on loopback, in a network namespace with no outside network: `/drive`
shows the "Drive folders" tree (My Drive, Trash) in the app sidebar, no page errors. **Not** verified: a Donna answer
(a run on production needs a person's mention in chat; a run from a copy can rotate that person's ChatGPT token), and
any signed-in page on production itself.

Rollback (the old binary cannot read schema 83: restore the snapshot together with the binary; work after 14:36 UTC is
lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-35780dc backup verify 01a1b14a-509c-741d-9ba9-30cabd4eb5d1 && /usr/local/bin/orbit-35780dc backup restore 01a1b14a-509c-741d-9ba9-30cabd4eb5d1'
sudo install -m 755 /usr/local/bin/orbit-35780dc /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo mv /opt/orbit-agent.before-025fffe /opt/orbit-agent
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-025fffe.tgz
```

### November 5, 2026 upgrade: Orbit Drive v1 (schema 75)

Fast-forward of `main` from `43120b5a` to `35780dc`, the merge of `main` into `drive-core` (`53101b0f`, M1–M8 and the
Quality & Security fix). Shipped: one Drive per workspace (`/drive`: tree, list/grid, uploads straight to the bucket
with presigned URLs and multipart resume, browser ZIP, trash, search), browser-made thumbnails and the viewer, public
links `/s/<token>` (hashed token, expiry, password, revoke), MCP tools under `drive:read` / `drive:write`, the
`orbit drive import-wellrox-cloud` CLI (not run), and a CSP whose `connect-src`/`img-src`/`media-src` add only the
configured https bucket origins. Migration 0075 (`drive_nodes`, `drive_blobs`, `drive_media`, `drive_shares`); new
hourly schedule `drive.maintenance`; new permissions `drive.purge`, `drive.shares.manage`. No new `ORBIT_*` setting, no
change in `apps/agent`, so the sidecar code was not updated.

Checks on the merged head (`orbit-build`): `rate_limit` (15), `drive_shares_api` (4), platform `backup` (23) and
`database` (44; one run had a flaky `page_search_migration_backfills_and_tracks_pages`, which passed alone and in two
more full runs), `app_smoke` (20, schema 75), `openapi_contract` (18), web build and `tsc`. The branch itself passed all
Drive tests on SQLite and Postgres, the full web suite and the browser e2e runs before the merge.
`orbit-deploy image` built `orbit:35780dc` (label `org.orbit.clean-revision` = the full commit), `deploy/smoke.sh`
passed, and `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 23:39:12 UTC, created snapshot `01a1ae14-acf6-7515-b660-0b2286f942fc`
with the old CLI and verified it, ran `migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-35780dc-*`
(1 applied, schema 75, the four Drive tables, quick-check and foreign-key checks pass, counts unchanged; deleted
afterwards), saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-35780dc.tgz`, installed the binary
and started `orbit` (ready at 23:40:09; it applied 0075 itself), then `orbit-agent`. The old executable is
`/usr/local/bin/orbit-7a176ff` (equal to the installed one before the swap); the new one is also kept as
`/usr/local/bin/orbit-35780dc`. `vm-health`: `PROD_TAG=35780dc`, `ROLLBACK_TAG=7a176ff`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness (all
checks); `/orbit-build.json` revision `35780dc`; `/login`, `/drive` and `/s/<token>` answer 200 with the SPA; schema 75;
live quick-check and foreign-key checks pass; counts unchanged (6 users, 1 workspace, 3 projects, 63 tasks, 43 pages, 581
chat messages); `drive.maintenance` scheduled; the Drive API answers 401 without a session and an unknown public link
answers 404 `drive_share_not_found`; the CSP adds only the configured bucket origin; no warning or error in the Orbit log
since the start (nginx errors only during the stop window). The Orbit nginx location already has `access_log off`, so
`/s/` and `/api/v1/public/drive/` tokens are not logged on this VM. **Not** done or verified on production: any
signed-in Drive flow, R2 CORS on `wellrox-files`, `wellrox-files` as the workspace's Drive bucket (no credentials in this
session), the MP4 spot-check, and the wellrox-cloud import (needs a user decision).

**Before members use Drive:** production has no workspace bucket; its installation bucket is `wellrox-orbit-backups`.
Until `wellrox-files` is connected in Settings → File storage (with R2 CORS GET/PUT/HEAD from the Orbit origin), Drive
in the Wellrox workspace picks the backups bucket, where browser uploads fail (no CORS).

Rollback (the old binary cannot read schema 75: restore the snapshot together with the binary; Drive data made after
23:39 UTC is lost, and so is all other work after it):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-7a176ff backup verify 01a1ae14-acf6-7515-b660-0b2286f942fc && /usr/local/bin/orbit-7a176ff backup restore 01a1ae14-acf6-7515-b660-0b2286f942fc'
sudo install -m 755 /usr/local/bin/orbit-7a176ff /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Sidecar data, only if needed: sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-35780dc.tgz
```

### November 5, 2026 upgrade: delete account with no workspace (upstream #39)

Fast-forward of `main` from `a9502be1` to `7a176ff` (`delete-account-no-workspace`, port of upstream `0c2492d1`).
Shipped: someone with no workspace opens Account settings from the onboarding, in a workspace-less app frame
(`NoWorkspaceShell`, replaces `OperatorShell`), and can delete their account there; mobile's "No workspaces" screen has
a Delete account button. The dev seed (`just dev`, `just seed`) now opens registration and sets Mailpit when no mail
server is set; production refuses `--seed`, so this does not reach production. Upstream's provider sign-in parts are not
ported. No migration (schema stays 74), no new `ORBIT_*` setting, no change in `apps/agent`, so the sidecar code was not
updated.

Checks on the merged head (`orbit-build`): web `tsc` and all web tests (1541); mobile `tsc`, `bun test src` and the iOS
export (on the branch, same tree); server `migrate_run_seed` tests on SQLite and Postgres; a browser e2e on an isolated
instance (leave the only workspace, Account settings from the onboarding, delete the account, sign-in refused).
`orbit-deploy image` built `orbit:7a176ff` in 1480 s (label `org.orbit.clean-revision` = the full commit; a first
attempt was killed with its shell after 10 minutes), `deploy/smoke.sh` passed (seed/reset blocked), and `orbit config
check` passed with the extracted binary. Production unit and `/etc/orbit/orbit.env`: `ORBIT_ENV=production`, `serve`
only, no seed, Mailpit or registration setting.

At the switch: stopped `orbit-agent` and `orbit` at 19:17:15 UTC, created snapshot `01a1ad24-da16-70b1-91f3-f10cbe80b330`
with the old CLI and verified it, ran `migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-7a176ff-*`
(0 applied, schema 74, quick-check and foreign-key checks pass, counts unchanged; deleted afterwards), saved the sidecar
data as `/var/backups/orbit-agent/orbit-agent-before-7a176ff.tgz`, installed the binary and started `orbit` (ready at
19:18:21), then `orbit-agent`. The old executable is `/usr/local/bin/orbit-75bd825` (equal to the installed and the
running one before the swap); the new one is also kept as `/usr/local/bin/orbit-7a176ff`. `vm-health`:
`PROD_TAG=7a176ff`, `ROLLBACK_TAG=75bd825`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness (all
checks); `/orbit-build.json` revision `7a176ff`; `/login` answers 200 with the SPA; schema 74; live quick-check and
foreign-key checks pass; counts unchanged (6 users, 1 workspace, 3 projects, 63 tasks, 43 pages, 579 chat messages);
registration still closed and no mail server set; no warning or error in the logs since the start. **Not** verified on
production: any signed-in page, and the no-workspace flow itself (production has no user without a workspace).

Rollback (the schema did not change, so the old binary reads the current database; restore the snapshot only if data is
damaged):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-75bd825 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Only if data must go back to 19:17 UTC (work after it is lost), with both services stopped:
# sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-75bd825 backup verify 01a1ad24-da16-70b1-91f3-f10cbe80b330 && /usr/local/bin/orbit-75bd825 backup restore 01a1ad24-da16-70b1-91f3-f10cbe80b330'
# sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-7a176ff.tgz
```

### November 5, 2026 upgrade: dependency advisories, precompressed web assets and lazy routes

Fast-forward of `main` from `92cf3aa6` to `75bd825` (merge of `main` into `dependency-advisories`, which holds
`asset-compression` and `dep-advisories`). Shipped: rustls 0.23.46, rustls-webpki 0.103.16, webpki-roots 1.0.11, tokio
1.53.3, webauthn-rs 0.6.2 (removes crypto-bigint 0.5.5; passkey sign-in uses `finish_discoverable_authentication_v2`),
calamine 0.38, pulldown-cmark 0.13.6, zod 4.6.7 and expo 58.0.23 (web and mobile tooling); the server sends the web
build's precompressed `.br` / `.gz` files, and the signed-in pages load on first use. `cargo audit` leaves only
RUSTSEC-2023-0071 (rsa, no fixed version; Orbit only generates an RSA key and verifies passkey signatures, not
affected). No migration (schema stays 74), no new `ORBIT_*` setting, no change in `apps/agent`, so the sidecar code was
not updated.

Checks on the branch (`orbit-build`): workspace build and `cargo clippy --workspace --all-targets -- -D warnings`;
`bun install --frozen-lockfile` and the web build; SQLite: platform `object_storage` (11), server `storage_api` (6),
`workspace_storage_api` (3), `page_files_api`, `two_factor_api` (11, with the new passkey register and sign-in test),
`email_api`, `oauth_api`, `notion_client`, `app_smoke`, `markdown_import`, `export_markdown` and the file parser unit
tests; Postgres: `object_storage`, `page_files_api`, `storage_api`, `workspace_storage_api`, `two_factor_api`.
`orbit-deploy image` built `orbit:75bd825` (label `org.orbit.clean-revision` = the full commit), `deploy/smoke.sh`
passed, a check of the image sent `content-encoding: br` and `gzip` for the entry JS and CSS (decoded bytes equal the
plain file), and `orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 14:40:52 UTC, created snapshot `01a1ac27-d108-727a-a1da-89e1c97c9322`
with the old CLI (to the S3 bucket) and verified it, ran `migrate run` of the new binary on a copy in
`/var/lib/orbit/rehearsal-75bd825-*` (0 applied, schema 74, quick-check and foreign-key checks pass, counts unchanged;
deleted afterwards), saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-75bd825.tgz`, installed the
binary and started `orbit` (ready at 14:41:40), then `orbit-agent`. The old executable is `/usr/local/bin/orbit-f3b830e`
(equal to the installed one before the swap); the new one is also kept as `/usr/local/bin/orbit-75bd825`. `vm-health`:
`PROD_TAG=75bd825`, `ROLLBACK_TAG=f3b830e`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness (all
checks); `/orbit-build.json` revision `75bd825`; schema 74; live quick-check and foreign-key checks pass; counts unchanged
(6 users, 1 workspace, 3 projects, 63 tasks, 40 pages, 548 chat messages, 0 passkeys, 0 workspace buckets); no warning or
error in the logs since the start. Through nginx: the entry JS is sent as br (75 kB) and gzip (88 kB) of 285 kB, both
decode to the plain file; `passkeys_enabled` is true and a passkey sign-in starts (rpId `orbit.wellrox.com`). Outbound
TLS of the new binary: `backup verify` of the new snapshot from R2, run on a database copy with an empty local backup
folder. SMTP is not set up (`email_enabled` false), so no test email. `vm-health`: all OK except the nginx errors of the
switch and `.git` files owned by root. **Not** verified on production: any signed-in page, a save in Admin → Storage, and
a passkey added and used by a person (production has no passkeys yet).

Rollback (the schema did not change, so the old binary reads the current database; restore the snapshot only if data is
damaged):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-f3b830e /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Only if data must go back to 14:40 UTC (work after it is lost), with both services stopped:
# sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-f3b830e backup verify 01a1ac27-d108-727a-a1da-89e1c97c9322 && /usr/local/bin/orbit-f3b830e backup restore 01a1ac27-d108-727a-a1da-89e1c97c9322'
# sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-75bd825.tgz
```

### November 5, 2026 upgrade: overlapping storage buckets and 12 fixes

Fast-forward of `main` from `165c6686` to `f3b830e` (`storage-bucket-overlap`): Admin → Storage refuses a bucket that
overlaps a workspace bucket (also a removed one that still drains), a workspace bucket is refused when it overlaps the
installation's bucket or another workspace's bucket, and the mover never deletes an object whose source and destination are
one physical object (the cause of the files lost on November 5 at 10:28 UTC). Also shipped, since `5b64346`: 11 upstream
fixes (`d7cb2f13` to `165c6686`) and the November 4 record. No migration (schema stays 74), no new `ORBIT_*` setting, no
change in `apps/agent`, so the sidecar code was not updated.

Before the switch (read only): `instance_settings` has the bucket `wellrox-orbit-backups` (R2, prefix empty, attachments
off, backups on); `workspace_storage` has no row, so no workspace bucket is active or draining.

Checks on the branch: platform `object_storage` (11) and server `storage_api` (6) and `workspace_storage_api` (3) on SQLite
and Postgres; `cargo clippy -p orbit-platform -p orbit-server --all-targets`; `cargo fmt --check`. `orbit-deploy image`
built `orbit:f3b830e` (label `org.orbit.clean-revision` = the full commit), `deploy/smoke.sh` passed, and
`orbit config check` passed with the extracted binary.

At the switch: stopped `orbit-agent` and `orbit` at 11:17:42 UTC, created snapshot `01a1ab6d-cdb9-7496-8eb9-94c66da02a08`
with the old CLI (it went to the S3 bucket, as backups are in S3; the CLI cannot list S3 while the server runs) and verified
it, ran `migrate run` of the new binary on a copy in `/var/lib/orbit/rehearsal-f3b830e-*` (0 applied, schema 74,
quick-check and foreign-key checks pass, counts unchanged; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-f3b830e.tgz`, installed the binary and started `orbit` at 11:18:42 UTC (ready at
11:18:43), then `orbit-agent`. The old executable is `/usr/local/bin/orbit-5b64346` (equal to the installed one before the
swap); the new one is also kept as `/usr/local/bin/orbit-f3b830e`. `vm-health`: `PROD_TAG=f3b830e`, `ROLLBACK_TAG=5b64346`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness (all
checks); `/orbit-build.json` revision `f3b830e`; schema 74; live quick-check and foreign-key checks pass; counts unchanged
(6 users, 1 workspace, 3 projects, 63 tasks, 40 pages, 548 chat messages, 0 workspace buckets); sidecar `mock: false`; no
warning or error in the logs since the start. `vm-health`: all OK except the nginx errors of the 1-minute switch, the age of
the newest local snapshot (the new one is in S3) and `.git` files owned by root from other sessions.
**Not** verified on production: any signed-in page and a save in Admin → Storage.

Rollback (the schema did not change, so the old binary reads the current database; restore the snapshot only if data is
damaged):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-5b64346 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
# Only if data must go back to 11:17 UTC (work after it is lost), with both services stopped:
# sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-5b64346 backup verify 01a1ab6d-cdb9-7496-8eb9-94c66da02a08 && /usr/local/bin/orbit-5b64346 backup restore 01a1ab6d-cdb9-7496-8eb9-94c66da02a08'
# sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-f3b830e.tgz
```

### November 4, 2026 upgrade: upstream port, Suggest a change, the app bar at once and files in agent chats

Merged into `main` (`01ba182`): `upstream-port-1103` (`059ffa6`, 22 commits, fast-forward), `improvement-requests` (`4063977`;
merge `bf80423`), `app-bar-immediate` (`2288998`, as it is; merge `71abb2e`) and `agent-chat-files` (`d60c3b0`; merge `1d26e4a`),
then `5b64346` (rustfmt import order, already wrong on the port branch). Conflicts: the schema version (73 vs 74) in `backup.rs`
and the tests, resolved to 74 with migration 73 before 74 in `migrate.rs`; `Topbar.tsx` kept the port's new phone bar (the
other branch only added a breadcrumb label that the port removed); `.ai/lessons.md` kept both sides without the obsolete
`.last-run.json` line; the OpenAPI document and `packages/api` were generated again from the merged code (208 paths, 267
operations; new: `GET /api/v1/workspaces/{workspace_id}/chat/files/{file_id}/content`). Migrations 73
(`0073_improvement_requests.sql`, additive; the feature is off until an admin turns it on) and 74
(`0074_confirm_setup_owner_email.sql`: sets `email_verified_at` of the setup owner, 1 user here). No new `ORBIT_*` setting;
`/etc/orbit/orbit.env`, `/etc/orbit/agent.env`, nginx, the OIDC gateway and the tunnel did not change. `apps/agent` changed
(6 source files), so the sidecar code was updated.

Checks on merged `main`: on SQLite and Postgres, platform `backup` (23) and `database` (44), and server `openapi_contract` (17),
`app_smoke` (18), `improvements_api` (5), `chat_api` (29, 1 ignored), `agent_api` (13), `storage_api` (4) and
`backup_items_api` (8); `cargo fmt --check`; `cargo clippy --workspace --all-targets -D warnings`; web `tsc -b`, oxlint
(warnings only) and 288 tests (the changed test files and the apps, shell and chat folders); `packages/api` (10); sidecar
typecheck and 40 tests.

Build: the first `orbit-deploy image` (11:15 UTC) stalled at `MemoryHigh=3G` of `orbit-builds.slice` (the release compile of
`orbit-server` needs about 2.8 GB; rustc spent its time in memory reclaim) and was cancelled at 13:13 UTC. With the user's
approval, `MemoryHigh` was set to 4G for the build only (`systemctl set-property --runtime`); the second build (13:48 UTC) was
stopped by a VM restart at about 13:59 UTC (the VM came back with 16 GB). The third build, as the transient unit
`orbit-deploy-5b64346.service`, ran 14:00:18 to 14:02:40 UTC (the compile from the second build was in the cache mount), and
`MemoryHigh` went back to 3G after it. `deploy/smoke.sh` passed; the extracted binary has revision `5b64346`, both migrations
and the new route, and `orbit config check` passed with it.

At the switch: stopped `orbit-agent` and `orbit` at 14:06:34 UTC, created and verified snapshot
`01a1a6e2-0eb8-7703-b833-e9d3ae786020` (`/var/backups/orbit/snapshots/01a1a6e2-0eb8-7703-b833-e9d3ae786020`) with the old CLI,
rehearsed the migrations on a copy in `/var/lib/orbit/rehearsal-5b64346-tcR8Ko` (2 applied, schema 74, quick-check and
foreign-key checks pass, counts unchanged; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-5b64346.tgz`, moved the old sidecar code to `/opt/orbit-agent.before-5b64346` and
the new one (`npm ci --omit=dev`, same 53 modules) to `/opt/orbit-agent`, installed the binary at 14:06:52 UTC and started
`orbit` (ready 14:06:59 UTC), then `orbit-agent`. The old executable is `/usr/local/bin/orbit-effa521` (checked equal to the
installed one before the swap); the new one is also kept as `/usr/local/bin/orbit-5b64346`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness (all
checks); `/orbit-build.json` revision `5b64346`; schema 74 (73 and 74 applied); live quick-check and foreign-key checks pass;
counts unchanged (6 users, 1 workspace, 3 projects, 63 tasks, 32 pages, 28 page files, 43 blobs, 508 chat messages, 80 agent
inputs, 1 integration, 2 apps); 0 improvement requests and the feature off; no new warning or error in the logs; the sidecar
runs from the new `/opt/orbit-agent` with `mock: false`. Signed out, the new chat file route answers 401 (an unknown path 404
`route_not_found`). Chromium (desktop 1440×900 and a phone identity 390×844) through nginx: the signed-out pages answer 200
with no horizontal overflow, the app and Agentic pages go to `/login`, https://orbit.wellrox.com/ goes to the exe.dev login,
and the two CSP inline-style errors of earlier versions are gone. On an isolated development instance of the same image
(seed data, deleted afterwards): an unknown chat file answers 404 `chat_not_found`; an embedded app that answers after 20 s
shows its bar after 0.4 s on desktop and phone; Admin → Feedback & fixes opens. Screenshots: `/root/deploy-1104/shots/`.
**Not** verified on production: any signed-in page, a real agent run with a chat file, and real WebKit on a phone.

Rollback (an older binary cannot read a version 74 database; preserve the current database first; work after the snapshot is
lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-effa521 backup verify 01a1a6e2-0eb8-7703-b833-e9d3ae786020 && /usr/local/bin/orbit-effa521 backup restore 01a1a6e2-0eb8-7703-b833-e9d3ae786020'
sudo install -m 755 /usr/local/bin/orbit-effa521 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo cp -a /opt/orbit-agent.before-5b64346 /opt/orbit-agent
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-5b64346.tgz
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### November 3, 2026 upgrade: the app sign-in card and lighter Docs PDFs

Merged `app-signin-card` (`dbceae5`, fast-forward) and `web-perf` (`b2d9d90`) into `main`: merge commit `effa521`. Contents: a
"Sign in to <app>" card when an embedded app does not load (frame blocked, or the app's sign-in needs Orbit login); `PdfPages`
frees the bitmaps of PDF pages off screen; the realtime flush timer runs only while a refresh waits (report: `.ai/web-perf.md`).
Server code changed too (`apps/server/src/apps/{mod,oidc}.rs`, `crates/platform/src/http/security.rs`): the security layer keeps
a response's own `Referrer-Policy` (the framed `login_required` page sends `no-referrer`); other pages still get
`strict-origin-when-cross-origin`. No migration (schema stays 72), no new setting, no `apps/agent` change. `/etc/orbit/orbit.env`,
`/etc/orbit/agent.env`, nginx, the OIDC gateway and the tunnel did not change; the sidecar was only restarted.

Before the merge, 347 tracked files and some folders in this checkout belonged to root (earlier git runs as root), so git as
exedev could not update them. They now belong to exedev again (list: `/root/deploy-signin-perf/root-owned.txt`); the merge ran as
exedev. `apps/web/dist`, `target` and `apps/server/backups` were not changed.

Checks on merged `main` before the build: web typecheck, oxlint (warnings only), web unit tests (1533 pass), and
`cargo test -p orbit-server --test apps_api` on SQLite (11). The branches were tested before (`apps_api` on SQLite and Postgres,
`scripts/apps-demo/e2e-card.mjs` in Chromium, `useWorkspaceEvents` tests). `orbit:effa521` was built with `orbit-deploy image`
(10:09:58 to 10:24:18 UTC, 14 minutes, warm cache) and `deploy/smoke.sh` passed. The extracted binary has revision `effa521`;
`orbit config check` with it passed.

At the switch: stopped `orbit-agent` and `orbit` at 10:25:06 UTC, created and verified snapshot
`01a1a0f0-ecdf-7172-9d3c-15331f8851e5` (`/var/backups/orbit/snapshots/01a1a0f0-ecdf-7172-9d3c-15331f8851e5`) with the old CLI,
saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-effa521.tgz` (the sidecar code did not change, so no code
copy), installed the binary at 10:25:14 UTC and started `orbit` (ready 10:25:16 UTC), then `orbit-agent`. The old executable is
`/usr/local/bin/orbit-b051881` (checked equal to the installed and running one before the swap); the new one is also kept as
`/usr/local/bin/orbit-effa521`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness (all checks);
`/orbit-build.json` revision `effa521`; sidecar `mock: false`; schema 72; live quick-check and foreign-key checks pass; counts
unchanged (6 users, 1 workspace, 3 projects, 62 tasks, 32 pages, 28 page files, 42 blobs, 474 chat messages, 72 agent inputs, 1
integration, 2 apps); no new warning or error in the logs; the served bundle has the card (`app-sign-in-card`); `/login` answers
`Referrer-Policy: strict-origin-when-cross-origin`, COOP `same-origin-allow-popups` and `X-Frame-Options: DENY`; the OIDC gateway
answers `/oauth/jwks` 200 and `/login` 404 on loopback. Chromium (desktop 1440×900 and a phone identity 390×844) through nginx:
`/login`, `/recovery`, `/register`, `/setup`, `/accept-invitation` and `/confirm-email` answer 200 with no horizontal overflow;
`/apps/product-development` and `/agentic` go to `/login`; https://orbit.wellrox.com/ goes to the exe.dev login. Screenshots:
`/root/deploy-signin-perf/shots/`. Each page logs two CSP inline-style errors; `orbit:b051881` logs the same two, so they are not
new. **Not** verified on production: any signed-in page (the card on a real app, a PDF page), and real WebKit on a phone.

Rollback (no schema change, so the old binary can read the database; the snapshot is needed only if data is damaged):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-b051881 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### November 2, 2026 upgrade: upstream port, the Agentic page and the app bar X button

Merged `agent-settings-cleanup` (`11b1e7d`, fast-forward) and `app-bar-close-button` (`e1e862a`) into `main`: merge commit
`b051881`. Contents: the Agentic page (`/agentic`, one menu item with You, Workspace and Admin sections; old agent addresses
redirect), hand-ported upstream `coollabsio/orbit` commits `536c5ac2` (self-hosted security hardening), `c77aea9c`, `a60784da`
(scoped MCP), `2a431ab1` (account deletion, email change, workspace exports) and `5cb47ec0`, and the X that closes an app's bar.
Migrations 70 (`0070_account_lifecycle.sql`), 71 (`0071_workspace_exports.sql`) and 72 (`0072_mcp_permissions.sql`), all
additive. No new `ORBIT_*` setting; `/etc/orbit/orbit.env`, `/etc/orbit/agent.env` and nginx did not change. `apps/agent`
changed (messages and prompt name Agentic and link to `/agentic`), so the sidecar code was updated.

Behavior changes the user accepted: an app's sign-in tabs escape the frame sandbox (Orbit now sends
`Cross-Origin-Opener-Policy: same-origin-allow-popups`, and no `X-Frame-Options` on the app frame wrapper, which has its own
CSP); admins cannot change their own email on the Admin route (Profile, with the password); MCP task writes need the new
`tasks:write` token scope, and the REST `write` flag gives no MCP access (production had 0 API tokens and 0 OAuth grants). New
HTTP limits: request headers within 30 seconds, 60-second request timeout and a 2 MiB JSON body cap outside uploads, exports,
downloads, admin routes, page file saves and agent tool calls. Keep a proxy's upstream keep-alive under 30 seconds (nginx here
uses no upstream keep-alive).

Checks on merged `main` before the build: web typecheck, oxlint, web tests for apps, settings, agent, admin and shell (174).
The branch was tested before (server tests on SQLite and Postgres, `scripts/apps-demo/e2e.mjs` 27 checks in Chromium).
`orbit:b051881` was built with `orbit-deploy image` (13:41:25 to 14:24:29 UTC, 43 minutes) and `deploy/smoke.sh` passed.

At the switch: stopped `orbit-agent` and `orbit` at 14:24:59 UTC, created and verified snapshot
`01a19ca6-3215-7153-8920-36185614b8ab` (`/var/backups/orbit/snapshots/01a19ca6-3215-7153-8920-36185614b8ab`) with the old CLI,
rehearsed migrations 70 to 72 on a copy in `/var/lib/orbit/rehearsal-b051881-GV96hC` (3 applied, schema 72, quick-check and
foreign-key checks pass, counts unchanged; deleted afterwards), saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-b051881.tgz` and the old sidecar code as `/opt/orbit-agent.before-b051881`, installed
the new sidecar (`npm ci --omit=dev`, same 53 modules) and the binary, and started `orbit` (ready 14:25:41 UTC), then
`orbit-agent`. The old executable is `/usr/local/bin/orbit-f005d4b` (checked equal to the installed one before the swap); the new
one is also kept as `/usr/local/bin/orbit-b051881`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` active, no restarts; readiness (all
checks); `/orbit-build.json` revision `b051881`; sidecar `mock: false`; schema 72; live quick-check and foreign-key checks pass;
counts unchanged (6 users, 1 workspace, 3 projects, 62 tasks, 31 pages, 28 page files, 42 blobs, 429 chat messages, 54 agent
inputs, 1 integration); no new warning or error in the logs (the existing "allowed origin without a port" warning stays);
`/agentic`, `/settings/agent-tools` and `/apps/product-development` answer 200 and, signed out, go to `/login`; the served
bundle has the X button ("Close bar") and the `/agentic/workspace` links; the app shell answers COOP
`same-origin-allow-popups` with `X-Frame-Options: DENY`; https://orbit.wellrox.com/ answers 307 to the exe.dev login; the OIDC
gateway answers `/oauth/jwks` 200 and `/login` 404 on loopback. The frame wrapper headers (no `X-Frame-Options`, own CSP) were
checked with the deployed binary on an isolated instance, because production needs a signed-in session for it.
**Not** verified on production: any signed-in page (the Agentic sections, the redirect targets, the X button on the Products
app, a sign-in popup), the tunnel's public host, and a real agent run.

Rollback (an older binary cannot read a version 72 database; preserve the current database first; work after the snapshot is
lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-f005d4b backup verify 01a19ca6-3215-7153-8920-36185614b8ab && /usr/local/bin/orbit-f005d4b backup restore 01a19ca6-3215-7153-8920-36185614b8ab'
sudo install -m 755 /usr/local/bin/orbit-f005d4b /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo cp -a /opt/orbit-agent.before-b051881 /opt/orbit-agent
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-b051881.tgz
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### November 1, 2026 tools: deploy lock and BuildKit cache (no deploy)

Fast-forwarded `main` to `dba6934`: deploy tools and docs only, so no image build and no binary switch. Production stays on
`f005d4b`. Installed `/usr/local/bin/orbit-deploy` and the lock `/var/lib/orbit-deploys/deploy.lock` (root, mode 0666), and the
new `/etc/orbit-buildkit.toml` (6 GB cache limit, explicit GC rules). The earlier config is
`/etc/orbit-buildkit.toml.before-deploy-lock`. Restarted `orbit-buildkit` under the build lock at 16:16 UTC.

Verified: `buildx inspect` shows 4 GC rules at 6 GiB; `orbit-buildkit-state` is kept (832 MB before and after); the `orbit-limited`
builder answers; as root and as exedev, a second `begin` is refused (exit 75), and the lock is released after `end`; cleanup
dry-run only; `orbit`, `orbit-agent`, nginx and `orbit-oidc-gateway` are active with revision `f005d4b` and readiness (all checks).
**Not** verified: a real build with the new rules or a warm build, a real `orbit-deploy image` (mock tests only), a reboot, and
GC under low disk. The real cleanup was not run.

Rollback of the config (only when no build runs) and of the tool (only when no deploy runs):

```sh
sudo install -m 0644 /etc/orbit-buildkit.toml.before-deploy-lock /etc/orbit-buildkit.toml
sudo flock -n /var/lib/orbit-builds/build.lock systemctl restart orbit-buildkit.service
flock -n /var/lib/orbit-deploys/deploy.lock sudo rm /usr/local/bin/orbit-deploy
```

### November 1, 2026 upgrade: Orbit Apps on phones, the app bar and a clearer Settings → Apps

Fast-forwarded `main` to `orbit-apps` (`f005d4b`, 12 commits) at 15:34:35 UTC: the app page's phone layout, the bar that hides on
the app's ready signal (`orbit:app-ready`, see `docs/apps.md`), and the Settings → Apps redesign. Web, docs and test scripts only:
no migration (schema stays 69), no new setting, no server or `apps/agent` change. `/etc/orbit/orbit.env`, `/etc/orbit/agent.env`,
nginx, the OIDC gateway, the tunnel and the sidecar code did not change, and the sidecar was only restarted around the switch.

Checks before the merge, on `f005d4b` with `main` `e136805` merged: web typecheck, oxlint on the changed areas, tests for apps,
shell and auth (101), and the browser tests in `scripts/apps-demo/` against an isolated instance: `e2e-settings.mjs` (66),
`e2e.mjs` (25) and `e2e-mobile.mjs` (118). Only Chromium, on SQLite. The phone runs use a phone identity, not real WebKit. The
server test suite and the full workspace suite were not run, because no server code changed.

`orbit:f005d4b` was built from a clean `git archive` of `main` with
`orbit-build /usr/bin/docker buildx build --builder=orbit-limited --load` (15:34:35 to 16:13:41 UTC, 39 minutes), and
`deploy/smoke.sh` passed. The extracted binary has the revision and the new web code.

At the switch: stopped `orbit-agent` and `orbit`, created and verified snapshot `01a197e3-de77-754a-8b09-b4339a5d48d6`
(`/var/backups/orbit/snapshots/01a197e3-de77-754a-8b09-b4339a5d48d6`) with the old CLI, installed the binary at 16:14:15 UTC,
and started `orbit`, then `orbit-agent`; ready at 16:14:17 UTC. The old executable is `/usr/local/bin/orbit-6a817b9` (checked equal
to the running one before the swap), and the new one is also kept as `/usr/local/bin/orbit-f005d4b`.

Verified: `orbit`, `orbit-agent`, nginx, `orbit-oidc-gateway` and `orbit-oidc-tunnel` are active; readiness 200 (all checks) on
loopback; revision `f005d4b`; the served JS has the new code; counts unchanged (6 users, 1 workspace, 3 projects, 62 tasks, 31
pages, 42 blobs, 427 chat messages, 54 agent inputs, 1 integration), quick-check and foreign-key checks pass; the
`product-development` row of `workspace_apps` (client ID, redirect URI, roles, open mode, `updated_at`) is byte-equal before and
after; the apps route answers 401 without a session and a foreign origin write 403; https://orbit.wellrox.com/ answers 307 to the
exe.dev login; through the tunnel `/oauth/jwks` 200 with one key of public fields and `/login` 404. A signed-in test on production and
a test on a real iPhone were **not** done from this VM: they need a person's login and device. The bar on the Products app stays
until its owner adds the ready snippet from `docs/apps.md`.

Rollback (no schema change, so the old binary can read the database; the snapshot is needed only if data is damaged):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-6a817b9 /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### November 1, 2026 upgrade: resize the file panel on Docs pages

Fast-forwarded `main` to `docs-file-panel-resize` (`6a817b9`, 3 commits): a divider between a page and its open file, and a
full screen button in the panel header. Web only: no migration (schema stays 69), no new setting, no server or `apps/agent`
change. `/etc/orbit/orbit.env`, `/etc/orbit/agent.env`, nginx and the sidecar code did not change, and the sidecar was only
restarted around the switch.

Checks before the merge, on `6a817b9`: `FileSplit.test.ts` (7), web typecheck, oxlint on the changed files; the browser tests
in `apps/web/e2e/file-panel.spec.ts` ran against an isolated instance built from `f41e235`, which differs only in that test
file: the two older tests once and the divider test 5 times, all pass. One earlier run on `f41e235` failed because the test
read the panel width during its 150ms transition (`duration-150` gives `transition: all`); the test now polls, with the same
limits. Only Chromium, on SQLite. The server test suite was not run, because no server code changed.

`orbit:6a817b9` was built from a clean `git archive` of `main` with
`orbit-build /usr/bin/docker buildx build --builder=orbit-limited --load` (about 35 minutes), and `deploy/smoke.sh` passed.

At the switch: stopped `orbit-agent` and `orbit`, created and verified snapshot `01a19791-b271-735b-a6b0-52db18317043`
(`/var/backups/orbit/snapshots/01a19791-b271-735b-a6b0-52db18317043`) with the old CLI, installed the binary, and started `orbit`
directly after the swap, then `orbit-agent`. The old executable is `/usr/local/bin/orbit-857ce8e` (checked equal to the running
one before the swap), and the new one is also kept as `/usr/local/bin/orbit-6a817b9`.

Verified: `orbit`, `orbit-agent`, nginx and `orbit-oidc-gateway` are active with no restarts; readiness 200 (all checks); the
installed binary's hash equals the one from the image; revision `6a817b9` is in the binary and in the served
`/assets/index-BSfbUl0T.js`, with "Exit full screen", "Resize file panel" and `orbit:file_panel_share`; sidecar `mock: false`;
`/api/v1/auth/me` answers 401 with no session, with HSTS; canonical login 400, foreign 403; https://orbit.wellrox.com/ answers
307 to the exe.dev login. No errors in the log. `deploy/verify-production.sh` passes against `http://127.0.0.1:8000` with the
`X-Forwarded-Proto: https` header. On the public origin it stops at the auth check with 307, because the exe.dev gate answers
before Orbit; this does not depend on the Orbit binary.

**Not** verified: the signed-in divider and button on production (it needs a person's login; the browser tests ran only on the
test instance), and browsers other than Chromium. Known cosmetic point: during a drag the panel edge follows the divider with
a small lag (at normal speed a median of 11px and a maximum of 34px, 0 at rest), from the same transition.

Rollback (no migration, so the old binary reads this database; the snapshot is not needed):

```sh
sudo systemctl stop orbit-agent orbit
sudo install -m 755 /usr/local/bin/orbit-857ce8e /usr/local/bin/orbit
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### October 31, 2026 upgrade: open and edit files on Docs pages

Fast-forwarded `main` to `docs-file-preview` (`857ce8e`, 4 commits). No new setting; `/etc/orbit/orbit.env`,
`/etc/orbit/agent.env` and nginx did not change. New crates: calamine, csv, pdf-extract, rustix; new frontend package:
pdfjs-dist. The server now starts itself as a limited child process through `current_exe` to parse files
(`parse-file`, `patch-xlsx`), so **restart `orbit` directly after any binary swap**.

Order: backup `01a192d9-627d-7790-84d0-ad361e2bc82e` (verified) while stopped; Orbit started again. Rehearsal before the
merge: the first try with the test instance's binary stopped with "migration 68 is not known" and changed nothing, because
that binary is older than `main`. `orbit:857ce8e` was then built from a clean `git archive` of the commit with
`orbit-build /usr/bin/docker buildx build --builder=orbit-limited --load`, and migration 69 was rehearsed with it. After the
merge, the image was built again from `main` (a full compile, about 35 minutes with one job), and `deploy/smoke.sh` passed.

At the switch: stopped `orbit-agent` and `orbit`, created and verified the final snapshot
`01a19321-ed03-722e-86e5-cb29bc6227b1` (`/var/backups/orbit/snapshots/01a19321-ed03-722e-86e5-cb29bc6227b1`; use this one for
rollback), saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-857ce8e.tgz` and the old sidecar code as
`/opt/orbit-agent.before-857ce8e`, and rehearsed migration 69 again on a copy of it. The rehearsal copies are deleted.
Applied it live: schema 69. Counts before and after: 6 users, 1 workspace, 3 projects, 61 tasks, 31 pages, 28 page files,
43 blobs, 396 chat messages, 40 agent inputs, 31 `page_search` rows, with the same hash of all `page_search` rows. The old
executable is `/usr/local/bin/orbit-ab45847`, and the new one is also kept as `/usr/local/bin/orbit-857ce8e`.

Verified: `orbit`, `orbit-agent`, nginx and `orbit-oidc-gateway` are active with no restarts; readiness (all checks);
revision `857ce8e`; sidecar `mock: false`; live quick-check and foreign-key checks pass; 28 page files at version 1 and 0 file
versions; FTS5 `integrity-check` passes on a copy of the final snapshot; a `page_search` query returns rows. The page file
list, file, content and versions routes answer 401 without a session, and restore answers 403 from a foreign origin and 415
with no session and no body (an unknown route answers 404). Frontend assets and the PDF worker asset answer 200, and the CSP
is unchanged (`default-src 'self'` covers the same-origin worker). Canonical login 400, foreign 403;
https://orbit.wellrox.com/ answers 307 to the exe.dev login. No warnings in the logs. The sidecar's tests pass on this tree.
The `parse-file` child ran as user `orbit` with the service's sandbox settings on a read-only copy of every stored file of
these types, and all parsed: 3 `.xlsx`, 5 `.csv`, 9 `.pdf`, 6 `.docx`. Only output shape was inspected.

**Not** verified: the signed-in file panel in a browser, PDF rendering, saving a cell or restoring a version on a real file
(`patch-xlsx`), any real `.xlsm` file (production has none), and an agent run with the file tools on a real model.
The server test suite was not rerun on `main`, because the tree equals the tested branch.

Rollback (an older binary cannot read a version 69 database; preserve the current database first; work after the snapshot
is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-ab45847 backup verify 01a19321-ed03-722e-86e5-cb29bc6227b1 && /usr/local/bin/orbit-ab45847 backup restore 01a19321-ed03-722e-86e5-cb29bc6227b1'
sudo install -m 755 /usr/local/bin/orbit-ab45847 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo cp -a /opt/orbit-agent.before-857ce8e /opt/orbit-agent
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-857ce8e.tgz
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### October 30, 2026 upgrade: OAuth client credentials and GraphQL reads for agent tools

Merged `agent-oauth-client-credentials` (`9677f60`) into `main` (merge `ab45847`; only this file differs from the tested
branch). Tests on this code are in the branch's report: `agent_integrations` (17), `agent_api` (13), `app_smoke` (18),
platform `backup` (21) and `database` (43) on SQLite and Postgres; the agent unit tests (27), Clippy, web typecheck and
lint, and the browser e2e on SQLite. After the last small fix (two joined `if` statements), the server tests were rerun
on SQLite and `agent_integrations` on Postgres; `agent_api`, `app_smoke`, `backup` and `database` on Postgres were not
rerun, and nothing was rerun on the merge, because its code is the same. The full workspace suite was not run. The image
`orbit:ab45847` built with the limited builder and `deploy/smoke.sh` passed.

Stopped `orbit-agent` and `orbit`. Counts before: schema 67, 6 users, 1 workspace, 3 projects, 61 tasks, 31 pages, 43
attachment blobs, 390 chat messages, 40 agent inputs, 0 integrations. Created and verified snapshot
`01a18d0e-d881-7468-8557-5724f1fea800` (`/var/backups/orbit/snapshots/01a18d0e-d881-7468-8557-5724f1fea800`) with the old
CLI. Saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-ab45847.tgz`. Sidecar code did not change. The
old executable is `/usr/local/bin/orbit-6808e1b`, and the new one is also kept as `/usr/local/bin/orbit-ab45847`. Rehearsed
migration 68 (`0068_agent_integration_oauth.sql`, five new columns on `agent_integrations`) on a copy in
`/var/lib/orbit/rehearsal-ab45847-AfA1Rk` (deleted afterwards): quick-check and foreign-key checks pass, counts unchanged.
Applied it live: schema version 68, quick-check and foreign-key checks pass, all counts unchanged. `/etc/orbit/orbit.env`,
`/etc/orbit/agent.env` and nginx did not change. No new setting is needed.

Verified: `orbit`, `orbit-agent`, nginx and `orbit-oidc-gateway` are active; readiness (all checks); sidecar listens; no
error in the `orbit` log; `/settings/agent-tools` answers 200 and the agent-integrations API answers 401 with no session;
https://orbit.wellrox.com/ answers 307 to the exe.dev login. Workspace settings → Agent tools was checked signed in, in a
browser on loopback, against a copy of the migrated production database served by the new binary (a session was added and
the push subscriptions removed in the copy only; the copy was deleted): the HTTP form has the OAuth choice, and a
`.myshopify.com` base URL fills in the token URL, header, test path and GraphQL path, with no page errors. The form was not
saved. The live signed-in page, a real Shopify call and an agent run with a tool were **not** tested: they need a person's
login and credentials. No credential was added: production has 0 integrations.

Rollback (an older binary cannot read a version 68 database; preserve the current database first; work after the snapshot
is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-6808e1b backup verify 01a18d0e-d881-7468-8557-5724f1fea800 && /usr/local/bin/orbit-6808e1b backup restore 01a18d0e-d881-7468-8557-5724f1fea800'
sudo install -m 755 /usr/local/bin/orbit-6808e1b /usr/local/bin/orbit
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-ab45847.tgz
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### October 30, 2026 upgrade: Orbit Apps and Sign in with Orbit

Merged `orbit-apps` (`34a1eb5`) into `main` (merge `6808e1b`; only this file differs from the tested branch). Tests on this
code are in the branch's report. The full workspace suite was not run. Platform `database` was run once in full, with one
schema check failing; that check was fixed and rerun alone. The real Cloudflare sign-in, Safari and the iOS bundle were not checked. The image `orbit:6808e1b` built with the
limited builder and `deploy/smoke.sh` passed. An earlier build stopped when the VM rebooted at about 11:01 UTC, which also
grew the disk to 40 GB. A backup from 10:49 UTC (`01a18c6e-41ff-7553-ad0f-89f91fef3183`) is older than the one below: do not
use it for rollback.

Stopped `orbit-agent` and `orbit`. Counts before: schema 66, 6 users, 1 workspace, 3 projects, 61 tasks, 31 pages, 43
attachment blobs, 381 chat messages, 40 agent inputs, 0 integrations. Created and verified snapshot
`01a18c97-844c-7482-998d-618f250d27be` (`/var/backups/orbit/snapshots/01a18c97-844c-7482-998d-618f250d27be`) with the old
CLI. Saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-6808e1b.tgz`. Sidecar code did not change, so
no new code copy was made. The old executable is `/usr/local/bin/orbit-aedbc85`, and the new one is also kept as
`/usr/local/bin/orbit-6808e1b`. Rehearsed migration 67 (`0067_workspace_apps.sql`, four new tables) on a copy in
`/var/lib/orbit/rehearsal-6808e1b-*` (deleted afterwards): quick-check and foreign-key checks pass. Applied it live: schema
version 67, quick-check and foreign-key checks pass, all counts unchanged. `/etc/orbit/orbit.env`, `/etc/orbit/agent.env` and
the main nginx did not change.

Verified: `orbit`, `orbit-agent` and nginx are active; readiness (all checks); revision `6808e1b`; sidecar listens;
discovery 200 with issuer `https://orbit.wellrox.com`; `/oauth/jwks` 200 with no keys yet (the first app with sign-in makes
the key); the apps routes and userinfo answer 401 without a session or token; a foreign origin write 403; MCP metadata 200;
the global CSP has `frame-src 'self' https://www.youtube-nocookie.com` and `frame-ancestors 'none'`;
https://orbit.wellrox.com/ answers 307 to the exe.dev login. The signed-in Apps page and a real sign-in were **not** tested
on production from this VM: they need a person's login.

Gateway: installed per `docs/apps.md`, tunnel section, step 2. Local checks on `127.0.0.1:8400`: `/oauth/jwks` 200,
`POST /oauth/token` 401 with a wrong client, and 404 for `/login`, `/`, `/api/v1/auth/me`, `/oauth/authorize`, traversal,
encoded paths and `GET /oauth/token`. `cloudflared` is on hold: not installed, no tunnel. The Products app is not added yet.

Rollback (an older binary cannot read a version 67 database; preserve the current database first; work after the snapshot
is lost):

```sh
sudo systemctl disable --now orbit-oidc-gateway
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-aedbc85 backup verify 01a18c97-844c-7482-998d-618f250d27be && /usr/local/bin/orbit-aedbc85 backup restore 01a18c97-844c-7482-998d-618f250d27be'
sudo install -m 755 /usr/local/bin/orbit-aedbc85 /usr/local/bin/orbit
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-6808e1b.tgz
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### October 30, 2026 upgrade: agent model and thinking level

Merged the `agent-model-setting` branch (`c65ffc4`, which contains `main` up to `c4ca69c`) into `main` (merge
`aedbc85`); the merged tree equals the tested branch. Tests on this code: sidecar typecheck and 24 tests; web
typecheck, lint and build; mobile typecheck and 135 tests; `agent_api` (13), `app_smoke` (18) and `backup` (21) on
SQLite and Postgres; platform `database` (43) on Postgres. Platform `database` on SQLite is intermittent:
`page_search_migration_backfills_and_tracks_pages` fails with "malformed inverted index for FTS5 table
main.page_search" (the `PRAGMA integrity_check` false positive in `.ai/lessons.md`). `c4ca69c` shows the same failure
(run 7 of a series stopped at the first failure; another session measured 3 of 15 full runs on both trees), so it does
not come from this change; the test is not changed yet. The iOS bundle was not checked (no Metro server). The image
`orbit:aedbc85` built with the limited builder and `deploy/smoke.sh` passed.

Rehearsed migration 66 (`0066_agent_model_settings.sql`, one new table) on a copy in
`/var/lib/orbit/rehearsal-aedbc85-T3zWkq` (deleted afterwards). Stopped `orbit-agent` and `orbit`. Counts before:
schema 65, 6 users, 1 workspace, 2 projects, 15 tasks, 18 pages, 15 attachment blobs, 370 chat messages, 35 agent
inputs, 3 ChatGPT connections, 0 agent memories, 0 integrations, 0 team instructions. Created and verified snapshot
`01a18c0f-83d8-72b8-b885-2b44c623a630` (`/var/backups/orbit/snapshots/01a18c0f-83d8-72b8-b885-2b44c623a630`) with the old CLI. Saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-aedbc85.tgz` and the old sidecar code as
`/opt/orbit-agent.before-aedbc85`; the old executable is `/usr/local/bin/orbit-29c694c` and the new one is also kept
as `/usr/local/bin/orbit-aedbc85`. Applied migration 66 live: schema version 66, quick-check and foreign-key checks
pass, all counts unchanged. Installed the new sidecar `src`; `package.json`, `package-lock.json` and `tsconfig.json`
did not change. `/etc/orbit/orbit.env`, `/etc/orbit/agent.env` and nginx did not change.

Incident during this deploy: the sidecar did not start for about 30 seconds after the switch (09:06 to 09:07 UTC)
because `/opt/orbit-agent/node_modules` was empty. At 07:32 UTC, `rm -rf` on a path with a trailing slash went through a
worktree symlink to that directory; the running sidecar did not show it until it restarted. Restored from
`/opt/orbit-agent.before-29c694c` (same lockfile, also identical to the `before-51c3035` copy), in `/opt/orbit-agent` and
in `/opt/orbit-agent.before-aedbc85`. No input was queued in that time.

Verified: `orbit`, `orbit-agent` and nginx are active; readiness (all checks); revision `aedbc85`; sidecar health
`mock: false`; sidecar `/models` lists 7 models with default `gpt-6.1-sol` and answers 401 without the secret; the
internal inputs route gives `model: null, thinking: null` with the secret and 401 without it;
`/api/v1/admin/agent/model` answers 401 without a session and 403 for a foreign origin; `agent_model_settings` is empty,
so runs keep `gpt-6.1-sol` with no thinking level; https://orbit.wellrox.com/ answers 307 to the exe.dev login. Admin → AI
agent was checked signed in, in a browser on loopback, against a copy of the migrated production database served by the
new binary with the mock sidecar (a session was added and the push subscriptions removed in the copy only; the copy was
deleted): the page shows "Default (GPT-6.1 Sol)" and thinking "Default", and a mock run answered `Model: gpt-6.1-sol,
thinking: default`. A real agent run on production and the live signed-in page were **not** tested from this VM: they
need a person's login and ChatGPT account. Stripe was not configured.

Rollback (an older binary cannot read a version 66 database; preserve the current database first; work after the
snapshot is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-29c694c backup verify 01a18c0f-83d8-72b8-b885-2b44c623a630 && /usr/local/bin/orbit-29c694c backup restore 01a18c0f-83d8-72b8-b885-2b44c623a630'
sudo install -m 755 /usr/local/bin/orbit-29c694c /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo cp -a /opt/orbit-agent.before-aedbc85 /opt/orbit-agent
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-aedbc85.tgz
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### October 30, 2026 upgrade: agent tools (integrations)

Merged the `agent-integrations` branch (through `b9fef38`, which already contains `main` up to `dcf4b8a`) into
`main` (merge `29c694c`); the merged tree equals the tested branch. The branch session ran, on the code of this
tree: clippy (`-D warnings`), `agent_integrations` (4, with local fake MCP and HTTP servers), `agent_api` (11),
`app_smoke` (18), platform `database` (43) and `backup` (21) on SQLite and Postgres; the sidecar typecheck and its
23 tests; the web typecheck, lint and build; and a browser run on a local test instance (owner page, approval
question, a teammate's "yes" refused, the driver's "yes" runs the write once). The image `orbit:29c694c` built with
the limited builder and `deploy/smoke.sh` passed.

Stopped `orbit-agent` and `orbit`. Counts before: schema 64, 6 users, 1 workspace, 2 projects, 15 tasks,
18 pages, 15 attachment blobs, 370 chat messages, 35 agent inputs, 3 ChatGPT connections, 0 agent memories.
Created and verified snapshot `01a18b85-244e-75b7-a046-a1314f0b8b07`
(`/var/backups/orbit/snapshots/01a18b85-244e-75b7-a046-a1314f0b8b07`) with the old CLI. Saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-29c694c.tgz` and the old sidecar code as
`/opt/orbit-agent.before-29c694c`; the old executable is `/usr/local/bin/orbit-51c3035` and the new one is also
kept as `/usr/local/bin/orbit-29c694c`. Rehearsed migration 65 (`0065_agent_integrations.sql`, two new tables) in
`/var/lib/orbit/rehearsal-29c694c-1J8f4d`, then applied it live: schema version 65, quick-check and foreign-key
checks pass, all counts unchanged. Installed the new sidecar `src` (with `integrations.ts`); `package.json`,
`package-lock.json` and `tsconfig.json` did not change. `/etc/orbit/orbit.env`, `/etc/orbit/agent.env` and nginx
did not change.

Verified: `orbit`, `orbit-agent` and nginx are active; readiness (all checks); revision `29c694c`; sidecar health
`mock: false`; the internal agent API answers 200 with the sidecar's secret and 401 without it;
`/api/v1/workspaces/<id>/agent-integrations`, `.../agent-tools`, `.../agent` and `/api/v1/agent` answer 401 without
a session; origin checks (400/403); the frontend serves `/settings/agent-tools`; https://orbit.wellrox.com/
answers 307/401 to the exe.dev login. Workspace settings → Agent tools was checked signed in, in a browser on the
URL `https://orbit.wellrox.com`, against a copy of the migrated production database served by the new binary (a
session was added to the copy only; no SMTP or S3 is configured; the copy was deleted): the page and its
navigation link load without errors. No agent tool is set up in production; an agent run with one needs a
person's ChatGPT account and was not tested from this VM. Stripe was not configured.

Rollback (an older binary cannot read a version 65 database; preserve the current database first; work after the
snapshot is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-51c3035 backup verify 01a18b85-244e-75b7-a046-a1314f0b8b07 && /usr/local/bin/orbit-51c3035 backup restore 01a18b85-244e-75b7-a046-a1314f0b8b07'
sudo install -m 755 /usr/local/bin/orbit-51c3035 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo cp -a /opt/orbit-agent.before-29c694c /opt/orbit-agent
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-29c694c.tgz
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### October 29, 2026 upgrade: agent name and team instructions

Merged the `agent-settings` branch (through `f5f68e1`, which already contains `main` up to `de26aa6`) into `main`
(merge `51c3035`). The merged tree is the tested branch plus `docs/donna-migration.md` (`21a3323`). The branch
session ran the sidecar, web, mobile (with the iOS `expo export`), clippy, `api-check`, and Rust tests on SQLite and
Postgres. On merged `main`: the sidecar typecheck and its 22 tests passed; `agent_api` (11), `database` (43) and
`backup` (21) passed on SQLite (same Rust code as the branch build); the image `orbit:51c3035` built with the
limited builder and `deploy/smoke.sh` passed.

Stopped `orbit-agent` and `orbit`. Created and verified snapshot `01a1893b-753a-7113-9e6f-a98aae29cf64`
(`/var/backups/orbit/snapshots/01a1893b-753a-7113-9e6f-a98aae29cf64`) with the old CLI. Saved the sidecar data as
`/var/backups/orbit-agent/orbit-agent-before-51c3035.tgz`, the old sidecar code as `/opt/orbit-agent.before-51c3035`
and the old executable as `/usr/local/bin/orbit-1a80ba8`. Rehearsed migration 64
(`0064_agent_team_instructions.sql`, a new table only) in `/var/lib/orbit/rehearsal-51c3035-e2Uksg`, then applied it
live: schema version 64, quick-check and foreign-key checks pass, counts unchanged (6 users, 1 workspace,
2 projects, 10 tasks, 340 chat messages, 21 agent inputs, 3 ChatGPT connections). Installed the new sidecar code
(`src` with `prompt.ts`); `package.json` and `package-lock.json` did not change, so `node_modules` is the installed
copy. `/etc/orbit/orbit.env`, `/etc/orbit/agent.env` and nginx did not change.

Verified: `orbit`, `orbit-agent` and nginx are active; readiness (all checks); revision `51c3035`; the sidecar polls
without errors and its health reports `mock: false`; the internal agent API returns `bot_name` "Orbit Agent" with the
sidecar's secret and 401 without it; `/api/v1/admin/agent`, `/api/v1/workspaces/<id>/agent` and `/api/v1/agent`
answer 401 without a session; origin checks (400/403); the frontend serves `/admin/agent`;
https://orbit.wellrox.com/ answers 307 to the exe.dev login. Admin → AI agent, Workspace settings → AI agent and
Account → AI agent were checked signed in on a copy of the migrated production database served by the new binary
(no production session was created; the copy was deleted): they load and show the name "Orbit Agent". The name is
unchanged and no team instructions are set. An agent run with team instructions needs a person's ChatGPT account
and was not tested from this VM. Stripe was not configured.

Rollback (an older binary cannot read a version 64 database; preserve the current database first; work after the
snapshot is lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-1a80ba8 backup verify 01a1893b-753a-7113-9e6f-a98aae29cf64 && /usr/local/bin/orbit-1a80ba8 backup restore 01a1893b-753a-7113-9e6f-a98aae29cf64'
sudo install -m 755 /usr/local/bin/orbit-1a80ba8 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo cp -a /opt/orbit-agent.before-51c3035 /opt/orbit-agent
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-51c3035.tgz
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

### October 29, 2026 upgrade: agent compaction (sidecar only)

Merged the `agent-compaction` branch (2 commits, through `9d2d551`, based on `ae06487`)
into `main` without conflicts (merge `01cd6b0`). It changes only `apps/agent` and docs, so
Orbit's binary (`orbit:1a80ba8`), its database and nginx did not change. On merged `main`:
the sidecar typecheck and its 20 tests passed.

Stopped `orbit-agent`. Saved its data as
`/var/backups/orbit-agent/orbit-agent-before-01cd6b0.tgz` and the old code as
`/opt/orbit-agent.before-01cd6b0`. Installed the new code (`src` with `compaction.ts`,
`package.json`, `package-lock.json`, `tsconfig.json`). `package.json` and
`package-lock.json` did not change and this VM has no `npm`, so `node_modules` is the
installed production copy. Started `orbit-agent`. `/etc/orbit/agent.env` did not change:
the defaults apply (`AGENT_COMPACT_TOKENS` 250000, `AGENT_COMPACT_MODEL` `gpt-6-luna`,
`AGENT_COMPACT_THINKING` `high`).

Verified: `orbit`, `orbit-agent` and nginx are active; Orbit readiness (all checks); the
sidecar started with the new settings and polls Orbit's queue without errors; sidecar health
`mock: false`; the internal agent API answers 200 with the sidecar's secret and 401 without
it; `/api/v1/agent` 401; https://orbit.wellrox.com/ answers 307 to the exe.dev login.
`pi.sqlite` is the same before and after (5 conversations, 39 entries, no open tasks); no
conversation is near 250k tokens yet, so no compaction ran. An agent run in chat needs a
signed-in person and their ChatGPT account and was not tested from this VM.

Rollback (sidecar only; agent work after the deploy is lost):

```sh
sudo systemctl stop orbit-agent
sudo rm -rf /opt/orbit-agent && sudo cp -a /opt/orbit-agent.before-01cd6b0 /opt/orbit-agent
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-01cd6b0.tgz
sudo systemctl start orbit-agent
curl -fsS http://127.0.0.1:8790/health
```

### October 29, 2026 upgrade: agent memory

Merged the `agent-memory` branch (6 commits, through `75eb8a1`, based on `59e35f7`) into
`main` without conflicts (merge `1a80ba8`). The merged tree is the tested branch plus
this file only. The branch session ran the full suite (Rust on SQLite and Postgres,
sidecar, web, mobile, clippy, api-check). On merged `main`: the sidecar typecheck and its
8 tests passed, the release image `orbit:1a80ba8` built, and `deploy/smoke.sh` passed.

Stopped `orbit-agent` and `orbit`. Created and verified snapshot
`01a188ce-c5bf-74d5-96d8-8db0e32cdef2`
(`/var/backups/orbit/snapshots/01a188ce-c5bf-74d5-96d8-8db0e32cdef2`) with the old CLI.
Saved the sidecar data as `/var/backups/orbit-agent/orbit-agent-before-1a80ba8.tgz` and
the old sidecar code as `/opt/orbit-agent.before-1a80ba8`. Rehearsed migration 63
(`0063_agent_memory.sql`) in `/var/lib/orbit/rehearsal-1a80ba8-DwOWZ4`, then applied it
live: schema version 63, quick-check and foreign-key checks pass, counts unchanged
(6 users, 1 workspace, 2 projects, 10 tasks, 12 blobs, 266 chat messages, 2 ChatGPT
connections, 12 agent inputs). Installed the new sidecar code (with `memory.ts`).

Orbit, the sidecar and nginx are active. Verified: readiness (all checks), revision
`1a80ba8`, frontend and assets, origin checks (400/403), the agent memory routes
(`/api/v1/workspaces/<id>/agent-memory/{team,private}` and `.../wake`) answer 401
without a session (an unknown route answers 404), `/api/v1/agent` 401, sidecar health
`mock: false`, the internal agent API accepts the sidecar's secret, and
https://orbit.wellrox.com/ answers 307 to the exe.dev login. nginx did not change.
A signed-in check of Account settings → Agent memory and an agent run with memory were
not tested from this VM.

Rollback (an older binary cannot read a version 63 database; preserve the current
database first; memory and chat written after the snapshot are lost):

```sh
sudo systemctl stop orbit-agent orbit
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-59e35f7 backup verify 01a188ce-c5bf-74d5-96d8-8db0e32cdef2 && /usr/local/bin/orbit-59e35f7 backup restore 01a188ce-c5bf-74d5-96d8-8db0e32cdef2'
sudo install -m 755 /usr/local/bin/orbit-59e35f7 /usr/local/bin/orbit
sudo rm -rf /opt/orbit-agent && sudo cp -a /opt/orbit-agent.before-1a80ba8 /opt/orbit-agent
sudo rm -rf /var/lib/orbit-agent && sudo tar -C /var/lib -xzf /var/backups/orbit-agent/orbit-agent-before-1a80ba8.tgz
sudo systemctl start orbit && sleep 4 && sudo systemctl start orbit-agent
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

The previous executable is `/usr/local/bin/orbit-59e35f7`. `/etc/orbit/orbit.env` and
`/etc/orbit/agent.env` did not change.

### October 29, 2026 upgrade: team agent

Merged the `team-agent` branch (6 commits, through `bbb3fcb`) into `main` without
conflicts (merge `59e35f7`). Checks on the merge passed: clippy, 960 Rust tests (with
`agent_api`), `api-check`, web build/lint, the agent typecheck and tests, packages, and the
mobile typecheck. Not clean before this merge and not caused by it: `cargo fmt --check`
reports drift in upstream files, and two timing-dependent tests in
`apps/web/src/features/tasks/components/TaskList.test.tsx` also fail on the branch alone.

Built `orbit:59e35f7` locally (as `ci.yml`), and `deploy/smoke.sh` passed. Stopped Orbit,
created and verified snapshot `01a18843-5e7f-70d2-8ef7-e2148acabd35`
(`/var/backups/orbit/snapshots/01a18843-5e7f-70d2-8ef7-e2148acabd35`) with the old CLI,
and rehearsed migration 62 (`0062_agent.sql`) in
`/var/lib/orbit/rehearsal-59e35f7-WGf9zU`. Applied it live: schema version 62,
quick-check and foreign-key checks pass, counts unchanged (5 users, 1 workspace,
2 projects, 10 tasks, 12 blobs, 228 chat messages). Orbit created the `Orbit Agent` bot
user and its workspace membership at start.

Installed the sidecar as described in "Team agent sidecar" with a new secret (not the test
instance's). Verified: Orbit readiness (all checks), revision `59e35f7`, frontend and
assets, HSTS/CSP, origin checks (400/403), `/api/v1/agent` rejects unauthenticated
requests (401), the sidecar health reports `mock: false`, the sidecar accepts Orbit's
secret on `/login/<user>` (the call behind the "online" state) and rejects requests
without it, Orbit's internal agent API accepts the sidecar's secret and rejects a wrong
one, and https://orbit.wellrox.com/ answers 307 to the exe.dev login. nginx did not
change. A signed-in check of Account → AI agent, a ChatGPT connection and an agent run
were not tested from this VM.

Rollback (this changes data; preserve the current database first):

```sh
sudo systemctl disable --now orbit-agent
sudo systemctl stop orbit
sudo cp -p /etc/orbit/orbit.env.before-agent /etc/orbit/orbit.env
sudo -u orbit bash -c 'set -a; source /etc/orbit/orbit.env; set +a; /usr/local/bin/orbit-6af5e60 backup verify 01a18843-5e7f-70d2-8ef7-e2148acabd35 && /usr/local/bin/orbit-6af5e60 backup restore 01a18843-5e7f-70d2-8ef7-e2148acabd35'
sudo install -m 755 /usr/local/bin/orbit-6af5e60 /usr/local/bin/orbit
sudo systemctl start orbit
curl -fsS -H 'X-Forwarded-Proto: https' http://127.0.0.1:8000/health/ready
```

The previous executable is `/usr/local/bin/orbit-6af5e60`; the previous Orbit
environment is `/etc/orbit/orbit.env.before-agent`. Chat, tasks and ChatGPT
connections made after the snapshot are lost by a restore.

### October 29, 2026 upgrade (locally built image)

Merged seven new commits from `origin/main`, through `bdaaecf`. That last
commit (pronouns removal) exists only on the DaveDushi/orbit fork, whose
GitHub Actions are off, so no registry publishes an image for it. The image
was therefore built locally from merge commit `6af5e60` with
`docker build --build-arg ORBIT_BUILD_REVISION=<full sha> -t orbit:6af5e60 .`
(as `ci.yml` does), and `deploy/smoke.sh orbit:6af5e60` passed before the
binary was extracted. The live `/orbit-build.json` confirms revision `6af5e60`.

Stopped Orbit, created and verified snapshot
`01a187bd-84d4-7706-83ad-a94be5865254` with the old CLI, and rehearsed
migrations 60–61 against a copy in `/var/lib/orbit/rehearsal-6af5e60-FoxSJS`.
Integrity and foreign-key checks passed, with counts unchanged. Applied the
same two migrations to the live database and restarted. Live quick-check and
foreign-key checks pass; counts remain 5 users, 1 workspace, 2 projects,
10 tasks and 12 attachment blobs.

Migration 61 drops `users.pronouns`; old values exist only in the snapshot
above. Migration 60 adds `attachment_blobs.deleted_at` for admin file
deletion. Stripe was not configured; cloud billing remains disabled.

Orbit and nginx are active and enabled. Verification through local nginx
with the HTTPS forwarding header passed: liveness, all readiness checks,
completed setup, matching embedded revision, frontend and three referenced
assets, HSTS/CSP, unauthenticated API rejection (401), canonical-origin login
body validation (400), and unrelated-origin rejection (403). No recent service
warnings. `orbit.wellrox.com` did not resolve at that time because its CNAME
still pointed to the old VM name (fixed after the rename below), so
public-domain access and authenticated browser workflows were not tested.

The previous executable is `/usr/local/bin/orbit-45df05b`. Rollback requires
the matching snapshot above, because the live schema advanced.

### October 27, 2026 evening upgrade

Fetched and merged seven new commits from `origin/main`, through `45df05b`.
Installed the executable extracted from `ghcr.io/coollabsio/orbit:45df05b`
at the image digest above after the isolated `deploy/smoke.sh` suite passed.
The live `/orbit-build.json` confirms the full upstream revision above.

Stopped Orbit, created and verified snapshot
`01a17edf-c340-77e3-9dd5-ebdb73ed90dc`, and rehearsed migrations 57–59
against a separate database copy. Full integrity and foreign-key checks
passed, with user/workspace/project/task counts unchanged. Applied the same
three migrations to the live database and restarted. Live quick-check and
foreign-key checks pass; counts remain 5 users, 1 workspace, 2 projects
and 10 tasks.

The default workspace storage quota changed from 5,000,000,000 to
1,000,000,000 bytes, as specified by migration 59. Cloud billing remains
disabled (`ORBIT_CLOUD` is unset/false); the new trial restrictions do not
apply to this self-hosted installation. One workspace is now marked
billing-exempt by migration 57. Existing files, app key, storage backend,
production environment and origin/proxy settings were preserved.

Orbit and nginx are active and enabled. Verification through local nginx
with the HTTPS forwarding header passed: liveness, all readiness checks,
completed setup, matching embedded revision, frontend and three referenced
assets, HSTS/CSP, unauthenticated API rejection, canonical-origin login body
validation (400), and unrelated-origin rejection (403). No recent service
warnings were reported. Authenticated browser workflows and external
private-domain access were not tested; no native mobile build was deployed.

The previous executable is `/usr/local/bin/orbit-4f149f1`.
**Rollback requires the matching pre-upgrade snapshot above**, not just the
old executable, because the live schema advanced. Preserve current data
before any restore; changes since that snapshot would be lost. Stop Orbit,
verify and restore that snapshot using the matching old CLI and existing
environment, restore the old executable, then start and verify readiness.
The environment-based systemd configuration does not need to change.

Update highlights: new layout default on web/mobile; resizable page-list
sidebar on web; regrouped workspace/admin settings with dedicated Email
and Limits pages; optional workspace-owned S3 file storage with background
file relocation; largest-file usage details; Cloud trial/plan UI and mobile
billing notices. These web/mobile feature changes came together from upstream;
this deployment changed no application code.

### October 27, 2026 upgrade

Fetched and merged `origin/main`, retaining the VM deployment documentation.
Installed the executable extracted from `ghcr.io/coollabsio/orbit:4f149f1`
at the image digest above after `deploy/smoke.sh` passed.
`/orbit-build.json` confirms the full upstream revision above.

Translated all existing TOML settings to `/etc/orbit/orbit.env` (root:orbit,
mode 640) and validated them with the new binary. The systemd drop-in loads
that file and replaces the obsolete `--config` command. The existing app key,
SQLite paths, canonical origin, loopback-only bind, proxy trust and limits
are unchanged.

Created and verified pre-upgrade snapshot
`01a17c80-10e3-7071-b2ea-2be1e9d38ca2`. Rehearsed migrations 47–56 against a
copy of its database: integrity passed, no foreign-key violations, and user,
workspace, project and task counts were unchanged. Applied the same ten
migrations to the live database while Orbit was stopped, then restarted.
After restart, the database still has 5 users, 1 workspace, 2 projects and
10 tasks; SQLite quick-check passes with no foreign-key violations.

Orbit and nginx are active and enabled. Checks through local nginx with the
HTTPS forwarding header passed: liveness/readiness, completed setup,
unauthenticated API rejection, embedded frontend and its three referenced
assets, HSTS/CSP, canonical-origin login validation (400 for an empty body),
and unrelated-origin rejection (403). No authenticated browser workflows or
external private-domain access were tested.

The previous executable is `/usr/local/bin/orbit-d83ce6c`, with the previous
base unit saved at `/etc/orbit/orbit.service.before-4f149f1`. **Rollback needs
the matching pre-upgrade database snapshot**, not only the old executable:
stop Orbit, use the old CLI with the retained TOML to verify/restore the
snapshot, restore the previous executable/unit, disable the environment
drop-in, reload systemd, then start and verify readiness. Preserve current
data before restoring; changes since the snapshot would be lost.

### October 14, 2026 upgrade

Merged `origin/main` while retaining the VM deployment documentation commits.
Installed the binary from `ghcr.io/coollabsio/orbit:d83ce6c` after the isolated
production image smoke suite passed. The binary embeds the full upstream
revision above. Existing SQLite storage and production configuration were kept;
Postgres support does not change this instance's database backend.

Stopped Orbit and created and verified snapshot
`01a13996-4324-7168-88dd-25ecc5cff4de` before installing the new binary.
The new CLI reported the existing database schema current. The previous
executable is retained at `/usr/local/bin/orbit-599976c`.
For rollback, stop Orbit before replacing the executable; if a future upgrade
changes the schema, restore its matching verified snapshot before using an
older executable.

After restart, Orbit and nginx are active. Readiness reports all checks healthy,
the embedded frontend returns 200 with HSTS and CSP, setup remains complete,
the canonical origin reaches login validation, and an unrelated origin is
rejected with 403. Authenticated browser workflows were not tested.

Upstream production image smoke suite passed: non-root execution, HTTPS
boundary, embedded frontend, setup required, no seeded login, production
seed/reset rejection, and restart readiness. Deployed service readiness,
frontend assets, security headers, origin rejection and local backup verification
passed. Private public-URL browser access could not be tested from this VM;
the owner should complete that check when opening the setup link. Multi-user
collaboration, SMTP and off-host recovery still require configuration/testing.

### December 6, 2026: ORBIT_PUBLIC_APP_URL turned on ("Sign in with Orbit" from the iPhone; config only, server e1622cb)

The owner set the Cloudflare Access Auth URL to `https://orbit-app.easytomanage.com/oauth/authorize` and chose to skip
the GitHub App callback URL (production has 0 GitHub user connections; add
`https://orbit-app.easytomanage.com/api/v1/integrations/github/user/callback` before anyone connects GitHub from the
iPhone). `sudo bash /root/ops/app-host/enable.sh --owner-steps-done` at 16:13:29 UTC (restart about 30 s): config check
OK, health ready on both hosts, app-host `/oauth/authorize` without a session → 303 to `orbit-app…/login?return_to=…`,
passkeys off on the app host and on on the public origin, native wrong login on the app host → 401, services active.
Rollback: `sudo bash /root/ops/app-host/disable.sh` (restores `/etc/orbit/orbit.env.before-app-host`, restarts Orbit).
