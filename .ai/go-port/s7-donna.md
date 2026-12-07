# S7 Donna — notes (branch `go-port-s7-donna`)

Area brief: `.ai/go-port.md` "#### S7 Donna". Rust sources: `apps/server/src/agent/*` (not `external*`, `presence`),
`agent_scope.rs`, `database_routes/agent.rs`, `scheduled/*`.

## Done (session 1, 2026-12-06)

| Part | Go | Rust source | Tests |
|---|---|---|---|
| 4 database agent routes (`/schema`, `/query`, `/agent-rows`, `/agent-rows/{row_id}`) | `databases/routes_agent.go` (owned package); `openapi_pending_s7_donna.txt` empty | `database_routes/agent.rs` | `databases` package green SQLite + Postgres |
| Config `ORBIT_AGENT_URL` + `ORBIT_AGENT_SECRET(_FILE)` (≥ 32 chars) | `agent/agent.go` `ConfigFromEnv` | `agent/mod.rs` | — |
| Bot user (ensure, join workspaces + public channels; startup step when configured) | `agent/bot.go` | `bot.rs` | flow test |
| Sidecar secret check (constant time) | `agent/agent.go` `sidecarOnly` | `routes.rs` | flow test |
| Internal API: `GET inputs` (long poll ≤ 25 s, 250 ms steps; refusals answered by Orbit), `POST inputs/{id}/ack`, `PUT threads/{key}`, `POST messages`, `PATCH messages/{id}` (card), `POST sessions`, `PUT task-runs/{id}/comment`, `POST task-runs/{id}/stopped`, `GET workspaces/{id}/people`, credentials GET/PUT/DELETE/`invalid`, `POST sandbox/stops/{id}/done` | `agent/routes.go`, `inputs.go`, `sessions.go`, `credentials.go`, `task_runs.go`, `sandbox_stops.go` | `routes.rs`, `inputs.rs`, `sessions.rs`, `credentials.rs`, `task_runs.rs` | `flow_test.go` (both DBs) |
| Person routes `GET /api/v1/agent`, `POST /api/v1/agent/chatgpt/login`, `DELETE /api/v1/agent/chatgpt` | `agent/routes.go` | `routes.rs` | flow test (status) |
| Settings `GET/PUT /api/v1/admin/agent/model`, `GET/PUT /api/v1/workspaces/{id}/agent` (+ audit rows) | `agent/settings.go` | `settings.rs` | flow test (team), rule tests |
| Scope layer of `orbit-agent.` sessions (cookie refusal, workspace rules, custom agent tools, dry run, sandbox call thread) | `agent/scope.go`, mounted with `Mount.Wrap`; request values in leaf package `agent/agentctx` | `scope.rs`, `profiles.rs` route_need | `rules_test.go` (all Rust cases) + flow test |
| Input queue `record` (the chat send hook), pending inputs JSON (same fields/order as Rust), thread update | `agent/inputs.go` `RecordInput` → `chat.RecordAgentInput` | `inputs.rs` | flow test |
| Task runs: queue on assign/comment, cancel on unassign/delete/project trash, start on poll, header DM post, comment write | `agent/task_runs.go`; hooks `hooks.AgentTask*` | `task_runs.rs` | needs S4 calls to run end to end |
| Agent card: `ui` block checks (`check_ui`), edit with card, clicks (`QueueAgentAction`) and sent list (`SentAgentActions`) | `chat/fork_s7_agent.go`, `chat/fork_s7_cards.go` | `repositories/chat/ui.rs`, `interactions.rs` | flow test |
| Job `agent.sign_in_notices` (handler + mail template) | `agent/notices.go`, `mailer/fork_s7_agent.go`, `app/mount_s7_agent.go` | `mcp_oauth.rs` send_notices, `mail.rs` | — |
| Agent memory: `/agent-memory/{team|private}` list, note, wake, summaries (save, zoom, forget), memory delete; wake-view tree (`cover`, `due`, claims); `drop_private` hook | `agent/memory.go`, `agent/memory_routes.go`; `hooks.AgentDropPrivateMemory` | `memory.rs`, `memory_routes.rs` | `memory_test.go` (all Rust cases) + flow test (both DBs) |
| Agent file upload `POST /api/internal/agent/files` | `agent/routes.go` + `chat.AgentChat.UploadAgentFile` | `routes.rs` upload_file | — |
| Profile rules used everywhere: tool catalog (66), `route_need`, `may_use`, `usable_agents`, `allowed_in`, `unusable_agent_sql` | `agent/profiles_core.go`; hooks `AgentMayUse`, `AgentUnusableSQL` | `profiles.rs` (first half) | rule tests |

