# Orbit agent instructions

Read [`.ai/README.md`](.ai/README.md) first: it lists the project guides in order.

## Shared build VM resource controls

On the configured Linux VM (`/etc/systemd/system/orbit-builds.slice` exists), run heavy native commands
through `orbit-build`, for example `orbit-build go test ./server/...`, `orbit-build go build ./server/cmd/orbit`,
`orbit-build bun run build` or `orbit-build cargo build` (the desktop app, `apps/desktop`).
Never bypass the guard, run parallel heavy builds, or build in Jean's cgroup.
The shared lock serializes builds across users/worktrees; the separate slice has an 8 GiB soft / 10 GiB hard
memory budget.
Use `docker build` / `docker buildx build --builder=orbit-limited` through the installed Docker guard, or
`orbit-build /usr/bin/docker buildx build --builder=orbit-limited --load ...`.
Do not use alternate builders, `/usr/bin/docker build`, or Compose `--build`: build the image with the
limited builder first, then run Compose without `--build`. Do not restart Jean to manage build memory.
See [the development guide](.ai/DEVELOPMENT.md#shared-build-vm-resource-limits) and
[the VM operator runbook](deploy/README.md#shared-build-vm-operator-setup).
Other developer machines keep the normal portable recipes; `just limited …` is an explicit VM-only helper.

## Apps

The repo root is one Bun workspace: `apps/web` (Vite) and `apps/mobile` (Expo, see [`apps/mobile/AGENTS.md`](apps/mobile/AGENTS.md)).
Run `bun install` at the root. Both apps share one hoisted `node_modules`, so they must use the same `react` and
`react-dom` version. Find a package's files with module resolution, not a fixed `node_modules/…` path.

**Always port web changes to mobile.** When you change a feature, a behavior or a style in `apps/web`, make the
same change in `apps/mobile` in the same task, without waiting for the user to ask. A web task is not done until the
mobile port is done and checked (`bunx tsc --noEmit -p .` and `bun test src` in `apps/mobile`, and the iOS bundle
builds on the running Metro server). Skip a change only when mobile does not have the problem it fixes (for example,
a keyboard-only or desktop-only feature, or a fix for a component that mobile does not use). Then tell the user
which changes you did not port, and why. When mobile lacks a screen that the change needs, say so and offer to port
that screen.

## UI: help text goes in a tooltip

Do not put help paragraphs under a title, a field label or a switch label. For a card or section title, give the
text to `SettingsCard`'s `description`; for another heading, use `TitleTip`
(`apps/web/src/components/common/TitleTip.tsx`). Both give the title a solid underline (as in Coolify) and show the
text on hover, focus or tap (`HelpTip`). For a field or switch label, put the text in an info icon next to the label:
`InfoTip` (`apps/web/src/components/common/InfoTip.tsx`), for example
`<FieldLabel>Request URL <InfoTip text="…" /></FieldLabel>`. Short errors (`FieldError`), empty states, steps, links
and "why is this disabled" notes stay visible. Use this in new views, and change an old view to it when you edit that
view. On mobile, a tap shows the text: use `Input`'s `help` prop, `LabelTip` (`apps/mobile/src/ui/LabelTip.tsx`),
`OptionText`'s `help` prop, or the mobile `SettingsCard` `description`.

## Databases: SQLite and Postgres

Orbit runs on SQLite (default, `ORBIT_DATABASE_PATH`) or Postgres (`ORBIT_DATABASE_URL`).
Every change must work on both. The database layer is `server/internal/platform/db` (`db.Database` over
`database/sql`: modernc SQLite or pgx).

- **SQL:** write placeholders as `$1, $2, …` (never `?`; `placeholders.go` renumbers them for SQLite). Build dynamic
  SQL with `db.NewSqlBuilder` (`Push`, `PushBind`, `Separated`), never by gluing values into the string.
- **Rows and types:** flags are 0/1 `BIGINT` columns: bind `int64` (never `bool`), and scan boolean results such as
  `EXISTS (…)` into `db.Flag` (it reads both a Postgres `bool` and a SQLite `int64`).
- **Portable SQL:** use `ON CONFLICT` (not `INSERT OR IGNORE`), `IS [NOT] DISTINCT FROM` (not `IS $n`),
  `CAST(SUM(…) AS BIGINT)`, and `lower(…)` for case-insensitive text. When SQL must differ (search, JSON, time),
  branch on `database.Backend()` (`db.Sqlite` / `db.Postgres`).
- **Transactions:** on Postgres, an error ends the whole transaction, so do not catch a database error and continue
  in the same transaction.
- **Write locks:** on Postgres, write transactions take advisory locks that all servers share. On SQLite, every scope is
  `BEGIN IMMEDIATE`. Choose the scope for each new write transaction
  (classification: [`docs/specs/2026-11-19-write-lock-scopes.md`](docs/specs/2026-11-19-write-lock-scopes.md)):
  - `database.WorkspaceTransaction(ctx, workspaceID)`: the transaction reads and writes rows of one workspace only,
    and you know the workspace id before it starts. It can also write a shared row, but only when a unique
    constraint, `ON CONFLICT` or one atomic statement protects that row. Writes to other workspaces continue in
    parallel.
  - `database.ImmediateTransaction(ctx)` (global, blocks every writer on every server): the transaction reads and
    then writes rows that more than one workspace shares (users, sessions, instance settings, billing), or it touches
    more than one workspace. If you are not sure, use this scope.
  - `database.JobsTransaction(ctx)`: only for the job store.
- **Keep write transactions short.** Every writer of the scope waits for a write transaction, and after 30 s
  (`lock_timeout`) the waiting writers fail.
  - Do not make a network call inside a write transaction: no S3 or blob store call, HTTP, mail or DNS. Do the call
    before the transaction (for files: prepare the blob first, then finalize the rows in the transaction) or after
    the commit (for example, a job or an outbox row).
  - Do not wait (`time.Sleep`, a channel, an in-process lock) and do not do heavy CPU work (document merges, imports,
    search reindex) inside a write transaction. Do that work before the transaction, then check a version inside it.
  - Put a limit on loops: use batches of about 200 items per transaction, and multi-row `INSERT` statements built
    with `SqlBuilder`. A batch job must be safe to run again after a stop.
  - A background loop treats `db.IsTransientLockError` (lock timeout, pool timeout) and S3 errors as "retry on the
    next round". Such an error must never stop the server.
  - The monitor logs `slow write transaction holds a write lock` for each transaction that is older than 2 s. Its
    `application_name` field gives the file and line. Fix a new warning before you ship.
- **Migrations:** make a new one with `just new-migration <name>` (add `destructive` if it needs a backup first). It
  makes a SQLite and a Postgres file with the same UTC timestamp version, so parallel worktrees do not collide. Write
  the same change in both files. The runner (`platform/db/migrate.go`) builds the catalog from the files in
  `apps/server/migrations` and refuses a new 4-digit number, a duplicate version or a missing Postgres file. Do not
  add migrations by hand to a list, and never rename or edit 0001–0100.
- **Tests:** a test gets a migrated database from `server/internal/testdb`: `testdb.EachBackend(t, func(t, database))`
  runs it on SQLite and, when `ORBIT_TEST_POSTGRES_URL` is set, on Postgres as subtests. Run the packages that cover
  your change on both databases: `go test ./server/internal/<pkg>/...`, then the same with
  `ORBIT_TEST_POSTGRES_URL=postgres://orbit:orbit@127.0.0.1:15432/orbit`. A test that only makes sense on SQLite uses
  `testdb.Sqlite(t)` (or skips when `testdb.OnPostgres()`) and says why in one line.
- **Postgres setup:** the database must use `LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8' LOCALE 'C.UTF-8'`
  (Orbit refuses other databases), and the server needs `ORBIT_APP_KEY`. S3 for files and backups stays optional
  and is set in Admin → Storage. Operator details: [`docs/operations.md`](docs/operations.md).

## Tests: run the packages you changed

The server is one Go module (`server/`, module `github.com/coollabsio/orbit`). Package tests need no web build (the
web app is embedded only with `-tags webdist`).

- Run one package with `go test ./server/internal/<pkg>/...`, several with more paths, and one test with
  `go test ./server/internal/<pkg>/ -run 'TestName'`. Find the packages that cover your change with a search in
  `server/internal/` for the route, function or table you changed.
- Run the same packages again with `ORBIT_TEST_POSTGRES_URL=…` (above). Tests that need two servers on one database
  skip without it.
- When you change a signature that other code calls, run `go vet ./server/...` (it compiles every package and its
  tests without running them) and `gofmt -l server` (must print nothing); both are in `just check`.
- `just test` (`go test ./server/...` plus the web, API, agent and editor tests) and `just check` are the full
  runs. Run them only when the user asks for it, and on the shared VM always through `orbit-build`.

## Development mail: Mailpit

In development, Orbit sends mail to Mailpit (SMTP `127.0.0.1:11025`, inbox at `http://127.0.0.1:18026`). The dev
seed (`just dev`, `just seed`) sets this mail server when none is set, and opens registration. If you test sign-up,
invitations, recovery or email changes, make sure Mailpit runs (`docker ps --filter name=orbit-mailpit`), and start
it if needed:

```bash
docker start orbit-mailpit 2>/dev/null || docker run -d --name orbit-mailpit --restart unless-stopped \
  -p 127.0.0.1:11025:1025 -p 127.0.0.1:18026:8025 axllent/mailpit
```

Without Mailpit, sending fails. A mail server set in **Admin → Email** stays: the seed does not change it. If the
container runs but `docker port orbit-mailpit` prints nothing, it lost its network (seen on 2026-11-04): run
`docker network connect bridge orbit-mailpit && docker restart orbit-mailpit`.
