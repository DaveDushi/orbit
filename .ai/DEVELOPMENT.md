# Development and operations

## Requirements

- Go 1.27 (`go.mod`; the image builds with the newest 1.27 patch release)
- Bun 1.4.4 or later
- Node 22.19 or later, only for the team agent sidecar (`apps/agent`, see `docs/agent.md`)
- Just
- Docker only for OCI builds

## Setup and local development

```bash
just setup
just dev
```

`just dev` starts Orbit at `http://127.0.0.1:8080` and Vite at `http://127.0.0.1:8888`. Vite proxies `/api`, `/mcp`, OAuth discovery, and OAuth protocol endpoints to the Go server. The backend public origin follows the web port for OAuth redirects. Vite updates frontend code with hot module replacement. A lightweight watcher (`scripts/dev-server-watch.sh`) rebuilds and restarts the Go server (`go run ./server/cmd/orbit`) when a Go source, migration, `go.mod`/`go.sum` or `openapi.json` file changes. It runs pending migrations and idempotent development seeding (`migrate run --seed`) before each backend start, so schema changes do not require a manual restart. The recipe records and stops only its own child processes.

`just db-reset` is an explicit development-only destructive reset. `just seed` is idempotent and prints the local seed account credentials after creating a representative workspace, project, workflow, and task. Each seed run also turns on **Open registration**, so new accounts can be tried in development; a change in **Admin → Settings** lasts only until the next backend restart. When no mail server is set, the seed sets the local Mailpit (see [`AGENTS.md`](../AGENTS.md)).

The underlying commands are:

```bash
cd apps/web
bun install --frozen-lockfile
bun run dev -- --host 127.0.0.1 --port 8888 --strictPort

# ORBIT_APP_KEY: the justfile exports the public development key; export the same value here.
ORBIT_ENV=development ORBIT_APP_KEY="$ORBIT_APP_KEY" go run ./server/cmd/orbit \
  --database data/development.sqlite \
  --attachments data/attachments \
  --backups backups \
  serve --listen 127.0.0.1:8080 --origin http://127.0.0.1:8888
```

The `justfile` sets a public development `ORBIT_APP_KEY` when none is set. To develop on Postgres, put `ORBIT_DATABASE_URL` in `.env.local` (see [`AGENTS.md`](../AGENTS.md) for the required database locale). `just dev` loads that file; `just db-reset` and `just seed` do not, so export the variables first.

## Verification commands

```bash
just test
just check
just e2e
```

`just check` runs the version check, the Vite production build, `gofmt`, `go vet`, all Go tests, frontend lint and tests, the API, agent and editor package tests, the mobile typecheck, the deterministic OpenAPI/client drift check (`just api-check`), and a release compilation with the embedded web app (`-tags webdist`). `just e2e` uses isolated SQLite and storage paths and exercises the setup-to-task flow in Playwright.

Direct commands remain supported:

```bash
gofmt -l server            # must print nothing
go vet ./server/...
go test ./server/...
ORBIT_TEST_POSTGRES_URL=postgres://orbit:orbit@127.0.0.1:15432/orbit go test ./server/...  # same suite on Postgres
cd apps/web && bun run lint && bun run test && bun run build
```

Run only the packages that cover your change while you work (`go test ./server/internal/<pkg>/...`, see
[`AGENTS.md`](../AGENTS.md)); `just check` is the full run.

## Shared build VM resource limits