## Checks run (2026-12-06)

- `go test ./server/internal/agent/` (rules, memory tree, tool catalog = Rust `TOOL_CATALOG`, HTTP flow) green on
  SQLite and Postgres; `databases` green on both; `app` (openapi + wiring) green; `go build ./server/...`, `go vet`
  of the touched packages and `gofmt -l server` clean.
- Live A/B smoke, fresh DBs, development, `ORBIT_AGENT_URL` set, no sidecar, no model: Go (`:4785`) and Rust
  b1933fe (`/tmp/s8/rust-orbit`, `:4787`) give the same answers for `GET /api/internal/agent/inputs?wait=0` (bot
  made at startup; same fields and values, Rust sorts keys), a wrong secret (401, same problem), `GET /api/v1/agent`
  without a session (401) and an unknown `orbit-agent.` token (401 "The agent session is not valid.").
- Not run yet: a recorded sidecar scenario (`diffh record`): it needs S4's `RecordAgentInput` call, else no person
  message reaches the queue. `apps/agent` tests use a fake Orbit in Node, so they do not exercise Go; at the cutover
  `apps/agent/test/profiles.test.ts` must read `server/internal/agent/profiles_core.go` instead of `profiles.rs`.

## Needs from other areas

### S4 (chat, tasks, workspaces) — exact call sites
1. `chat/messages.go` `SendMessage`: after `insertMessage` + files, in the same tx:
   `if err := RecordAgentInput(ctx, tx, AgentInput{WorkspaceID: workspaceID, ConversationID: conversationID,
   IsDm: a.conversation.Kind == KindDm, Message: message, PageContext: <cleaned page context JSON or nil>,
   TypedByPerson: input.TypedByPerson}); err != nil { return nil, err }`. `SendInput` needs the fork fields
   `PageContext` (Rust `PageContext::cleaned`, title ≤ 200 chars, control chars → spaces) and `TypedByPerson`
   (= the request has no agent token: `!agentctx.IsAgentToken(c.R.Header)` in `routes_messages.go`). Without this
   call no person's message reaches the agent (the sidecar sees no inputs).
2. `chat/routes_interactions.go` `clickAction`: before the integration path,
   `queued, err := h.store.QueueAgentAction(ctx, ws, actor, messageID, body.BlockID, body.ActionID, body.Values)`
   (body gets `values` map, optional); `queued` → `{"ok": true}`. Register
   `GET …/chat/messages/{message_id}/actions` → `store.SentAgentActions` (line in `openapi_pending_s4_shared.txt`).
3. `tasks`: in the assignee-change tx `hooks.AgentTaskAssigned(ctx, tx, ws, task, actor, added, removed,
   automated, now)` (Rust `repositories/tasks.rs:2293`, `:4422`); in the comment tx `hooks.AgentTaskCommented`
   (`:3742`); task delete `hooks.AgentTaskDeleted` (`:3190`); project to trash `hooks.AgentProjectDeleted` (`:1161`);
   assigning an agent the person may not use answers like an unknown user: `hooks.AgentMayUse` (`:4990`).
   `automated` = agent session (`agentctx.Of(ctx) != nil`) or service-account token.
4. `chat/conversations.go` open DM: refuse an agent the actor may not use (`hooks.AgentMayUse`, Rust
   `conversations.rs:500`); `chat/safety.go` and `workspaces` member lists: `hooks.AgentUnusableSQL("m.user_id",
   actor)` (Rust `safety.rs:386`, `workspaces.rs:1040`); member removal: `hooks.AgentDropPrivateMemory` (memory
   port, `workspaces.rs:2024`).
