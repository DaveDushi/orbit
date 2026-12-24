# Lessons

## Migration history
- Do not squash or edit a migration after a local database has applied it. Orbit checks both version and checksum at startup. If an uncommitted migration must be consolidated, compare the old and new schemas and back up the database before reconciling its migration records; do not reset user data to make the dev server start.
- SQLite table rebuilds (to change a CHECK): the runner holds a transaction with `foreign_keys=ON`, so `PRAGMA foreign_keys=OFF` is a no-op and `ALTER TABLE … RENAME` fails on triggers that name the table. Copy rows aside, `DROP`, re-`CREATE` under the same name, re-insert under `PRAGMA defer_foreign_keys=ON`, then recreate the table's own indexes and triggers (see `0021`).
- Migration versions after 0100 are UTC timestamps (`just new-migration <name>`), so branches do not renumber on merge. The runner applies any migration that is not in `schema_migrations`, so a branch's earlier timestamp that merges later still runs. Two parallel migrations that change the same table can still clash in meaning: check the merged `main`.
- Upstream (coollabsio/orbit) numbers 0061–0098 differently from this fork (its 0097 is `owner_trials`, ours `github_task_labels`). Never copy an upstream 4-digit migration file as is: give a ported upstream migration a new timestamp version (SQLite and Postgres), and check that its tables do not already exist here (2026-11-12).
- Before cherry-picking an upstream mobile commit, check that every SDK function its screens import exists in our `packages/api/src/generated/sdk.gen.ts`: upstream mobile ports often build on upstream server features the fork never took (provider sign-in and its `/auth/providers/exchange` handoff, outgoing task webhooks, the Orbit Cloud account trial), and then there is nothing to port to (2026-11-19).
- An upstream commit can carry part of another feature: the server half of 1f29361d's storage `checking` flag came in f90a6178 (a 5xx logging fix). When a ported UI reads a field or route the server lacks, find its origin with `git log upstream/main -S'<text>'` and port that part too; also check that the fork has the upstream feature a commit builds on (the fork has no docs databases, importers or ORBIT_* settings layer) (2026-11-13).
- `scripts/dev-server-watch.sh` reruns `migrate run --seed` against the dev database on every source change, so a new migration is applied to the dev DB (and its checksum frozen) the moment it compiles. Get the SQL right before you save the migration file while the watcher runs (0023 was applied half-written this way on 2026-09-25).
- The migration runner (`server/internal/platform/db/migrate.go`) builds the catalog from the files in `apps/server/migrations`, and the backup and tests take the newest version from `Runner.LatestVersion()`. A new migration needs no other edit. A new route needs a contract entry: `packages/api/src/generated/openapi.json` is hand-kept (`orbit openapi` only writes the embedded copy back), so add the path and schemas there (for an upstream port, copy them from upstream's file), then run `cd apps/web && bun run api:generate` for the SDK; `app/openapi_test.go` checks that every operation of the contract has a Go route (2026-12-22).
- A rebuilt table becomes the *newest* FK child, and SQLite runs parent-delete cascades newest-child first. A `RESTRICT` reference to the rebuilt table (e.g. `tasks.status_id`) can then block a cascade that used to work. Hard deletes must delete the restricting children explicitly first.

## Build VM tooling
- Orbit refuses any unknown `ORBIT_*` environment setting at start ("unknown Orbit environment setting"), also in the deploy dry run. A new setting needs its key in `server/internal/platform/config`; a package that reads its own env var (as `agent` does) uses an ignored prefix (`ORBIT_AGENT_`, `ORBIT_DEV_`, `ORBIT_TEST_`, `ORBIT_MEDIA_`), and test scripts name their helper variables differently (`E2E_…`). Never add a new name to `/etc/orbit/orbit.env` before the binary that knows it is live (2026-10-29, 2026-11-16, 2026-12-09).
- A tool call ends after 10 minutes, but a build can wait longer than that for the shared lock alone. Start long `orbit-build` commands as `nohup env … orbit-build … > log 2>&1 < /dev/null & disown` and poll the log. A command that the timeout ended can still run (a backgrounded `setsid` in a subshell did): check `pgrep -af orbit-build` and `/proc/<pid>/cwd` before you start the same build again, or two builds write one log (2026-12-03).
- The build lock can stay with another session for 30+ minutes (a full `go test ./server/...`, a package with a 40-minute
  timeout), and each `orbit-build` call waits for it again. Put every check of a change (vet, the Go tests on SQLite and
  Postgres, `tsc -b`) in one script and queue it once (`nohup orbit-build script.sh > log &`), early; write code and run
  what needs no lock (`bun test` of one file, `oxlint`, a JS-only `expo export`) while it waits (2026-12-16).
- `/usr/bin/just` on the VM is 1.21.0 and cannot parse the justfile (`[positional-arguments]`), so every `just` recipe fails there, also on main. Run the recipe's own commands, for example `orbit-build bash -c 'cd apps/agent && npm run typecheck && npm test'` for `just agent-test` (2026-12-02).
- React Native Web drops `accessibilityState` (no `aria-checked`/`aria-selected` in the Expo web preview). Use the `aria-checked`/`aria-selected` props: React Native maps them to `accessibilityState` on iOS too (2026-12-02).
- The VM's system Node is 18, but Vite/rolldown and Playwright need Node 20+. Build the web app with `bun --bun run build` (also under `orbit-build`) and run Playwright scripts with `bun`, not `node`. The same holds for the Expo CLI (`bunx --bun expo export …`; plain `bunx expo export` fails with `configs.toReversed is not a function`); `eas-cli` needs a real Node 20+ in `PATH` (under `bun --bun` its upload fails with "Request body of 0 bytes"). Go package tests need no web build; only `-tags webdist` builds (`just build`, the image) embed `apps/web/dist`.
- `bun run api:generate` (`just api`) runs `openapi-ts` on the system Node and fails on Node 18 after it has emptied `packages/api/src/generated`. Run it with `PATH=/root/.local/node/bin:$PATH bun --bun run api:generate`, and regenerate `openapi.json` first (`go run ./server/cmd/orbit openapi --output packages/api/src/generated/openapi.json`) if the failed run deleted it.

- Screenshots of the Expo web build against a test instance: serve `expo export --platform web` and `/api` from one origin (a small Bun proxy), and start Chromium with `--disable-web-security`. Without it the login has a matching `Origin`, so the server sets a cookie and returns no session token, and presigned S3 PUTs fail on CORS. Drive in a test instance needs the installation bucket (Admin → Storage, any URL); a workspace bucket must be public `https` (2026-11-13). A proxy that drops `Origin`/`Referer`/`Cookie` on `/api` makes the Expo web build act like the iPhone app (bearer token), so Chromium needs no flags. To seed a fresh test instance by API: `setup-token init`, then `POST /setup/complete` and `/workspaces/invitations/accept` need the instance's `Origin` (403 `origin_forbidden` without it); `delivery: 'manual'` invitations return the accept URL, so no mail server is needed; setup creates no workspace (`POST /workspaces`). Save generated passwords before the first call.
- The Expo web preview's Bun proxy must relay WebSockets under `/api` too (`Bun.serve` `websocket` handlers that open the same path on the server): the Docs and task description editors use a ticket collab socket, and without the relay they stay on the loading bars, which looks like an app bug. A proxy for the built web app (cookie session) must also give the upstream socket the browser's `Cookie` and `Origin` (Bun: `new WebSocket(url, { headers })`), or the app shows "Reconnecting…" (2026-12-04). Drive in a test instance works with a local S3 store (RustFS image; Docker Hub has no `minio/minio` for this VM) created with `curl --aws-sigv4` (2026-11-17).
- `CI=1 bunx expo start` does not watch files: after an edit, restart Metro before new screenshots or an iOS bundle check, or they show the old code. Stop it by the PIDs of the `expo start` processes; a kill by working directory also hits your own shell (2026-11-17).
- Expo web preview screenshots: `expo export --platform web --dev` fails at run time ("Requiring unknown module"); use the normal export. The web preview opens no live socket, so to show live state (presence) feed real server frames into the app's store with `__r(<id>)` (the module id is the `},<id>,[` after a unique export name in `__common-*.js`). An `Animated` transition (a sheet closing) is caught half way with Playwright's `page.clock.install()` before `goto`, then `pauseAt` + `runFor(ms)`. `shot` helpers that wait before the screenshot turn a short press into a long press (2026-12-02).
- A local S3 for a test instance's Drive: a `versity/versitygw` container of its own (`posix /data`, a bucket is a folder in `/data`; the current image wants `ROOT_ACCESS_KEY_ID`/`ROOT_SECRET_ACCESS_KEY`), then `PUT /api/v1/admin/settings/s3` with `path_style: true`. Upload test files from Node (start upload, PUT the presigned URL, complete), not from the browser (CORS) (2026-11-16).
- A clean auto-merge can still break the build: a fixed-size table that both sides grew (`ToolCatalog` in `agent/profiles_core.go`) or a new call site of a type the other side extended (a mobile `newTaskBody` call without the new fields). Before you commit a merge, run `go vet ./server/...`, `just api-check` and typecheck every app (web, mobile, agent, `packages/api`) (2026-11-13).
- React Native Web's `Image` ignores `source.headers`, so images that need the bearer token (custom emoji, profile pictures) stay empty in the Expo web preview; iOS sends the header. Do not "fix" such blank tiles from a web screenshot (2026-11-13).
- Metro keeps its file map and transform cache in `/tmp`, shared by every worktree: an `expo export` can then fail on a path of another worktree (`Unable to resolve …/<other-worktree>/apps/mobile/…/PageEditor.dom.tsx`). Run exports with a private `TMPDIR=/tmp/<branch>-tmp` (delete it after), not `--clear`, which wipes the other sessions' cache. A JS-only `expo export` does not need `orbit-build` and should not wait behind a release image for its lock; run it with `nice` and `NODE_OPTIONS=--max-old-space-size=2048` (2026-11-17).
- `expo prebuild` (an EAS-style check) rewrites `apps/mobile/package.json` scripts to `expo run:*`: restore them, and delete the generated `ios/` after the check (2026-11-13).
- Run every cargo command of the desktop app (`apps/desktop`) on the VM through `orbit-build`, also `cargo fetch` and `cargo metadata`: cargo takes the shared `~/.cargo/.package-cache` lock, then its `rustc -vV` (through the guarded rustc wrapper) waits for the build lock. A guarded build that needs the package cache then waits for you: a deadlock across worktrees, no CPU, until the bare cargo is stopped (2026-11-18).
- A `-tags webdist` binary refuses to start when the embedded web build's `orbit-build.json` does not match (contract `orbit-api-v1`, revision = `main.revision`, so build the web app with `ORBIT_BUILD_REVISION` equal to the ldflag, or without both). A test instance that only needs the API is built without the tag: it then serves no web app and needs no `dist` (2026-11-18).

- `react-native-webview` hands every URL outside `originWhitelist` (default `http(s)://*`) to `Linking.openURL`, so a page can start `tel:` or another app's deep link without a tap: for untrusted pages set `originWhitelist={['*']}` and decide in `onShouldStartLoadWithRequest`. Its class types `WebView<P = undefined>` as `WebViewProps & undefined` (`never` in TS 6): write `<WebView<object>>`. Expo DOM components keep `@expo/dom-webview` (2026-12-07).
- On React Native's New Architecture, `measureInWindow`, `measure` and `KeyboardAvoidingView` measure a view inside a `Modal` from the modal's top, not the screen's (`ModalHostView` is a root node in the shadow tree). A page sheet starts below the status bar, so keyboard math there was ~60 pt short (build 14: the send button stayed under the keyboard). Put every text composer in `KeyboardView`, and the content of a page sheet in `KeyboardSheetRoot` (`apps/mobile/src/ui/KeyboardView.tsx`); never `KeyboardAvoidingView` (2026-11-15).
- On iOS (Fabric) a ScrollView does not scroll while one of its ancestors is the JS responder (`RCTScrollViewComponentView` `_shouldDisableScrollInteraction`). A `Pressable` (long press on a message row) takes the responder on every touch, so a horizontal ScrollView inside it never scrolls; the web preview cannot show this (build 26 chat tables). Give the ScrollView's content `onStartShouldSetResponder={() => true}` (inside the ScrollView, not above it), as `SideScroll` does (2026-12-07).
- iOS presents a `Modal` opened inside another `Modal` on top of it. If the outer one hides while the inner one is still up (closing or not), UIKit dismisses only the inner one: the outer one stays, invisible, and takes every touch ("the app freezes", workspace switch from the drawer, 2026-12-04). A Modal that holds sheets or dialogs gives `ModalLayer` and stays visible until they have gone; give new sheets and dialogs `useNestedModal` (`apps/mobile/src/ui/NestedModal.ts`). The web preview cannot show this bug.
- iOS presents a picker, share sheet or browser (expo `currentViewController()`) on the top Modal that is not being dismissed. A row of a `BottomSheet` that opens one while the sheet's Modal still fades out gets it presented on that Modal, and the Modal's dismiss then dismisses the picker too: build 23 could not attach files in chat. Run such a row's action from `onClosed` (`data/sheet-action.ts`), never right after `onClose()` (2026-12-04).
- A migration dry run on a copy of production: copy the live file with `sqlite3 "file:/var/lib/orbit/orbit.sqlite?mode=ro" ".backup <copy>"` (never the live file), then `orbit --database <copy> … migrate run` with `ORBIT_ENV=production`, an `https` `ORBIT_PUBLIC_ORIGIN` and `ORBIT_TRUSTED_PROXIES`, or the binary refuses to start. Check `PRAGMA foreign_key_check` and `integrity_check` after, and delete the copy (2026-11-23).
- A hand-written rollback SQL file for the `sqlite3` CLI starts with `.bail on`: without it the CLI goes on after a failed statement, and a file that opens with `BEGIN` commits its earlier statements anyway (seen on an unmigrated copy, 2026-12-03). With `.bail on` the CLI exits non-zero and the open transaction rolls back. A migration that drops and refills an FTS table (`page_search`) needs its rollback to rebuild the old table, its triggers and rows; compare `sqlite_master` with the source after the rehearsal.

- To turn on an upstream-only domain (`registerUpstreamOnly` → `register`), also check what the fork stripped around
  it: its paths in `httpx` (origin exemptions in `security.go`, body limits in `limits.go`), its OpenAPI paths and
  schemas (merge them from upstream's `openapi.json`, regenerate the SDK), auth options fields with `json:"-"`, its
  permissions (absent from `allPermissions`), its shortcuts and web wiring, and the agent scope rules: an agent session
  may call every workspace route that `agent/scope.go` does not deny. Mail's provider webhooks answered
  `origin_forbidden` until `security.go` let them through (2026-12-10).

## Web build and CSP
- Tailwind utilities live in `@layer utilities`, so they lose to any unlayered third-party CSS whatever the specificity (BlockNote's `.ProseMirror table { table-layout: fixed; width: 100% }` beat `[&_…_table]:w-auto`). Use the `!` form for such overrides, and check the computed style in the browser (2026-12-11).
- DOMPurify does nothing useful under happy-dom (the web tests' DOM): its output kept `onerror` and `<script>`. Code that must sanitize in tests too needs a small allowlist walk over a `<template>` (see `mail/compose/signatureHtml.ts`) (2026-12-11).
- Browser features are gated by the server's `Permissions-Policy` header (`server/internal/httpx/security.go`), not only by the user's permission: `microphone=()` refused `getUserMedia` (voice notes) with "Permissions policy violation" while every unit test passed. A feature that needs the microphone, camera, location or payment must change that header, and be checked once in a real browser (2026-12-09).
- A sandboxed frame without `allow-same-origin` has an opaque origin, so its subresource requests carry no SameSite Lax/Strict cookie, also to the app's own host. The production web host sits behind the exe.dev login gate (cookie), so anything a mail frame loads (images, parts) must come from a host without the gate: mail content uses the app host (`Config.MailContentOrigin`). Check new frame content against production, not only a test instance without the gate (2026-12-15).
- The production CSP has no `font-src`, so `default-src 'self'` blocks a `data:` font. Vite inlines any asset under 4 kB as a `data:` URL; `vite.config.ts` keeps fonts as files (`assetsInlineLimit`). After you add a CSS package with fonts or images, check the built CSS for `data:` URLs and open the page once with the console open (KaTeX, 2026-12-02).

## JSON from Go
- A nil Go slice marshals as `null`, not `[]`: a static list that leaves a field empty (the Connectors catalog's
  `servers` for Shopify) crashed the whole web page on `.length`. Give every list field a non-nil value and guard it
  with a test that marshals the data and looks for `null` (`TestCatalogEntriesAreWellFormed`, 2026-12-23).

## Two database backends (SQLite + Postgres)
- `SqlBuilder.Separated(", ")` puts the separator before *every* `Push`/`PushBind` call after the first, so one
  multi-row `VALUES (…), (…)` built with several calls per row gets commas inside each row. Push the row's parts on
  the builder itself and the `, ` between rows by hand (`huddles/notes.go` `insertSegments`) (2026-12-16).
- All SQL goes through `server/internal/platform/db`: write `$1, $2, …` (the SQLite connector renumbers them), scan boolean results as `db.Flag`, bind flags as `int64`, and build dynamic SQL with `SqlBuilder` (rules in `AGENTS.md`). A SQL mistake that SQLite forgives can fail only on Postgres: run the package tests on both.
- Run the tests on Postgres with `ORBIT_TEST_POSTGRES_URL=postgres://orbit:orbit@127.0.0.1:15432/orbit`; `testdb.EachBackend` makes a new `orbit_test_<nanos>` database per test and drops it at the end.
- No Postgres listens on 15432 after a reboot unless the persistent dev one runs: `orbit-dev-pg` (volume `orbit-dev-pg-data`, `--restart unless-stopped`, databases `orbit` for tests and `orbit_dev` for `just dev`). A `--rm` container loses all data on reboot (the dev data was lost this way on 2026-10-24). For the full test suite use `-c max_connections=300`, at least 1 GB of memory and `--shm-size=1g` (the 64 MB default `/dev/shm` gives error 53100 mid-suite), or run the tests on a short-lived `--shm-size=1g` container on another port (same `POSTGRES_INITDB_ARGS`) and remove it after; rerun a failed package before you suspect the code. Drop leftover `orbit_test_%` databases only, never `orbit` or `orbit_dev`.

## iPhone app: native sockets are not the web preview
- A web viewport at iPhone size, or the Expo web preview, uses the browser's WebSocket and image decoding. The app's
  React Native WebSocket hands each binary message to the one JS thread as base64 (decode, then any re-encode, ~27 ms
  for an 86 KB JPEG in Hermes), so a stream that a browser shows easily can starve the app: cap the rate per client
  and measure it on a real page (moving content), not a still test page (cloud browser live view, 2026-12-22).

## iPhone app: several accounts on one phone
- The iPhone app keeps one QueryClient and one disk cache per account, but module-level stores (a `Map` of drafts, a `let` with a frame or a secret) live across accounts. A new module store that holds account data registers `onAccountChange(reset)` (`apps/mobile/src/data/account-reset.ts`), or data of account A shows under account B (two users of one server share conversation ids). Keychain keys for one account use its `slot`, never a fixed key (2026-12-16).

## Team agent transcripts are shared per thread
- One Pi conversation serves a whole chat thread, so anything a run reads (tool results, prompt sections) stays in the transcript for the next driver of that thread. Data that only one person may see (their private agent memory) is read only where that person is alone with the agent (a DM of two); see `.ai/agent-design.md`, "Memory", M2.

## Who can use an agent
- An agent's card can list only selected people. Every new path that starts agent work for a person or takes an agent's user id (queue an input, open a DM, assign, routine, card action) must check `agent::profiles::may_use` (or use `usable_agents`); an agent a person may not use answers like an unknown one. The apps keep such an agent in the members list (`agent_unavailable`) for names, so a new picker must leave it out (web `isPickable`) (2026-12-06).

## The default agent is one user for all workspaces
- The default agent's bot user (`agent_bot`) serves every workspace, so a table keyed by `agent_user_id` alone (sandbox settings and usage, egress rules, `agent_sandbox_stops`) is shared by all workspaces for it. A per-workspace feature for the default agent keeps its state per workspace (`agent_default_profiles`) and counts use from rows that carry `workspace_id`; its threads and sessions have `agent_user_id` NULL (2026-12-08).

## New agent tools
- Orbit keeps a snapshot of an external server's data (an MCP server's `tools/list` at the admin's Test). A new field that the code starts to keep is missing from every snapshot saved before the deploy, and nothing reads it again: MCP Apps showed no app on a real server (2026-12-07). Give a new kept field a re-read path (`refreshAppLinks` in `agent/mcp_apps.go`) or a migration, and check production's stored snapshot, not only a fresh test instance.
- A new write that asks the driver goes through `agent.Approve` (`server/internal/agent/approvals.go`) with a `*agent.Policy` (`approval_policy.go`): its rule key and, when it deletes, sends outside Orbit, touches money or access, or is bulk, a `risky` reason. Without it the driver's `risky_only` mode lets it run unasked. Since 2026-12-15 a risky question offers "Always allow (risky)" too, under its own key (`<key>:risky`), so one operation with harmless and risky calls needs the reason per call, never per operation. Approvals read the driver's "yes" from `chat_messages`, so an agent session must never write a chat message as its driver (`Allows` in `agent/scope.go` refuses it) (2026-12-07).
- Every question an agent asks its driver is a normal approval card in the chat (`agent.Approve` → `approval_required` → the sidecar's `askForApproval`), never a question kept in memory and shown on one screen only: the cloud browser's live-view-only questions (100 s) were never seen on the iPhone, so David could not approve any site (2026-12-22). A card gets push, inbox, every device, and the installed iPhone build already renders it.
- The state of a card in chat (answered, chosen, expired) comes from the server, on the message (blocks or body) with its `message.updated` event, never from local React state only: the other devices kept an approval card open after an Allow on the laptop (2026-12-09). The installed iPhone build reads its cards with fixed code until the next build, so to change what it shows, change the message itself (the approval answer moves the driver's mention, which its buttons need, out of the first place in the body).
- Every documented operation of the OpenAPI contract is callable by agents with full app access (`orbit_api`, `server/internal/agent/api_catalog.go`): a GET runs without a question, any other method asks the driver. A new route that shows or makes a secret, token or credential in clear, posts or clicks as the person, or answers approvals must go on the deny list there; a delete, access, settings, money or sending-out route that the word rules miss goes on the risky list (audit: `.ai/agent-parity.md`, 2026-12-11).
- A new sidecar tool also needs its row in `ToolCatalog` and its routes in `routeNeed` (`server/internal/agent/profiles_core.go`): custom agents' sessions are refused every route that no tool names there (fail closed). `apps/agent/test/profiles.test.ts` fails when the catalog and the sidecar's tools differ (2026-11-11; Go since 2026-12-07).
- Pi code mode passes a nested call's result to the script as text only (images are dropped), and a nested call's `control.terminate` does not end the run: the script and the model go on. A tool that returns images or ends the run (approval question, `ask_teammate`) must stay a direct model call, or the host must end the run itself in `afterTool` (`evals/donna-codemode`, 2026-11-15).
- Go package tests run with the `hooks.*` and `chat.RecordAgentInput` defaults, which allow everything (`AgentMayUse` true, `AgentUnusableSQL` FALSE) and record no agent input. A test of an agent path through chat must set them as `app/mount_s7_agent.go` does (and restore them): a unit test passed while the real server refused the agent's DM with a private agent (2026-12-07).
- A loop that runs every tick on every server (`scheduled.Runner`) must read before it writes: an `UPDATE` that changes no row still takes the SQLite write lock (and a Postgres advisory lock) every 10 seconds. Select the due or stale ids first, as `FailStaleRuns` and `FailStaleWakes` do (2026-12-08).
- Pi marks the result of a call that ends the run to wait (`control: { terminate: true }`: an approval question, `ask_teammate`, a sign-in) as `isError`. Code that reads call results for failures (the run's activity steps) must not count those: the sidecar's wait texts all say "Stop now" (2026-12-09).
- A routine's test run is a dry run enforced by Orbit (`DryAllows` in `server/internal/agent/scope.go`): a dry session reaches only reads and the agent tool routes (`/agent-tools/call`, `/drive`, `/scheduled`). A new agent route that writes on POST must be refused there, or read the session's `dry_run` flag and answer `{"status": "dry_run", "action": …}` like those routes (2026-11-11).

## Chat notifications
- A chat message notifies (push and inbox item, `push/chat.go`) only through `chat.PushChatMessage`, called by the sender with `notify`. A message that an agent later edits into its answer ("Working on it", a routine's or a task run's header) is sent with `notify` false, and the edit with the answer notifies; a send tried again with its nonce returns the first message with `Written.Repeat`, which must not be pushed again. A new path that posts for an agent takes the same rule (2026-12-08).

## Guests (chat-only role)
- `access.Actor` (`server/internal/access`) returns no actor for a guest, so every package that uses it refuses guests; only chat uses `access.ChatActor`. A route with its own membership SQL (`FROM memberships`) must exclude `role = 'guest'` itself. A route outside the OpenAPI contract (agent, apps, internal) needs its own guest test (see `agent/direct_messages_test.go`, `push/inbox_test.go`).

## Settings and internal callers
- Production Orbit trusts `X-Forwarded-For`/`-Proto` from loopback (`ORBIT_TRUSTED_PROXIES`), and refuses loopback requests without `X-Forwarded-Proto: https` (`https_required`). A local relay that passes other code's requests to Orbit (the agent sandbox egress proxy's `orbit.internal`) must remove the caller's forwarding headers and set its own, one request per connection; a raw byte tunnel lets the caller fake its IP and get around per-IP rate limits (2026-11-18). Every local service client of production Orbit (sidecar, sandbox broker, egress proxy) must send `X-Forwarded-Proto: https` itself, or it gets 400; test such parts against a production-mode Orbit, not a development one, run as its own non-root user as in production (a root test copy hid that Orbit, user `orbit`, could not read a root 0600 key file) (2026-11-19).
- The session path reads the session cookie before the bearer. A layer that limits a kind of token (`agent::scope` for `orbit-agent.` tokens) must also refuse that token in a cookie, or the token acts with the person's full rights. And a route that takes the thread (or any scope) from the request body must not trust it for a token that untrusted code holds (a sandbox call's token): bind it to the token's own scope (2026-11-19).
- The origin policy refuses a write without `Origin` unless it carries `Authorization: Bearer` (and no cookie). A server-to-server caller (a sidecar, a script) sends its secret as a bearer token. Handler tests that skip the `httpx` layers do not see this: check such callers against a running server; a route whose credential is in the path (incoming hooks, bot reply URLs) needs its prefix in the origin exemptions of `server/internal/httpx/security.go`. React Native's WebSocket (iOS and Android) always sends an `Origin` made from the socket URL: an app on a second hostname of the server (`orbit-app.`) got 403 on both live sockets while its HTTP calls (no `Origin`) worked, and nothing showed it; a bearer socket with no cookie is now allowed from the `Origin` of its own `Host` (2026-11-16).
- So the iPhone app cannot call the anonymous auth writes (sign-up and recovery requests, invitation preview and accept for a new account): only login and login/two-factor pass without a bearer. Signed in, preview and accept work with the bearer token. A native sign-up or new-account invitation flow needs a server change first (2026-11-17).

## UI gated on a server flag
- Hide a section or tab only when the server's answer says "off". While the flag loads or after its request fails, show it (it loads or says it failed, with Retry): the iPhone Agentic tabs keyed on `data?.enabled === true` and showed only "You" with no message (2026-11-17).

## Cron expressions
- People and models write standard 5-field cron (0 or 7 = Sunday, `1-5` = Monday–Friday). `scheduled/schedule.go` parses exactly that, with weekday names; keep any other cron parser out of the path (the Rust `cron` crate counted Sunday = 1 and wanted a seconds field, 2026-11-11).

## Query plans
- A partial index (`… WHERE reply_count > 0`) is used only when the query repeats its condition: without it the unread-threads query scanned the whole conversation (134 ms → 2 ms at 500,000 messages, 2026-11-10). Check new list queries with `EXPLAIN QUERY PLAN` on a migrated copy of a dev database (both backends) before you ship.
- Check a plan through the server's driver (modernc SQLite 3.54), not the `sqlite3` CLI (3.45): the two plan the same
  query differently. A recursive walk of a tree (`WITH RECURSIVE subtree …`) must read `FROM subtree CROSS JOIN pages
  WHERE pages.parent_id = subtree.id` with an index on the parent column; with a plain JOIN, 3.54 put the table first
  and read it once per row (a trash of a 20,000-row database: 53 s, 2026-12-11). On Postgres, use `NOT EXISTS`, not
  `NOT IN (SELECT … FROM cte)`: a big CTE makes NOT IN a scan per row.

## Several servers on one Postgres database
- Any process-local state (maps, locks, counters, caches, "running" flags, background loops) is per server. If it must hold for every server, keep it in the database (a serialized `ImmediateTransaction`, `Database.TrySingleton`) or send it through `server/internal/live/cluster`. Test such changes with two `App`s on one Postgres database (`live/cluster_test.go`, `push/inbox_test.go` skip without `ORBIT_TEST_POSTGRES_URL`), and prove the test fails without the fix.
- `ImmediateTransaction` takes one advisory lock for the whole Postgres database, so every writer of the cluster waits for it. A hot counter that needs no read-then-write logic uses one atomic statement on the pool instead (`INSERT … ON CONFLICT … DO UPDATE SET n = t.n + 1 RETURNING n`, as `rate_limit_windows` does); keep per-request state of very frequent requests in memory and document that it is per server.

## Write transactions and background services
- Do slow CPU work (Markdown merges, Yjs reconciles of big docs) before `ImmediateTransaction`, and only check and persist inside it: the transaction holds every writer of the database. Markdown doc writes do this under the collab room lock and check the revision and the log again in the transaction (2026-11-05).
- A background loop (job worker, scheduler, attachment reconciliation, integrity job) must treat `db.IsTransientLockError` and S3 errors as "retry on the next round", never return them: a service that ends with an error stops the whole server (`app.go`), SQLite returns "database is locked" after the busy timeout (2026-11-05), and a rotated S3 secret put the server in a restart loop (upstream #69).

## Jean run environments share ports
- `jean.json` gives every worktree the same ports (web 18888, API 18080), and `just dev` uses `--strictPort`. Before you trust a run environment, check who owns the ports (`ss -ltnp | grep -E ':18080|:18888'`, then `readlink /proc/<pid>/cwd`): another worktree's Vite server can answer on 18888 with its own code (2026-10-20).
- The VM's `/usr/bin/just` is 1.21: it refuses the justfile (`Unknown attribute positional-arguments`), so Jean's Run command (`just dev`) dies at once. Run the `dev` recipe's two parts by hand instead: `ORBIT_APP_KEY=<the justfile's public dev key> ORBIT_DEV_API_PORT=18080 scripts/dev-server-watch.sh` and, in `apps/web`, `VITE_API_PROXY=http://127.0.0.1:18080 bun --bun run dev -- --host 127.0.0.1 --port 18888 --strictPort`; a fresh worktree needs `bun install` first (2026-12-18).

## FTS5 integrity false positive
- `PRAGMA integrity_check` can report "malformed inverted index for FTS5 table …" after a row of an FTS5 table is UPDATEd twice
  (or after `'rebuild'`), although queries are right and FTS5's own `INSERT INTO t(t) VALUES('integrity-check')` passes.
  It made the weekly integrity job (which runs at App start in tests) stop the server once `page_search` rows were updated.
  `server/internal/platform/integrity` confirms such findings with FTS5's own check (2026-09-25). Check new virtual
  tables against `integrity_check` with the server's driver (modernc SQLite), not the system `sqlite3`.

## Project visibility
- A resource that the caller may not use must answer exactly as a missing one on every surface: REST maps `tokenapi.ErrNotAvailable` and a not-found task to the same 404, but MCP gave two texts ("Resource is not available" / "Task resource is not available"), so a view id outside the grant told that the view exists (fixed 2026-11-25). Test such checks by comparing the whole answer with that of a random id, on REST and MCP.
- A permission is no proof that its holder sees every project: a custom role can give it to an ordinary member. A route that used to be "owners and admins only" must also filter by the actor's project scope (or answer 404), and a list that only owners and admins read must not name private projects to a role holder. Never compare `memberships.role` in SQL to decide a grantable permission; build the `policy.Actor` (`access.Actor`).
- Projects can be private (#37). Every new query that reads projects, tasks or anything inside them (comments, labels, files, notifications, counts or titles of related tasks) must filter with the actor's project scope (`server/internal/access`: `RequireProject`, `Scope`), never with `workspace_id` alone. Server-side work (integrations, automation) sees every project on purpose.

## API retry load
- A failed `invalidateQueries` call can refetch many active queries. Do not retry it on a short fixed UI timer; use bounded backoff so an API error cannot exhaust the shared rate limit.

## Design fidelity
- **Code must read like shadcn/ui** (user, 2026-09-29): inline Tailwind or a small component with `data-slot`/`cva`. Never add a `const fooClass = '…'`, a class helper function, or an app CSS class; style library DOM with arbitrary variants from our wrapper. Rules: `apps/web/README.md`.
- Write web text sizes and line heights in rem (`text-[0.8125rem]`, `leading-[1.125rem]`; 1rem = 16px), not px: Appearance → Text size changes the root font size, and px sizes do not follow it. Only the phone field size `max-md:text-[16px]` stays px (iOS zooms into smaller fields) (2026-12-02).
- The accent is pink (`--primary`) in both themes; Coolify's purple/yellow accent notes are obsolete since the shadcn migration.
- the chat reference's chat chrome reads clean because of three things: outlined icons at 20px in 32px buttons with 8px gaps (all outline, one reicon family; state uses color, not fill — user, 2026-10-02), a borderless `bg-secondary/40` search field with a 16px right gutter, and neutral member names (white/muted) — role/user colors belong on avatars and message authors only. reicon's default weight is Outline; reicon `Pin` is a map marker, the pushpin is `PinTack`.
- Second sidebars (mail folders, docs tree, tasks projects, chat channels) all use a 48px `PaneHeader` title row (`components/common/Pane.tsx`) and 8px body padding; the app sidebar brand row is also 48px so everything lines up. Never let a list start flush at the top of a pane. Empty states fill the whole pane area (`flex-1`).
- **Coolify v4 is flat-first, not card-first.** The app canvas is one flat surface; columns and second sidebars are separated by 1px borders directly on the canvas. Rounded bordered cards are ONLY for form sections and resource tiles inside content — never wrap whole panes/lists/readers in cards. (Corrected by user on 2026-08-21 after I carded every pane.)
- When the user asks for a "1:1 copy" of a reference UI, port the reference CSS values verbatim (surface ladder, paddings, font sizes, grid columns) into our tokens/utilities instead of approximating. Read `resources/css/app.css` + `utilities.css` + the blade of the exact page first.
- Before restyling to match a reference, restudy the actual screenshot section by section (shell, second nav, content, controls) instead of extrapolating a single pattern to everything.

## Orbit is multi-app
- Features that belong to one app (task views, task presets) nest under that app in the sidebar and headers; never add them as top-level Workspace items next to Tasks/Docs/Mail/Chat (user, 2026-09-25).
- Contextual actions (e.g. "Save view") appear only when they can do something; do not show them on an unchanged page.
- Settings that belong to the person (profile, notifications, sessions, keyboard shortcuts) go in Account settings (`/profile/*`, `AccountLayout`), each as its own page. Workspace Settings (`/settings/*`) has only what belongs to the workspace (user, 2026-10-03).

## Reference discipline
- **When the user names a screen by the reference's name, build that exact screen at the reference's mount point — not a lookalike inside an existing page.** "Server settings" in the chat reference is its own route whose sidebar replaces the channel sidebar, opened from the server dropdown; I first put its tabs into the app-wide Settings page and had to redo it (2026-08-29). Also copy data semantics, not just markup: the member list groups by primary role and names take the highest role's color.
- **Check the reference's component tree, not just its classes.** the chat reference's `ChatArea` renders the member list as `rightPanel` *inside* the chat column under a full-width header (`header` + `flex min-h-0 flex-1` row). I ported the member list as a sibling pane, so the header stopped short of the right edge; the user had to point it out (2026-08-29). When porting a screen, first grep where each panel is mounted (`grep -n "<MemberList\|rightPanel"`) before styling.
- **Always study the assigned reference repo BEFORE building a feature, not after.** Chat was built generically without reading `the chat reference`; the user caught it. The brief maps each feature to a reference (Tasks/Mail→the tasks reference, Docs→the docs reference, Chat→the chat reference) — dispatch an Explore agent on the reference first and implement from its spec.
- Layer/nested two-tone card surfaces are a reference pattern, not Coolify. Coolify cards = one surface + one border.

## Tooling
- To test Orbit's MCP + OAuth end to end with the real Codex CLI and no OpenAI login: use a temporary `CODEX_HOME`, run `codex mcp add <name> --url …/mcp` and `codex mcp login <name>` (it prints the authorize URL; approve in headless Playwright), then call a tool without a model through `codex app-server` (stdio JSON-RPC: `initialize`, `initialized`, `thread/start {"ephemeral": true}`, `mcpServer/tool/call {server, threadId, tool, arguments}`) (2026-11-16).
- `apps/mobile/scripts/generate-icons.ts` does not reproduce the committed `src/ui/icons.gen.ts`: a run adds dozens of icons and drops ones the app uses (`loader`, `square`). To add one icon, add it to the script's list, run it, copy only the new entry into the committed file and restore the rest (2026-12-14).
- iOS `AppState` goes `inactive → active` for many things that are not a return to the app (the CallKit screen, a permission prompt, Control Center). Do work for "the app came back" (socket reconnects, refetches) only after `background`; on every `active` it made request storms that the gateway refused with 429 (2026-12-22).
- The iPhone app can now start in the background on a locked phone (a CallKit call answered on the lock screen). Keychain items are saved "after first unlock" (`apps/mobile/src/storage.ts`); a read that fails there must wait for the unlock (`whenUnlocked`), never count as "signed out" (2026-12-17).
- Copy in the iPhone app is `copyText` (`apps/mobile/src/data/copy.ts`: expo-clipboard plus a "Copied" toast), never `Share.share` or `navigator.clipboard`: a "Copy" that opened the share sheet left the clipboard empty (2026-12-24, Rachel's reports). On iOS a `Text selectable` copies only the whole text; for selection of a part use `SelectableText` (`ui/scaled.tsx`, a read-only field).
- The VM has no Xcode: Swift for a local Expo module (`apps/mobile/modules/*`) gets only a syntax check (`docker run --rm -v "$PWD":/src:ro swift:6.1 swiftc -parse /src/X.swift`, then `docker rmi swift:6.1`); type errors show only in the EAS build. Copy the API forms that Expo's own modules in `node_modules/expo-*/ios` use, and check autolinking with `npx expo-modules-autolinking resolve --platform apple --json` (2026-12-17).
- The build VM's kernel has no `netem`, `tbf` or BPF classifier (`tc qdisc … netem` fails with "unknown"). Shape a test network in a network namespace with nftables (`numgen random` loss, `limit rate over` policing, `drop` for an outage) and a userspace NFQUEUE delay (`/root/ops/huddles/quality/nfdelay`); see `scripts/huddles/network-e2e.ts` (2026-12-18).
- Do not run `bunx expo lint` in `apps/mobile`: mobile has no ESLint setup, and the command installs ESLint, edits `package.json` and `bun.lock` and writes `eslint.config.js`. The mobile checks are `bunx tsc --noEmit -p .`, `bun test src` and the iOS bundle (`bunx expo export --platform ios` when no Metro runs) (2026-10-28).
- Never `git stash` to compare against `main`: other sessions edit this working tree at the same time, so the stash takes their work and `stash pop` fails on their new edits. Undo your change in place (or use `git show HEAD:path`) instead (2026-10-15).
- The user-run Vite dev server (port 8888) can serve a broken module graph after files are renamed (`.tsx`→`.ts`) mid-session — pages render blank with no console errors. Verify against `aubr build` + `aubx vite preview` before debugging app code, and report the dev server needs a restart instead of touching it.
- Probing dev-mode React modules via `import()` from a bare page fails with "@vitejs/plugin-react can't detect preamble" — that's a probe artifact, not an app error.
- Headless Firefox `--screenshot` can paint stale CSS custom-property values (showed light-theme values inside dark theme). Trust a beacon probe of `getComputedStyle` over screenshot colors before "fixing" color bugs.
- Headless Firefox `--screenshot` does not wait for `loading="lazy"` images inside a scroll container (they show alt text). Data-URL images should load eagerly anyway; for real URLs, accept the artifact or test on a bare page.
- Headless Firefox `--screenshot` captures CSS animations at frame 0: anything with an enter animation (modal fade, `slide-in-right` panels) is invisible/off-screen in the PNG. Verify such UI with a static test page that links the built CSS and sets `*{animation:none!important}`; a 50%-black backdrop is also invisible on the near-black canvas, so do not read its absence as "not rendered".
- Browser-default `text-align: center` on `<button>` inherits into child spans — the base reset must set `text-align: left` on buttons.
- Tailwind v4 `outline-none` sets `--tw-outline-style: none`, so a later `focus-visible:outline-1` draws no outline. Add `focus-visible:outline-solid` (the sidebar had invisible keyboard focus for this reason, 2026-11-18). `transition-colors` also animates `outline-color`: read it in a browser after ~300 ms.
- The production CSP is `style-src 'self'` plus the empty-string hash (an empty `<style>` filled with `insertRule` works): a library that adds a `<style>` at runtime (Sonner, Mermaid) works on the Vite dev server and loses its styles in production. Put the rules in `index.css` or a constructed style sheet (`document.adoptedStyleSheets`), and test a production build served with the server's CSP header.
- The web and mobile apps have no Prettier config (no semicolons, single quotes, long lines): never run `bunx prettier --write`, its defaults rewrite whole files. Format by hand like the code around it (2026-11-11).
- Typecheck the web app with `bunx tsc -b` (what `build` runs). `tsc --noEmit -p .` checks nothing: the root `tsconfig.json` only has references, so it passes on broken code.
- A CLI command whose stdout is data for scripts must log to stderr only (see `runDataCommand` in `server/cmd/orbit/devdata.go`). A test that runs the CLI must drop its own `ORBIT_*` variables, or Orbit refuses to start.
- `( setsid nohup cmd & echo $! )` records the wrong PID: `setsid` forks when it is a process-group leader, so killing that PID leaves the server running (a test instance then answered with old data, 2026-11-13). Let the start script write its own PID (`echo $$ > x.pid; exec ./orbit …`) and check the port owner with `ss -ltnp` before you reuse a port.
- Rows written straight into a test instance's database need UUID v7 ids (`server/internal/platform/id` parses only canonical v7; `Bun.randomUUIDv7()`), and a test account also a copied known `password_hash`: with a v4 id the sign-in answers "Email or password is incorrect", a v4 session row gets 401, and every list that reads a v4 row fails (the members list answered 409 and the Tasks page showed "Tasks unavailable", 2026-11-14). `playwright test --grep` matches titles in every spec file: pass the spec file too, or other specs run against the instance.
- A Playwright script that copies one signed-in `storageState` into many new contexts fails after a while with "The server could not verify this session": the server rotates the session cookie. Sign in once per context (2026-11-18).
- `apps/web/test-results/` (Playwright output) is ignored; never commit traces or `error-context.md` from it (an upstream commit once did).
- On the shared VM, `/usr/bin/node` is Node 18 and has no npm: use `/root/.local/node/bin` (Node 24, with npm) for `apps/agent` (`just agent-test` needs it), and put it first on `PATH` for the web build under `orbit-build` (`PATH=/root/.local/node/bin:$PATH orbit-build bun run build`), or Rolldown fails with "does not provide an export named 'styleText'" (2026-11-12).
- If the Agent Browser fails with a `SingletonLock: File exists` profile error, another session holds the profile. Do not delete the lock; drive the dev server with `playwright-core` from `apps/web/node_modules` instead (script in `/tmp`).
- Chat renders emoji (also ⏳ ✅ in agent messages) as their own elements: a Playwright `hasText` that contains an emoji never matches. Match the text around it (2026-11-17).
- If Playwright's pinned headless shell is not installed, set `PLAYWRIGHT_CHROMIUM_EXECUTABLE` to an installed one under `~/.cache/ms-playwright/` (`playwright.config.ts` reads it) instead of downloading browsers.
- Under bun + happy-dom, a failing `toBeNull()` on an element or a failing `waitFor` on a full page can exhaust a 4 GB memory cap with no output. Assert negatives by count and keep rendered page tests focused.
- happy-dom has no layout, so a TanStack Virtual list mounts no rows in tests. Put `data-virtual-scroller` on the scroll element: `src/test/dom.ts` gives it a height (and each `data-index` line 1px). Positions in such tests are line indexes in px.
- An `IntersectionObserver` with the default root (the window) is clipped by every scrolling ancestor first, so its `rootMargin` does nothing inside a scrolling pane. Pass the pane as `root` (`PdfPages.tsx`, 2026-11-02).
- Measure web CPU and memory with `scripts/perf/` (seed, measure, e2e; results and method in `.ai/web-perf.md`) and compare a before and an after run of the same script.
- A local test instance answers in about 1 ms, so races between live events and a running fetch do not show there. To reproduce a client freeze, add latency to the API calls in Playwright (`page.route` with a delay of 300 ms) and watch the renderer's memory (`RssAnon` in `/proc/<pid>/status`), not only the JS heap: an endless refetch loop (2026-12-09) grew the renderer by 150 MB/s with a small JS heap.
- Rolldown's merged `shared` chunks can import each other, and any change to the module graph (even generated API code) can move a module so that it runs before one it needs: the built app then fails at load with "`_ is not a function`" or "reading 'useId'" (Vite dev works). Source moves (eager imports instead of a second `lazy()`) only fixed single cases; since 2026-11-12 `vite.config.ts` sets `output.strictExecutionOrder` (about +3% gzip JS), which keeps source order across such cycles. Do not remove it without a browser check of the built app. `deploy/smoke.sh`, the health checks and Vite-dev e2e do not run the built bundle: before a deploy switch, load the built `dist` in a browser, signed in for the lazy pages (static server with `/api` proxied to a seeded `orbit serve` in `unshare -n`). A cycle reached production this way and was rolled back (2026-11-12). After the switch, `ORBIT_VERIFY_SPA=1 deploy/verify-production.sh` loads the live app (`deploy/verify-spa.ts`).
- A scripted browser check on production must not write: block every API request except `GET` (and known read POSTs such as `tasks/query`) with `context.route('**/api/**', …)`, and scope locators to the element under test (`[role="dialog"] input[type=file]`). The chat bar on every page has its own file input; an unscoped `input[type=file]` uploaded a test file to production as an unsent chat file (2026-11-13).
- A TanStack virtualizer in a child component that scrolls a parent's element must get that element as state (a callback ref), not a `useRef`: child layout effects run before the parent's ref is attached, so `getScrollElement()` returns null and the list never attaches. Several virtualizers can share one scroller with `scrollMargin`; then set `shouldAdjustScrollPositionOnItemSizeChange = () => false`, as one list's scroll correction moves all the others (the task board, 2026-11-09).
- The React Compiler skips any component that calls `useVirtualizer`, so each range change (many a second while scrolling) renders every mounted row again. Render costly rows through a `memo` component: on the board this halved the time per scroll frame; when the component that calls `useVirtualizer` also builds the rows (the task list), compare an explicit `deps` list that holds everything the row and its handlers read (`MemoRow` in `TaskList.tsx`, 36% less scroll work) (2026-11-10).
- Tailwind v4 emits variant rules in its own order, not class order: two `data-[…]:` variants that set the same property (e.g. `top`) at equal specificity can resolve the wrong way. Make such variants mutually exclusive instead of relying on override order.
- The CSP adds only `https` bucket origins (`CspSources::set`), and the server's S3 client trusts only built-in roots: a browser test against a local plain-http S3 (versitygw) needs Playwright's `bypassCSP: true`; R2 and other https buckets need nothing (2026-11-12).
- **Dead-code checks must cover the importers outside every tsconfig project.** `marketing/launch-video/scripts`, `scripts/*.ts` and `evals/` import `apps/web` modules through the `@/` alias, so `tsc -b` and knip in `apps/web` do not see a broken import after a deletion; `git grep` the symbol over the whole repo (and `/root/ops` read-only for scripts) before you delete it (2026-12-16).

## Menus in a clickable row: portal clicks bubble to the row
- React bubbles events through portals by the component tree, so a click on a `DropdownMenuItem` reaches the row's
  `onClick` even though the menu is rendered elsewhere. A row that opens on click (Drive) opened the file under every
  menu action. Stop the click on the `DropdownMenuContent` (`onClick={(e) => e.stopPropagation()}`), not only on the
  trigger (2026-12-18).

## HTML5 drag and drop: never unmount the drag source on dragstart
- Symptom: kanban cards went invisible while dragging and no drop indicator appeared.
- Cause: `dragstart` set state that filtered the dragged card out of the column; the browser cancels a drag when its source element leaves the DOM (no `dragover`/`drop` fire).
- Rule: keep the source mounted (fade it with a data attribute) and render the placeholder among the *other* items; only unmount after `drop`/`dragend`.
- Read the drag's payload in `dragover`/`drop` from a ref set in `dragstart`, not from React state: state set there (or a
  frame later) is not there yet for the first `dragover`, so the target never calls `preventDefault` and no `drop` fires.
  Playwright's `dragTo` moves too fast to start a native drag: use `page.mouse` down, move in steps, up (2026-12-17).

## Never kill processes by name; only kill PIDs you started
- `pkill -f firefox` killed the user's real Firefox during headless screenshot verification.
- Rule: start background helpers with `cmd & echo $!`, keep the PID, and `kill <pid>` that PID only. Never pkill by a generic name (firefox, node, vite).
- For headless Firefox screenshots: the `--screenshot` invocation exits on its own; wrap in `timeout N` instead of killing.

## Package-manager choice
- The current checkout was installed with **aube** (lockfile: `apps/web/aube-lock.yaml`; virtual store at `~/.cache/aube`), so existing automation commonly uses `aube run <script>` / `aube exec <bin>`.
- **Aube is optional.** The project is an ordinary Vite package and can be switched to Bun or pnpm at any time. Use one package manager consistently, generate its lockfile, and remove the obsolete lockfile in the same migration.

## shadcn + Base UI migration (2026-09-19)
- **Render Base UI Popover/menu content only while open.** In our Dropdown wrapper, `{open ? <PopoverContent>…</PopoverContent> : null}`. Closed Base UI popovers still mount their Portal/Positioner and do async work; a list view with hundreds of row-level dropdowns (TaskList: 3 per row × 100+ rows) hangs a render tick if all popover content mounts eagerly. This also matches the old createPortal-on-open behaviour and makes `children(close)` lazy.
- **Base UI popover testing under happy-dom:** `fireEvent.click` OPENS a Base UI trigger (a single click event); `userEvent.click` DOUBLE-toggles it (full pointer sequence → open then close) so the content never appears — use fireEvent to open. For the option/menu item inside, use `userEvent.click(await findByRole(...))` — it waits until the opened popover is actionable (a bare `fireEvent.click` right after opening can no-op because the positioner hasn't settled). Assert open/closed via the trigger's `aria-expanded`, not DOM removal (closed popups linger for an exit animation that never fires in happy-dom). Outside-click dismissal needs `userEvent.click(outside)`, not `fireEvent.pointerDown`.
- **Base UI Popover is modal by default** (inerts the page) — pass `modal={false}` for dropdowns/menus, or the rest of the page becomes inert and content can render oddly.
- **Render the trigger AS the consumer's element** (`<PopoverTrigger render={triggerEl} />`), don't wrap it in a `nativeButton={false}` span — the span adds an extra `role=button` whose accessible name collides with menu items (getByRole ambiguity).
- **Casing collisions:** shadcn primitives are lowercase (`avatar.tsx`); our PascalCase files (`Avatar.tsx`) collide on case-insensitive TS module resolution. Rename our wrapper (e.g. `UserAvatar.tsx`) or the build fails with TS1261.
- **cn is its own package now** (`import { cn } from "cn"`), not `@/lib/utils` internals; `src/lib/utils.ts` just re-exports it. TS6/TS7 deprecate `baseUrl` — use `paths` without it.

## Prefer registry components over hand-maintained wrappers
- After a shadcn migration, converting raw HTML to Tailwind classes is only half the job: also check whether the registry
  already has the component we hand-maintain (`shadcn search @shadcn -l 100`). The user had to point this out for the
  command palette (2026-09-20).
- Concretely replaced: custom `Dropdown` wrapper → `DropdownMenu`/`Popover`, custom `Listbox` → `Select`,
  hand-rolled command palette → `Command`/`CommandDialog`, CSS spinner → `Spinner`, ⌘K spans → `Kbd`,
  icon+input search boxes → `InputGroup`, label+control rows → `Field`.
- Keep custom only where the primitive fights the interaction: 2-D emoji grid, slash menu that must keep the caret in the
  editor, @mention list that must not take focus.

## shadcn layout primitives carry `w-full` — override it when replacing content-sized markup
- The tasks top-bar search stretched across the header after the `InputGroup` migration: `InputGroup`'s base class list contains
  `w-full`, while the old `<label>` wrapper had no width and sized to `min-w-[180px]` (2026-09-20, user reported).
- `Input`, `Textarea` and `SelectTrigger` carry `w-full` too. When porting a flex-row control, diff the old wrapper's width
  classes against the primitive's base and add an explicit `w-auto`/`w-56`/`flex-1` override; `cn()` then drops `w-full`.
- Guard it with a source-level assertion in the layout tests, since the failure is invisible to tsc and jsdom-style tests.

## Verifying layout without a dev server
- Chromium for Playwright is installed at `~/.cache/ms-playwright/chromium_headless_shell-1234/...`, but `playwright-core`
  expects a newer revision, so pass `executablePath` explicitly to `chromium.launch()`.
- Working recipe: `vite build`, then `page.setContent()` with `<style>` = `dist/assets/*.css` and a small markup reproduction,
  then `getBoundingClientRect()` on before/after variants.
- **Build the class string with the real `cn()`** (import it from node_modules). Hand-concatenating base + override classes
  lets both survive, and the stylesheet order decides the winner, so the probe silently disagrees with the app.

## Production CSP blocks injected `<style>` tags
- Production CSP is `style-src 'self'` (`server/internal/httpx/security.go`). Libraries that inject a `<style>` tag at runtime (Tiptap/BlockNote `injectCSS`, sonner toasts) break silently in production but work in dev (Vite serves no CSP). Sonner: import `sonner/dist/styles.css` in `components/ui/sonner.tsx`. Verify against the server-served build (`just build` embeds `apps/web/dist` with `-tags webdist`, then run that binary) and count `[data-…]` rules in `document.styleSheets`. Turn the injection off (`_tiptapOptions: { injectCSS: false }`) and copy the CSS into our stylesheet. `img-src` is `'self' data: blob: https:` since 2026-09-25: external https images (image blocks, cover URLs) load, plain http ones do not. Since 2026-12-02 the clients load outside images through Orbit's image proxy (`proxiedImageUrl` from `@orbit/editor/outsideUrl`, `GET /api/v1/image`), so the image host does not see the reader: route every new outside `<img>` through it.
- A `srcdoc` iframe inherits the app's CSP, so `<style>` and `style=""` inside it are blocked in production too: link a stylesheet from `apps/web/public/` (`style-src 'self'`), and add a `<meta http-equiv="Content-Security-Policy">` to tighten it further (the support email frame, 2026-11-18). Untrusted HTML that must run its own scripts (MCP Apps) cannot use `srcdoc` or a `blob:` URL (both inherit Orbit's CSP): serve it from a route with its own CSP that ends in `sandbox allow-scripts`, frame it with `sandbox="allow-scripts"` (opaque origin), and trust a `postMessage` only by `event.source`, never by `origin` (it is `"null"`) (2026-12-07).

## Bun + happy-dom: never let `expect(domNode)` fail inside `waitFor`
- A failing `expect(node).toBeNull()` makes Bun format the whole happy-dom node (it links to the window) for the error. It costs ~40 ms alone and ~750 ms late in the full run, and `waitFor` repeats it on every poll, so tests time out only in the full suite (SessionsPage, 2026-09-25).
- Use `waitForAbsence(() => view.queryBy…)` from `src/test/waitForAbsence.ts`, or throw a plain `Error` in the callback.

## Parallel agents: format only your own files
- A tree-wide formatter (`cargo fmt --all` once rewrote another agent's in-progress files, 2026-09-25) touches files you
  do not own. While someone else works in the tree, run `gofmt -l server` to check and `gofmt -w <file>` on your own
  files only; the web and mobile apps have no formatter (below).

## Base UI Input in tests and dark-mode checkbox states
- `fireEvent.change` and `userEvent.clear` do not reach a *controlled* Base UI `Input` / `InputGroupInput` under happy-dom
  (the DOM value changes, React state does not). Use `userEvent.type(input, text)` and clear with backspaces
  (`'{Backspace}'.repeat(value.length)`) (Notion import pane, 2026-09-25).
- shadcn checkbox fills need a `dark:` twin (`dark:data-checked:bg-primary`) to beat `dark:bg-input/30`; a new state such as
  `data-indeterminate` needs `dark:data-indeterminate:bg-primary` too, or it renders as an outline in dark mode only.
- A Base UI `Checkbox` inside a `<label>` gets `aria-labelledby` to that label, which wins over its `aria-label`. Put extra screen
  reader words in the label as an `sr-only` span (agent editor section checkboxes, 2026-12-02).

## Realtime refresh pauses while a draft is focused
- `useWorkspaceEvents` skips query invalidation while an input/textarea/contenteditable is focused (protects form drafts).
  Surfaces that are focused almost all the time must merge remote updates themselves and opt out with
  `data-realtime-safe` (Docs `DocEditor`), or they never refresh while someone types — the other user's title change
  never arrived and the next save hit a 409 (2026-09-25). Portalled dialogs/popovers stay outside the marker.

## Print CSS: cascade layers and BlockNote's `.dark`
- Unlayered `!important` loses to layered `!important` (important order reverses layer priority). Tailwind `…!` utilities
  and the base `max-md:text-[16px]!` input rule beat any plain `@media print { … !important }` override; the page title
  printed at 16px because A4 print width is under `md`. Put such overrides in `@layer base` with a more specific
  selector (docs export, 2026-09-25).
- BlockNote puts the scheme class (`dark`) on its own containers, so `.dark { --foreground … }` re-applies there: a
  light-theme override on `<html>` alone left white editor text on white paper. Override `html.x, html.x .dark`.

## Opening detail views without flicker
- Do not show a "Loading…" boundary between a list and a detail view, and do not let detail sections arrive one by one (a late query that toggles read-only/editable remounts the fields). Put the detail queries in shared `queryOptions` factories, prefetch them all on open and navigate when they resolve (short cap, e.g. 300ms); on a direct URL load render a blank canvas until every detail query settles (`features/tasks/api/tasks.ts` `prefetchTaskDetail`, 2026-09-26).

## Brand mark
- The logo is the pink pixel "W" (Wellrox fork; upstream has an "O") in `apps/web/public/logo.svg` (11x11 grid, pink `#f2458f`, shadow `#742f4d` 1 unit down-right). `scripts/logo-icons.sh` makes the favicons, the PNG app icons and the desktop `orbit-64.png`/`orbit.ico` from it; the loader in `OrbitUnavailable.tsx` and the first-load loader in `index.html`, the launch-video `OrbitMark` and mobile `icons.gen.ts` (`bun scripts/generate-icons.ts`) copy it too. Change them together. The UI `--primary`/`--sidebar-primary` tokens (both themes) use the same pink, `oklch(0.659 0.216 358.989)`, with white foreground. Show it at multiples of 11px (22, 44…) so pixels stay crisp.

## Permissions
- Every authorization rule lives in `server/internal/policy`: `policy.Can(role, permission)` for role rules, methods on `Actor` (`Can`, `CanIn`, `CanManageProject`, …) for rules that depend on a record. Packages get the `Actor` from `server/internal/access` inside their own transaction; they never compare role names or write their own role SQL.
- The web app holds no rules. Workspace abilities come from `workspace.permissions` (`useCan`), installation admin from `useIsInstallationAdmin`, and per-record abilities from `can_*` flags on the record (`can_edit`, `can_delete`, `can_purge`, ...). A new gated action is a new `Permission` or `Actor` method, a flag on the record if the UI needs it, then `just api`.
- Build workspace fixtures in web tests and e2e mocks with `testWorkspace(role)` (`src/test/workspace.ts`); its role table is generated from the server (`packages/api/src/generated/rolePermissions.ts`). Hand-written literals passed to `setQueryData` or `Response.json` are untyped, so a new required field breaks them only at run time.
- Sessions (cookie or `Authorization: Bearer`) are read only through the `session.Authenticator` (`server/internal/session`), never by a handler's own cookie or header parsing.

## One editor schema for every client of a Y.Doc
- A page's Y.Doc is shared by the web, the mobile editor and the server's converter. An editor with any other schema
  (a missing block, a different prop default, no comment mark) silently drops or rewrites nodes for everyone. Build
  every editor from `createEditorSchemas` in `packages/editor` and pass only views; `packages/editor/src/schema.test.ts`
  checks the result against `server/internal/collab/doc/blocknote-schema.json`. Never PATCH `content` of a page from a client
  that is not the collaborative editor: it replaces the live document (the old mobile "Add text" did, 2026-10-24).
- Server code that reads marks from a page's Y.Doc must match y-prosemirror's keys: a mark that may overlap others of
  its type (BlockNote's `comment`) is stored as `comment--<hash of its attrs>`, not `comment` (`doc.AnchorOf`). A test
  fixture that writes the plain key passes while real documents never match (2026-12-23).
- Expo DOM components render in a web view whose `#root` is a flex row: give the component's root `flex: 1`, or it is
  only as wide as its content. The Expo web target renders the component inline, so the preview does not show this;
  check the exported bundle (`expo export --platform ios`, `www.bundle/*.html`) with a fake `window.ReactNativeWebView`.
- A DOM component whose code uses dynamic `import()` (Pierre Diffs, Shiki) breaks `expo export` with bundle splitting:
  "Asset not found: _expo/static/js/web/__common-….js". `apps/mobile/metro.config.js` sets `EXPO_NO_BUNDLE_SPLITTING`
  so every Expo command makes one bundle for each DOM component; keep it. A stale shared Metro cache gives a different
  error (the DOM entry points at another checkout's path): use a private `TMPDIR` (see above), not `--clear`.

## exe.dev gateway in front of production
- The exe.dev proxy answers a request with no token with `307` to `/__exe.dev/login`, and a bad or expired token with `401 text/plain` + `WWW-Authenticate: Bearer, Basic` (Orbit's 401 is problem+json). It also reads a plain `Authorization: Bearer` as its own token, so a native client or script that sends only Orbit's bearer session gets the proxy's 401. Send the exe.dev token in `X-Exedev-Authorization` (2026-11-08, `apps/desktop/README.md`).

## Desktop app (apps/desktop)
- The desktop app is the web UI in a system web view (WebView2 / WKWebView / WebKitGTK). Its bridge (`apps/desktop/crates/orbit-desktop/assets/bridge.js`) replaces `Notification`, `ServiceWorkerRegistration.showNotification` and `navigator.setAppBadge`, and dispatches the worker's `orbit:navigate` message on a notification click. When you change how the web app notifies, badges or follows a notification click (`features/realtime/notify.ts`, `push.ts`, `lib/favicon.ts`), keep those calls or update the bridge (2026-11-09).
- Windows clippy of `orbit-desktop` on the VM (no CMake, no mingw g++): `DOCS_RS=1` makes `whisper-rs-sys` skip the C++ build, and its bindings must come from bindgen for the Windows target (the bundled Linux ones fail with "attempt to compute `12_usize - 16_usize`"): put libclang from `pip install libclang` (temp venv) in `LIBCLANG_PATH`, with `BINDGEN_EXTRA_CLANG_ARGS_x86_64_pc_windows_gnu="-I/usr/lib/gcc/x86_64-w64-mingw32/13-win32/include -I/usr/x86_64-w64-mingw32/include"`, then `orbit-build cargo clippy -p orbit-desktop --target x86_64-pc-windows-gnu --all-targets -- -D warnings` (2026-11-17).

## New ORBIT_* settings and systemd drop-ins
- Orbit refuses to start on an unknown `ORBIT_*` variable. A new one needs its name (or prefix) in
  `platform/config` (`ignoredEnvPrefixes` for a package-read setting) and a line in `fork_test.go`. An older binary
  refuses it too: add the env drop-in only after the deploy, and remove it before a rollback (2026-12-20).
- `IPAddressDeny=` in a unit is a cgroup filter: it applies to every process below the unit's cgroup, also inside their
  own network namespaces (bwrap sandboxes) (2026-12-20).