Normal developer recipes remain unchanged. On the configured shared Linux VM, use the installed helper for
**all heavy native builds, checks, and tests** (Go, the web build, the desktop app's Cargo, Docker):

```bash
orbit-build go test ./server/...
orbit-build go build -tags webdist -o target/orbit ./server/cmd/orbit
PATH=/root/.local/node/bin:$PATH orbit-build bun --bun run build   # in apps/web
just limited go vet ./server/...
docker build -t orbit:local .
docker buildx build --builder=orbit-limited --load -t orbit:local .
```

`orbit-build` (the installed `scripts/build-limited.sh`) serializes heavy commands across users and
worktrees via `/var/lib/orbit-builds/build.lock`. It runs them in `orbit-builds.slice`, separate from
Jean, with an aggregate 8 GiB soft / 10 GiB hard memory budget. It preserves the invoking UID/GID, cwd,
environment, stdio, status, and normal termination signals. It also forces `CARGO_BUILD_JOBS=1` for the
desktop app's Cargo builds (`apps/desktop`), and the inherited reentry marker keeps a nested Cargo `rustc-wrapper`
call from reacquiring the lock. Do not set that marker yourself, override job limits, or restart Jean for build
memory pressure.

Both root and exedev have a global Cargo `rustc-wrapper` pointing to the helper as a backstop for raw Cargo commands
of the desktop app. Guard the whole command anyway, so the Go compiler, linkers, tests and all children are capped
too. The helper fails explicitly when VM prerequisites are unavailable; use normal recipes on other machines, not
this opt-in helper. `just limited` forwards its arguments to the helper.

The VM's installed Docker PATH wrapper sends `docker build` and `docker buildx build` through the
same lock and dedicated `orbit-limited` builder, rejecting conflicting builder flags. The actual
BuildKit container, not merely the client, is in the memory-limited slice. `docker build` loads the
image unless explicit export/load/push options are supplied; with `buildx build`, choose `--load`,
`--push`, or `--output` yourself. The first build has a cold, separate cache. Do not use alternate
builders, `/usr/bin/docker build`, Docker global-option forms (`docker --context … build`), or Compose
`--build` to bypass this setup. Build/tag with the limited builder, then run Compose without `--build`.

Operator setup, tracked systemd units and BuildKit configuration, and verification commands are in
[`deploy/README.md`](../deploy/README.md#shared-build-vm-operator-setup). The mock regression suite needs
no privileged services: `bash scripts/test-build-guards.sh`.

`orbit-deploy` (the installed `scripts/deploy-guard.sh`) is a separate lock for production deploys on the VM, with a
disk check before builds and a cleanup of old binaries and images. The steps are in `DEPLOYMENT.local.md`. Its mock
tests: `bash scripts/test-deploy-guard.sh`.

## Native production build

`just build` builds the frontend first, because the Go build embeds `apps/web/dist` (`-tags webdist`), and writes the
static binary to `target/orbit`:

```bash
just build
(umask 077 && openssl rand -base64 32 > /etc/orbit/app-key)  # once; keep a copy of this file off the server
export ORBIT_ENV=production \
  ORBIT_PUBLIC_ORIGIN=https://orbit.example.com \
  ORBIT_TRUSTED_PROXIES=127.0.0.1/32,::1/128 \
  ORBIT_APP_KEY_FILE=/etc/orbit/app-key
./target/orbit config check
./target/orbit config show
./target/orbit serve
```

Orbit reads its configuration only from `ORBIT_*` environment variables. For the full list and the defaults, see [Configuration](../docs/operations.md#configuration).

On a fresh database, the server prints one `Initial setup URL` to stderr. Open it in the browser, complete the Owner and workspace form, and store no copy of the token. If it expires before use, stop the server and run:

```bash
./target/orbit setup-token rotate
```

## OCI image

```bash
docker build --build-arg ORBIT_BUILD_REVISION="$(git rev-parse HEAD)" -t orbit:milestone-1 .
docker run --rm orbit:milestone-1 --help
docker run --name orbit --restart unless-stopped \
  -p 127.0.0.1:8080:8080 \
  -e ORBIT_PUBLIC_ORIGIN=https://orbit.example.com \
  -e ORBIT_TRUSTED_PROXIES=172.17.0.1/32 \
  -e ORBIT_APP_KEY=<base64 key, see docs/operations.md> \
  -v orbit-data:/var/lib/orbit \
  -v "$PWD/backups:/var/backups/orbit" \
  orbit:milestone-1
```

The final Alpine image runs as numeric user and group 65532. It contains the static Orbit binary, Bash for operator diagnostics, CA certificates, timezone data, and empty mount points. The image sets `ORBIT_ENV=production`, `ORBIT_TRUSTED_PROXIES=0.0.0.0/0,::/0`, binds to `0.0.0.0`, and keeps data in `/var/lib/orbit` and backups in `/var/backups/orbit`. Port 2525 is reserved for the deferred inbound SMTP milestone; this release does not listen on it.

## Reverse proxy and Tailscale

Set `ORBIT_PUBLIC_ORIGIN` to the exact external HTTPS origin. Bind to `0.0.0.0` for a container or Tailscale-reachable interface, then restrict access with the host firewall. Add only the actual proxy network to `ORBIT_TRUSTED_PROXIES`.

Prometheus metrics are disabled by default. To expose them on a private interface only, set `ORBIT_METRICS_LISTEN`, for example `127.0.0.1:9090`, and scrape `http://127.0.0.1:9090/metrics`. Never proxy this listener through the public site.

A local Caddy example:

```caddyfile
orbit.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

For Tailscale Serve:

```bash
tailscale serve --bg --https=443 http://127.0.0.1:8080
```

Use the resulting `https://<host>.<tailnet>.ts.net` value as `ORBIT_PUBLIC_ORIGIN`. Keep Orbit bound to `127.0.0.1` when Tailscale Serve runs on the same host. Trust `127.0.0.1/32` and `::1/128`, not the whole tailnet, unless a separate tailnet proxy sends forwarding headers.

## Migration, backup, and restore

Inspect and run migrations while Orbit is stopped:

```bash
orbit migrate status
orbit migrate run
```

Startup runs the same forward-only migration gate automatically. A destructive migration requires a verified pre-migration backup before it runs.

Backup commands:

```bash
orbit backup create
orbit backup list
orbit backup list --pre-migration
orbit backup verify <backup-id>
```

Restore procedure:

1. Stop Orbit. Restore refuses a database owned by a running process.
2. Restore first backs up the current data and prints that backup's ID: restore it to undo the restore. If the database is too damaged to back up, restore stops; copy the data directory by hand and add `--no-safety-backup`.
3. Run `orbit backup verify <backup-id>`.
4. Run `orbit backup restore <backup-id>`. A snapshot restores only into the same kind of database (SQLite or Postgres) it came from.
5. Run `orbit migrate status`.
6. Start Orbit and check `/health/ready` before sending traffic.

Weekly full database integrity checks use a durable schedule (on Postgres this check only tests the connection). Backups are created manually from Settings or the backup CLI while Orbit is stopped. Upload and retention file mutations share the in-process backup pause. Orbit retains up to 24 snapshots from the last day, plus 7 daily and 4 weekly snapshot buckets when enough manual snapshots exist. Operators must copy backups off-host and protect their permissions.

## Invitations, recovery, and SMTP status

Workspace Owners and Admins can generate manual invitation links in `/settings/members`. SMTP invitation delivery remains deferred.

Password recovery requests use the server's bounded administrator-delivery boundary. Until an outbound provider is added, an operator can issue a 30-minute link while Orbit is stopped:

```bash
orbit recovery-link \
  --email user@example.com \
  --origin https://orbit.example.com
```

Share that URL through an authenticated channel. Do not put it in logs or tickets. Orbit has no inbound SMTP listener or mailbox persistence in milestone one.

## Health and shutdown

- `GET /health/live` proves the event loop responds.
- `GET /health/ready` checks migrations, database integrity (SQLite `quick_check`, Postgres connection check), writable storage, scheduler tables, and critical config.
- The optional private metrics listener exposes bounded, identifier-free Prometheus counters at `GET /metrics`.
- Send SIGINT or SIGTERM through the container runtime. Orbit stops accepting HTTP and stops new job claims immediately, then gives the combined HTTP and worker drain 30 seconds to finish.