5. Chat file download by an agent session: only images (`chat_routes/files.rs` uses `SessionAgent`): read
   `agentctx.Of(ctx)`.

### S2 (platform)
1. `httpx/limits.go` `requestTimeout`: no timeout for paths ending `/agent-tools/call`, `/agent-integrations/*/test`
   and `/agent-skills/install` (Rust `crates/platform/src/http/limits.rs:77-81`).
2. `app/production.go` `schedules`: add `{"agent.sign_in_notices", 6 * time.Hour}` (Rust `app.rs:1257`; the handler
   is registered in `mount_s7_agent.go`; production already has the schedule row).

### S8
- `/api/internal/agent/health` (Rust `presence.rs`) is S8's; the sidecar calls it every poll round.
- `external::dms_allowed` is read in `agent/profiles_core.go` `externalDmsAllowed` (column `allow_dms`); unify with
  `agent/external` later. `RefuseMention` is exported for the external agents' own poll.

## Left (in order)

1. Profiles routes (`GET/POST /agents`, `PATCH /agents/default`, `PUT/DELETE /agents/default/avatar`,
   `PATCH/DELETE /agents/{id}`, `PUT/DELETE /agents/{id}/avatar`; needs S8's external agent view for `kind=external`
  ) — details: (`/agents` list/create/update/delete, default agent card, avatars, channels, access lists,
   integrations per agent) — `profiles.rs` second half.
2. Integrations + MCP OAuth + outbound + oauth token cache + GraphQL + Shopify + jobs + trash + drive tools
   (`integrations.rs`, `mcp_oauth.rs`, `outbound.rs`, `oauth.rs`, `graphql.rs`, `shopify.rs`, `jobs.rs`, `trash.rs`,
   `drive.rs`).
3. Skills + skill packages (`skills.rs`, `skill_package.rs`).
4. Sandbox (broker tickets, egress check/done, usage, egress requests and rules, typed yes `typedAnswer`), egress
   proxy CLI (`egress_proxy.rs`), budget notices, sweep.
5. Routines and scheduled messages (`scheduled/*`): routes, store, runner service, scripts, runs, `finish_run`.
6. Harness: record sidecar traffic against Rust (mock model), replay Rust vs Rust, then Rust vs Go; `apps/agent`
   tests against Go.

## Round 2 (S7b, branch `go-port-s7b-donna`, from 2026-12-06)

### Part 1: profiles (done)

| Part | Go | Rust source | Tests |
|---|---|---|---|
| Agent cards: `GET/POST /agents`, `PATCH /agents/default`, `PUT/DELETE /agents/default/avatar`, `PATCH/DELETE /agents/{id}`, `PUT/DELETE /agents/{id}/avatar` | `agent/profiles.go` | `profiles.rs` (second half) | `profiles_test.go` (both DBs) |
| @handle of agent bot users (email, sync on rename, start-up backfill) | `agent/handle.go`, startup step in `app/mount_s7_agent.go` | `handle.rs` | slug test |
| Sandbox switch-off (tool removed, agent deleted) | `agent/sandbox_stops.go` `SwitchOffSandbox` | `sandbox.rs` `switch_off` | profiles test |
| Avatars of bot users | new `identity/fork_s7b_avatar.go` (`SetUserAvatar`, `RemoveUserAvatar`: same blob + audit rows) | identity `set_avatar_audited` | — |
| Private-memory drop: one copy | S4's inline `DELETE` in `workspaces/fork.go forkRemoveMemberInTx` stays; `hooks.AgentDropPrivateMemory` and `agent.DropPrivateMemory` removed | `memory::drop_private` | — |
| `chat.PushChatMessage` | agent writers already push (`AgentChat.Send/EditAgentMessage` `notify`); sandbox and routine writers push when ported | — | — |

### Agreed with S8b (by note)
- `agent/external` may import `agent` (agent never imports external). Exported for the card routes:
  `agent.HandleEmail`, `SyncHandle`, `SetChannels`, `SetAccess`, `NameTaken`, `LoadLive`, `IsExternal`,
  `RevokeExternal`, `SaveFailure` (Rust `save_failure`), `CheckedName`, `CheckedInstructions`, `CheckedTools`,
  `IntegrationAccessOf`, `SwitchOffSandbox`.
- `agent.ExternalCardView` (hook, `inProgress` in the wiring test): S8b sets it to Rust `external::view` (`ExternalCard`
  JSON shape; the list clears tokens/connections/deliveries/push fields for non-managers). Until then no card shows
  `external`.
- `external.Hooks`: `app/fork_s7b_external_hooks.go` `externalAgentHooks()`; **S8b/merge adds one line in
  `app/mount_mcp.go`: `agents.Hooks = externalAgentHooks()`** (hooks read the agent service at call time).

### Part 2: integrations, jobs, trash, Drive, Shopify, skills (done)

| Part | Go | Rust source | Tests |
|---|---|---|---|
| Outbound client: URL checks (`CheckURL`, `JoinAPIURL`), guarded dialer (every resolved address public, test hosts excepted), no proxy/redirects, size + time limits, HTTP API, token requests, multipart upload, MCP Streamable HTTP (JSON + SSE, sessions) | `agent/outbound.go` | `outbound.rs` | `integrations_test.go` (Rust cases) |
| OAuth client-credentials token cache, MCP sign-in refresh locks | `agent/oauth.go` | `oauth.rs` | — |
| GraphQL read check / mutation fields (own executable-document parser with Apollo's limits: 128 depth, 32,768 tokens) | `agent/graphql.go` | `graphql.rs` (apollo-parser) | all Rust cases |
| MCP server sign-in: discovery (RFC 9728/8414/OIDC), DCR, PKCE, state, code exchange, refresh, reconnect marking | `agent/mcp_oauth.go` | `mcp_oauth.rs` | Rust helper cases |
| Integrations admin routes (list/create/update/delete/test/connect/callback/disconnect) and agent routes (`agent-tools`, `agent-tools/call`) | `agent/integrations.go` | `integrations.rs` | unit cases |
| Approvals (`approve`, yes/stop words, canonical JSON = serde's, hash) | `agent/approvals.go` | `integrations.rs` | unit cases |
| Jobs (plan/start/finish, `ApproveInJob`) | `agent/jobs.go` | `jobs.rs` | unit cases |
| Trash tool `agent-tools/trash` | `agent/trash.go` | `trash.rs` | — |
| Drive tools `agent-tools/drive` (S5's `drive.RunTool` + trash/share approvals + media sandbox tools) | `agent/drive_tools.go`, new `drive/fork_s7b_agent.go` (`FailureText`, `IsRefusal`, `NewShareToken`) | `drive.rs` | — (`drive_read` comes with S5b's `RunTool`) |
| Shopify image `agent-tools/shopify-image` | `agent/shopify.go` | `shopify.rs` | Rust cases |
| Skills routes + agent skill routes; packages (.zip, GitHub, skills.sh) | `agent/skills.go`, `agent/skill_package.go` | `skills.rs`, `skill_package.rs` | `skills_test.go` (Rust cases) |

### Part 3: sandbox and routines (done; egress-proxy CLI open)

| Part | Go | Rust source |
|---|---|---|
| Sandbox keys (HMAC seal/sign as the Python broker expects), call tickets, call end, sweep, budget notices (DMs), egress check/done, run usage | `agent/sandbox.go` | `sandbox.rs` first half |
| Egress cards: answer, typed yes (`typedAnswer` now real), conversation cards, sandbox settings page, rules (PSL: `x/net/publicsuffix`) | `agent/egress.go` | `sandbox.rs` second half |
| Schedule math (zone-aware 5-field cron, DST rules, `ParseTime`) | new package `scheduled/schedule.go` | `scheduled/schedule.rs` | `schedule_test.go` (Rust cases) |

Known differences (on purpose or small):
- Bodies that Rust reads with axum's `Json` (not `ApiJson`) answer axum's plain-text rejections (`axum_json.go`): same
  status (415/400/422), the text after the prefix is Go's, not serde's.
- `GET …/agents/egress-requests` without `conversation_id`: Go a problem 400, Rust axum's plain-text 400.
- Outbound network error texts (`the service could not be reached: …`) name Go's error, not reqwest's.
| Routines, reminders, scheduled messages, scripts, runs (store with every check, previews for approvals) | new package `scheduled/store.go`, `scripts.go`, `runs.go` | `scheduled/store.rs`, `scripts.rs`, `runs.rs` | `flow_test.go` (both DBs) |
| Runner (claim with CAS, skipped runs without ChatGPT, header post + agent input, reminders, stale runs, sandbox sweep) as the service "routines and scheduled messages"; test runs | `scheduled/runner.go`, `app/mount_s7b_scheduled.go` | `scheduled/runner.rs` | flow test |
| Routes: routines, scheduled messages, scripts, runs, test, `agent-tools/scheduled` (all 9 tools), `PUT /api/internal/agent/routine-runs/{id}`; `agent.ApprovedScriptRun` wired | `scheduled/routes.go` | `scheduled/routes.rs` | A/B scenario |

### Checks (2026-12-07)

- `go build ./server/...`, `gofmt -l server` empty, `go vet` of `agent/...`, `scheduled`, `app`, `drive`, `identity` clean.
- Tests green on SQLite and Postgres: `agent`, `scheduled`, `drive`, `identity`, `workspaces`; `app` (openapi +
  wiring) green.
- A/B scenario `server/tools/diffharness/scenarios/fork-s7b-agent-routes.json` (59 steps: bot poll, agent cards,
  default card, integrations admin, agent tools refusal, skills, routines, runs, reminders, scripts, sandbox pages
  off, routine run report, usage, sandbox call refusal, deletes; config `fork-s7b-config.json` = S4's without CSP,
  because a Go build without the web app has no script hash). Base: a fresh DB seeded by `orbit:b1933fe`
  (`rust-orbit seed`, development) plus two sessions with known tokens (owner, member); env
  `ORBIT_ENV=development ORBIT_AGENT_URL=http://127.0.0.1:4789` (nothing listens: sidecar offline)
  `ORBIT_AGENT_SECRET=<32+ chars>` `ORBIT_APP_KEY`, `--env-port 0`, vars `ws`, `tok_owner`, `tok_member`, `secret`.
  **Rust vs Rust: 59 compared, 0 differ. Rust vs Go: 59 compared, 0 differ**; DB: only `jobs`/`job_attempts` of
  `file.preview.backfill` (Rust queues it at start-up: S5b previews).

### Left for the next S7b session (in this order)

1. **Egress proxy CLI** `orbit egress-proxy` (Rust `agent/egress_proxy.rs`, 1,010 lines: call files, Basic proxy
   auth, CONNECT only, Orbit's `egress/check` + `done`, public-address dial, SNI check, byte limits, the
   `orbit.internal` forwarding with the call token; `forkCommands["egress-proxy"]` in a new `cmd/orbit/fork_s7_*.go`).
   Orbit's side (`egress/check`, `egress/done`) is ported.
2. **Recorded sidecar scenario** (`diffh record` with `apps/agent` and `AGENT_MOCK=1`): the recorder drops
   `Authorization`, and the sidecar's internal API needs the shared secret on every call: add a header var to the
   recorder (or record with `--target` and add `"header": {"authorization": "Bearer ${secret}"}` to the internal
   steps), then replay Rust vs Rust and Rust vs Go. Needs `bun install` + Node 24 in the worktree (disk: about 1 GB).
3. **`apps/agent` tests** (`npm test`, Node 24): they use a fake Orbit in Node, so they do not touch Go; run them once
   at the cutover check. `apps/agent/test/profiles.test.ts` reads `profiles.rs`: point it at
   `server/internal/agent/profiles_core.go` at the cutover.
4. Live end-to-end checks that need outside servers (integration test/call against a local MCP or HTTP stand-in with
   `ORBIT_AGENT_INTEGRATION_TEST_HOSTS`, MCP sign-in, Shopify image, skills install from a local GitHub stand-in,
   sandbox tickets with a broker key). The code paths have unit tests only.

### Needs from other areas

- **S8b**: `app/mount_mcp.go`: `agents.Hooks = externalAgentHooks()` (one line; the hooks are in
  `app/fork_s7b_external_hooks.go`). Set `agent.ExternalCardView` (Rust `external::view`; `inProgress` in the
  wiring test until then). The card REST routes can use `agent.HandleEmail`, `SyncHandle`, `SetChannels`,
  `SetAccess`, `NameTaken`, `LoadLive`, `IsExternal`, `RevokeExternal`, `SaveFailure`, `CheckedName`.
- **S5b**: `drive.RunTool("drive_read", …)` serves the agent's `drive_read` too (no change in `agent`).
- **S2**: `httpx` request timeout: none for `/agent-tools/call`, `/agent-integrations/*/test`, `/agent-skills/install`
  (round 1 note, still open: check it on the merged head). `/agent-skills/upload` needs a 4 MiB + 64 KiB body limit
  (Rust `DefaultBodyLimit`).

## Round 3 (S7c, branch `go-port-s7c-donna`, from S7b head 1bb2879c0, 2026-12-07)

### Done

| Part | Where | Notes |
|---|---|---|
| Recorder keeps `Authorization` | `server/tools/diffharness` (`record.go`, `main.go`, `side.go`, `scenario.go`, README) | `record --secret name=value` (repeatable) saves that value as `${name}` in request headers; replay needs `--var name=…`. Steps of a bearer client without cookies get `"no_cookies": true` and replay sends them without the side's cookie jar (one jar per side: the sidecar's calls otherwise carried the person's cookie, and Orbit reads the cookie before the bearer; two cookie sign-ins also overwrite each other). |
| Recorded sidecar scenario | `scenarios/fork-s7c-sidecar.json` (203 steps), driver `fork-s7c-sidecar-drive.py`, config `fork-s7c-config.json` (S7b's + `chat_search_data`, FTS5 segments, as d10; + `agent_integrations.oauth_sealed_client`) | Recorded through the proxy with `apps/agent` (`AGENT_MOCK=1`, Node 24, `npm ci`) against `orbit:b1933fe`: DM (create task), team + private memory (remember, recall), a skill on the default card, a mention in a channel by the member, a card (button click + form send), a task assigned to the agent (task run, task comment), a routine test run (run report). People sign in as native clients (bearer). A real routine tick cannot replay (a routine runs at most every 15 min; replay starts on another day). |
| `orbit egress-proxy` | `cmd/orbit/fork_s7_egress_proxy.go`, `agent/egress/proxy.go` (+ tests) | Rust `cli.rs` + `agent/egress_proxy.rs`. Needs no database, so it does not use `forkCommands` (they open one): the file adds the command to clap's list (`--help`, usage errors as Rust) and runs it from an `init()` before `run()`. CLI vs Rust: 8 of 8 cases same (help, missing token file flag, unreadable/short token file, invalid values, unknown flag). |
| Integrations scenario with stand-ins | `scenarios/fork-s7c-integrations.json`, stand-in `fork-s7c-standin.py`, driver `fork-s7c-integrations-drive.py` | MCP (JSON and event stream), HTTP API with OAuth client credentials, MCP behind OAuth (RFC 9728/8414 discovery, DCR, PKCE, callback in a cookie session), tests, agent tool calls (read; write → approval; HTTP GET/POST), skill installs from the GitHub stand-in (`ORBIT_AGENT_SKILLS_GITHUB_API/_RAW`), disconnect, delete. Env at record and replay: `ORBIT_AGENT_INTEGRATION_TEST_HOSTS=127.0.0.1`, the two GitHub vars; stand-in on 4788. |
| Egress + broker live check | `scenarios/fork-s7c-egress-live.py` | Plays the broker against a running Orbit with `ORBIT_AGENT_SANDBOX_KEY_FILE`: custom agent with `sandbox_shell`, rules (allow example.com, deny example.org), running thread, a call (ticket unsealed), call file; client through the proxy; with `deploy/agent-sandbox/broker.py` as the broker stand-in it verifies the ticket and reports the call end. |
| Fix: MCP sign-in callback | `agent/integrations.go` `connectCallback` | 303 without a body, as Rust (`http.Redirect` wrote an HTML link). |

Scratch kit (not committed; test keys of a throwaway dev seed): `/root/ops/go-port/s7c-scripts/` (base DB of both
recorded scenarios: ids are baked in, so this exact file is needed; app key, agent secret, sandbox key; run scripts;
README with the commands).

### Results (2026-12-07)

Base of both recorded scenarios: Rust dev seed + mock ChatGPT sign-in of owner and member (kit above). Env:
`ORBIT_ENV=development`, `ORBIT_APP_KEY_FILE`, `ORBIT_AGENT_URL=http://127.0.0.1:4786` (nothing listens at replay),
`ORBIT_AGENT_SECRET`, `--var secret=…`, `--env-port 0`; the integrations scenario also needs the stand-in on 4788
and the three test env vars above. "Go" = a trial merge of this branch into `go-port` `03a9a3482` (after S7b's merge),
built in a throwaway clone; it merged without conflicts.

| Scenario | Rust vs Rust | Rust vs Go |
|---|---|---|
| `fork-s7c-sidecar.json` (203 steps) | 0 differ, no drift (only `chat_search_data`, now ignored) | **0 differ, 0 tables** on `go-port` + S7c. On the S7b head alone: 19 steps, all cross-area and already on `go-port`: card click without `values` 400 (`chat/routes_interactions.go` `default:""`), no task run on assign (S4b's `hooks.AgentTaskAssigned` calls), `POST /api/internal/agent/health` (S8b) |
| `fork-s7c-integrations.json` (43 steps) | 0 differ | **0 differ, 0 tables** (after the callback fix; on the S7c branch alone the `file.preview.backfill` job row, S5b) |

Egress proxy, live (`fork-s7c-egress-live.py`, 10 cases: denied, asked (egress card), IP, `CONNECT orbit.internal`,
wrong password, plain HTTP, allowed with a real HTTPS GET of example.com, `orbit.internal` with the call token,
without it, after the call end): Go proxy = Rust proxy (answers and `agent_egress_log` rows) against Rust Orbit; Go
Orbit + Go proxy = Rust Orbit + Go proxy. Broker stand-in (`deploy/agent-sandbox/broker.py` imported): verifies Go's
ticket (call, token, proxy password, limits; service token equal), `report_end` answers the same on Rust and Go
(`egress_denied`, `egress_pending`; only ids and times differ), a second end the same, a CONNECT after the end is
`egress_denied` "the call ended". Unit tests `agent/egress` (the Rust cases + an in-process proxy with a fake Orbit
and dialer: limits, call end closes tunnels, SNI, orbit.internal cleanup) pass with `-race`.

### Checks

- `go vet` of `agent/...`, `cmd/orbit`, `diffharness` clean; `gofmt -l server` empty.
- `go test` of `agent/...`, `scheduled`, `cmd/orbit`, `diffharness`, `app`: green on SQLite and on Postgres.

### Left

- Shopify image live check: the tool reads the image from Drive, and Drive uploads need an S3 bucket (RustFS
  stand-in, see memory "iPhone web preview screenshots"); with that, add a GraphQL stand-in (`stagedUploadsCreate`,
  the staged POST, `fileCreate`, `node`, `article`, `articleUpdate`) to `fork-s7c-standin.py`. Unit tests only so far.
- A real routine tick (runner clock) is not in a scenario: covered by the `scheduled` flow test.
- `apps/agent` tests (`npm test`, Node 24) at the cutover check; `apps/agent/test/profiles.test.ts` reads
  `profiles.rs` (point it at `server/internal/agent/profiles_core.go` then).
- Root `orbit --help` in Go lists no `improvements`, `drive`, `pages` (S2's clap list; `egress-proxy` is listed).

### Needs from other areas

- **S2 (optional)**: a `noDatabase` flag on `forkSpec` would let `egress-proxy` use `forkCommands`; then delete the
  `init()` in `cmd/orbit/fork_s7_egress_proxy.go`.
- **Merge**: `server/tools/diffharness` changes (Authorization kept with `--secret`, `no_cookies`) are S7c's, allowed
  for this item by the brief.
