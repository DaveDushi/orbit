# S8 external agents, MCP, tokens (`go-port-s8-external`)

## Step 1 (tool list switch): commit `441a0a611`
Other areas rebase on this for `mcp/*`:
- `mcp/tools.json` = the Rust fork's `tools/list` (130 tools, was `tools_fork.json`); `mcp/tools_agent.json` = the 5
  agent tools (Rust bytes, dumped from `orbit:b1933fe` with an `orb_agent_` token).
- A handler for a tool that is not in `tools.json` is never reached ("Unknown tool" after the scope check, as Rust).
- `mcp/fork_agents.go` `pendingTools`: the 9 `drive_*` tools answer "Resource is not available" (Rust without a
  Drive service). **S5: delete your names from `pendingTools` when you `register` them** (`register` panics on a
  name that is both). The "every listed tool has a handler" test stays green.
- `apitokens.AllScopes` = our 10 scopes in our order; upstream-only scopes (mail, import, export) cannot be parsed.

## What is ported (commits `441a0a611` … see `git log go-port..`)

| Part | Go | Notes |
|---|---|---|
| Tool list | `mcp/tools.json`, `tools_agent.json`, `tools.go` (agent filter, agent tools last), fork instructions | `tools/list` and `initialize` **byte-equal** Rust vs Go for each of the 10 scopes, all scopes, tasks:write+manage, and an agent token (26/26) |
| Scopes | `apitokens/scope.go`, `fork_scopes.go`, `store.go`, `routes.go` | our 10 scopes in our order; `manages_without_write`; service account: tasks scopes only (route lets `webhooks:manage` through, repository 404s it, as Rust); list/revoke need `api_tokens.manage` (no personal export token); Rust's 422/403 texts; `Scope.Writes()` |
| Agent tokens | `agent/external/external.go`, `mcp/mcp.go` | `orb_agent_` on `/mcp` (also on the MCP host), last used / last seen once a minute, card principal (scopes filtered to the 7 agent scopes, `chat:write` flag, card projects the bot sees) |
| Agent calls | `mcp/calls.go`, `fork_agents.go` | rate limit 600/min, `agent_allowed`, "card does not allow X" refusal, audit `external_agent.write` of agent writes (`{"id"}`, Drive: node_id/parent_id/name) |
| 5 tools | `agent/external/tools.go`, `files.go` | wait (ack, attempts, files, newest wait wins, 500 ms poll, ctx cancel), send (cards via `chat.ParseExternalAgentBlocks`, files, @channel refusal, 60/min, typing ends), set_status (8 s typing loop, 2 min), upload_file (1 MiB, strict base64), get_message_file (inline images ≤ 3 MiB, text files read like `file_parse` Text, `<orbit-data>` pretty JSON) |
| `/mcp/files` | `files.go`, `mcp.RegisterAgentFiles` | POST multipart `file` (201), GET with one Range (206), 401/403/404 rules of `agent_of` |
| Body limits | `mcp.bodyLimit` | 64 KiB; 1.5 MiB for a person with tasks:write/docs:write (not a service account) or an agent with chat:write; 4 large at once; plain 413 |
| MCP host | `mcp.WithMCPOrigin` | `ORBIT_PUBLIC_MCP_URL` host/origin pass the transport checks; API tokens get 401 there; challenge names the MCP origin |
| Card checks | `apitokens/fork_agent.go` | `ConversationSQL`, `ConversationAllowed`, `MessageAllowed`, `TeamspaceAllowed`, `TeamspaceProjectAllowed`, `AgentTeamspaces`, `DriveConversationSQL`; MCP chat tools apply them (`list_conversations`, `list_messages`, `get_thread`, `search_messages` with a conversation) |
| Push | `agent/external/push.go`, `chat/fork_s8_push.go` | loop every 2 s (`m.Service`), claimed tries, 10 s/60 s/5 min, Slack v0 and LogicPair signing, `ORBIT_AGENT_PUSH_ALLOW_LOCAL` (development only, else start refused), newest 20 tries, presence flip |
| Presence | `agent/external/presence.go` | `online` rules, `OnlineAgents`, `Announce`/`AnnounceProfile` (presence frame), `UsageLimit` for S7 |
| chat | `chat/fork_s8_agent.go`; **2 lines in `chat/messages.go`** (`SendInput.Blocks`, passed to `insertMessage`, marked `Fork (S8)`) | `SendAsAgent` (publish + push like the send route), `SentFile`, `CheckUI`/`ParseAgentBlocks`/`ParseExternalAgentBlocks`, `SignalTyping`, `Uploads()`. S4: please keep the two lines when you edit `messages.go` |
| Tests | `publicapi/mail_test.go`: 3 mail tests skipped (`Fork:` no mail scopes) | |

## Scenario results

Base: `server/tools/diffharness/scenarios/fork-s8-prep.sh RUST_BIN` (dev seed + `fork-s8-seed.py` through the Rust
fork + `fork-s8-tokens.py`). Replay:
`ORBIT_ENV=development ORBIT_APP_KEY=… ORBIT_AGENT_URL=… ORBIT_AGENT_SECRET=… ORBIT_AGENT_PUSH_ALLOW_LOCAL=1 diffh replay
--env-port 0 --snapshot /tmp/s8/s8base/orbit.sqlite --attachments /tmp/s8/s8base/att $(cat /tmp/s8/s8base/vars)
--config scenarios/fork-s8-config.json scenarios/fork-s8-agents.json` (helper: `/root/ops/go-port/s8-scripts/replay.sh`).

| Run | Result |
|---|---|
| `tools/list` + `initialize`, 17 credentials: 12 API tokens (each scope, all, tasks:write+manage) and 5 agent cards (all scopes; tasks:read only; default; 2 push agents) (`scenarios/fork-s8-tools-eq.py`) | Rust vs Go **byte-equal**, 0 differences |
| `fork-s8-agents.json` (102 steps) Rust vs Rust | 0 steps differ (DB: only the file-preview job timing, ignored in the config) |
| `fork-s8-agents.json` Rust vs Go | every step equal except the CSP header (S2) and 11 steps owned by other areas: GET `/mcp/files` text file headers (S2: fork `download_metadata` = stored type, inline only images; Go serves `text/plain; charset=utf-8` inline), POST `/mcp/files` CSV `mime_type` (S2: fork `detect_media_type` knows CSV), `list_tasks` extra fields `completed_at`/`creator_id`/`creator_service_account`/`external_id` (S4 token API shape), chat attachments without `drive_node_id`/`preview` (S4/S5), live_events `hidden` in state frames (S4) |
| `fork-s8-push-compare.py` (receiver 200, then 500) | **0 differences**: bodies byte-equal, header names equal, Slack and LogicPair signatures verify on both, DB push state equal |
| MCP host (`ORBIT_PUBLIC_MCP_URL`): agent token, API token, other host, `/mcp/files` | statuses equal; challenge text now equal too |

## Tests
`go test` of `agent/external` (runtime, event ids, allow-local, presence rules and credential expiry, usage limits,
text parts, `<orbit-data>`, ranges, agent token auth matrix, upload limits), `mcp` (scope matrix, agent card listing,
body limits), `apitokens` (scope order, manage/service-account rules, allows): green on SQLite and Postgres. `chat`,
`tokenapi`, `publicapi`, `oauth`, `app` green (SQLite; chat and tokenapi also Postgres). `go build ./server/...` clean.

## Left (S8)
- Agent card REST routes (`POST …/agents/external`, `PATCH …/agents/{id}/external`, tokens create/revoke, connection
  disconnect, `GET/POST …/push-secret[/rotate]`) and the card view (`ExternalView`, deliveries, push state): not in
  our OpenAPI contract; they build on S7's `profiles` (manager check, bot user + handle, channels, access). Port
  them with or after S7's profiles router (`checked_scopes`, `checked_push_url`, `set_push_*`, `create_token` are
  small).
- OAuth "as agent" (consent page, `oauth_grants.agent_profile_id`): S6's `oauth`; use `external.Service.Principal`.
- `get_message_file` for PDF/Docx/sheets needs S5's file reader (`external.Service.Reader`); text files work now.

## Needs from other areas
- **S4 (security, before cutover):** apply the card in the token API, as Rust does: docs (`get_doc`, `list_docs`,
  `search_docs`, doc writes, doc actions, databases: `TeamspaceAllowed`/`AgentTeamspaces`, Rust `token_api.rs`
  1463–1670, `token_api/doc_actions.rs`, `token_api/databases.rs`), and the SQL card filter of `search_messages`
  (`chat.SearchInput` + `limits.ConversationSQL("c")`, Rust `repositories/chat/search.rs:162`). Until then an agent
  token on Go reads docs its bot user sees outside its card. Helpers are in `apitokens/fork_agent.go`.
- **S4:** live socket hello frame lists `external.OnlineAgents` (Rust `live/socket.rs:248`; use a hook var to avoid the
  `live → agent/external → chat → live` cycle); `require_dm_agents_usable` in DM sends.
- **S5:** `drive_*` handlers (delete from `pendingTools`), `DriveConversationSQL` in Drive reads, the file reader for
  `get_message_file` (`external.FileReader`), chat attachment `drive_node_id`/`preview`.
- **S2:** fork `download_metadata` (stored type, inline only safe images) and CSV detection (`detect_media_type`).
- **S6:** OAuth second issuer: resource metadata and token audience per face (`authenticate_request`), grants "as
  agent" → `external.Service.Principal(profile, grant)`.
- **S7:** `agent_inputs` recording on chat sends (`inputs::record`) — without it Go makes no new events for
  `wait_for_messages`; hooks `external.Hooks` (`StartQueuedTaskRuns`, `ThreadReported`, `RefuseMention`); the
  sidecar health route uses `external.UsageLimit` + `Announce`; unify `agent_profiles` reads with your profiles code.

## Round 2 (S8b, branch `go-port-s8b-external`, 2026-12-07)

### Ported

| Item | Go | Rust source |
|---|---|---|
| MCP error texts | `mcp/errors.go`: `ErrPurgeNeedsManage` (Rust text), `ErrPurgeForbidden` = the fork's text (custom roles), task version conflict "Task version changed; read the task again before retrying", page `ErrMoveToPrivateForbidden`. Workspace views' `ForbiddenError` was already mapped (`forbidden.Message`) | `mcp.rs` `tool_error` |
| Upstream-only scope (d8a-core step 12) | nothing to change: `ParseScopeList` drops unknown names, an empty list is 401, as Rust `parse_list`. Proven in `fork-s8b-cards` (public API `/me` and `/mcp`, token with only `workspace:export`: 401 on both) | `repositories/api_tokens.rs` |
| `POST /api/internal/agent/health` | `agent/fork_s8b_health.go` (via S7's `extraRoutes`): usage limit set/clear, reset timer ≤ 7 days, `Announce`; 204 without a bot | `agent/presence.rs` `report` |
| `get_message_file` PDF/Docx/sheets | stub = Rust's text ("This file cannot be read here (damaged, protected or too large): download it") until S5b sets `external.Service.Reader`; Rust reads them through a parser subprocess (`file_content.rs` + `file_parse.rs`), S5b's work | `agent/external_files.rs` |
| Card routes | `agent/fork_s8b_external.go`: `POST …/agents/external`, `PATCH …/agents/{id}/external`, `POST …/{id}/tokens`, `DELETE …/{id}/tokens/{token_id}`, `DELETE …/{id}/connections/{grant_id}`, `GET …/{id}/push-secret`, `POST …/{id}/push-secret/rotate` (all undocumented, as Rust) | `agent/external.rs`, `external_push.rs` routers |
| Card data rules | `agent/external/card.go`: `CheckedScopes`, `SetProjects`, `CheckedPushURL`/`CheckedPushSigning`, `SetPushURL`/`SetPushSigning`, `NewToken`, `View` (ExternalView, sorted keys), `RevokeAll`, `IsExternal` | same |
| Shared profile code | `agent/fork_s8b_profiles.go`: `manager`, `stillManager`, save errors + `saveFailure`, `loadLive`, `nameTaken`, `setChannels`, `setAccess`, `handleSlug`/`handleEmail`/`handleSync`, `agentViews` + `one` (AgentView incl. `external`) | `profiles.rs`, `handle.rs` |

### Agreed with S7b (by note)
S7b had not started its profiles routes when S8b ran (no changes in its worktree), so S8b ported the profile helpers
the card routes need, in `agent/fork_s8b_profiles.go`, with Rust's names. **S7b: build `/agents` (list, create,
update, delete, default card, avatars) on these and do not port them again**; move them into your profiles file if you
like (keep one copy). `agentViews` is Rust `agent_views` (list_agents must clear `external.tokens`/`connections`/push
for non-managers, as Rust). The delete route calls `external.RevokeAll(ctx, tx, profileID, now)` in its transaction.
`profiles_core.go` `externalDmsAllowed` can stay (same SQL as `external::dms_allowed`).

### Scenarios
Base: `fork-s8-prep.sh /tmp/s8b/rust-orbit /tmp/s8b/s8base`, then `fork-s8b-sessions.py` (owner/member session tokens,
an export-only API token; prints the extra `--var` flags). Replay as round 1 with `--config scenarios/fork-s8b-config.json`
(adds volatile `token`, `prefix`, `signing_secret`; ignores `agent_profiles.push_secret`, `agent_tokens.token_hash`).

| Run | Result |
|---|---|
| `fork-s8b-cards.json` (54 steps: create/update checks and refusals, tokens, revoke, connections, push secret, health, upstream-only scope, MCP purge/version texts) Rust vs Rust | 0 steps differ; DB equal |
| same, Rust vs Go | only the CSP header differs (Go built without `webdist`: no script hash, S2); 0 tables differ |
| `fork-s8-agents.json` (round 1, 102 steps) Rust vs Go on this head | the 11 round-1 steps owned by others: S4's (`list_tasks` fields, live `hidden`) are **equal now**; left, all in the Round 2 table: GET `/mcp/files` text file `content-type`/`content-disposition` (6 steps, S2b `download_metadata`), CSV `mime_type` (step 56 + 2 MCP reads + `chat_message_files`, S2b detection), chat file `preview` `{"kind":"document",…,"status":"pending"}` (2 MCP reads + `live_events`, S5b previews) |
| Jean bridge (`fork-s8b-bridge-smoke.ts`: the bridge's own `lib.ts`, unchanged, `JEAN_BRIDGE_HOME` copy, no Jean socket) | Rust and Go give the same: wait (3 events), set_status, download, upload (201), send_message (`conversation_id`, `message_id`, `thread_ts`), ack → 0 events. Both answer 403 "Host header is not allowed" without `--origin` |

### Tests
`agent/fork_s8b_test.go` (card create/update/tokens/revoke/push secret/health over HTTP), `agent/external/card_test.go`
(scopes, push URL/secret checks, token form); `mcp` test text updated. Green on SQLite and Postgres: `agent/...`, `mcp`,
`apitokens`; `app`, `publicapi`, `tokenapi` green (SQLite). `go build ./server/...`, `go vet` (agent, mcp, apitokens,
app), `gofmt -l server` clean.

### Left (S8b)
- `get_message_file` for PDF/Docx/sheets: set `external.Service.Reader` from S5b's file reader in `app/mount_mcp.go`
  once `fileparse` reads them (S5b: export a `FileReader` with `external.FileReader`'s method).
- OAuth consent "as agent" (S6b) uses `external.Service.Principal`; the card's `connections` and `DELETE
  …/connections/{grant_id}` already read/revoke `oauth_grants.agent_profile_id`.
- After S7b merges: one copy of the profile helpers; the `/agents` list shows `external` from `agentViews`.

## Round 3 (S8c, branch `go-port-s8c-external`, 2026-12-07)

### MCP `tools/call` sweep (`d8b-mcp-tools.json`, 2,871 steps)
Base: `fork-s8c-mcp-prep.sh RUST_BIN DIR` = `fork-s8-prep.sh` (Rust seed, agent cards probe/reader/chatter, one
`orb_s8_*` token per scope) + `d8b-mcp-prep.sh fork DB` (d8b users, other workspace, sessions, `orb_d8b_*` tokens
with our scopes: full = all 10, write = no manage, drive = drive:read, …) + the Drive bucket on a local RustFS
(127.0.0.1:4793, see the script head). Replay with `ORBIT_RATE_LIMIT_GENERAL_PER_MINUTE=100000` (else 2,275 steps get
429), `$(cat DIR/vars)` and `--config fork-s8c-mcp-config.json` (= fork-s8b config without the CSP header). Helpers:
`/root/ops/go-port/s8c-scripts/` (`replay.sh`, `up.sh`, `run1.py` = one-side run that saves every answer, `show.py`).

Coverage: the upstream cases of our tools (65 upstream-only mail/import cases skipped by `call()`), plus Drive (all 9
tools, valid and invalid), manage scopes (write token refused), agent cards (probe in and out of its project/channels,
DM, private channel, no-manage tools, reader/chatter card refusals, agent tools with an API token), one call with an
unknown argument to each of the 135 tools, and the **scope matrix: all 135 tools × 15 credentials** (10 scope tokens,
all, tasks:write+manage, 3 agent cards). Rust vs Rust: 0 differ.

| Run (Rust `b1933fe` = A) | Steps differ |
|---|---|
| Go of `go-port` c7806f7ec | 184 (+ 6 blocked, 21 tables) |
| Go with the S8c fixes (committed) | **17**: 16 Drive error steps (S5, below) + 1 text (S4, below); 0 tables |
| same + the Drive patch below (local build, not committed) | **1** (the S4 text) |

Fixed in S8c (`mcp`): (1) **every `docs:manage` tool was refused** ("Connection lacks the required permission") for any
token: MCP authorized it with `docs:manage`, the token API's doc move/delete/lock/database deletes need `docs:write`.
A manage tool of a token with manage + write is now authorized with the write scope (as `publicapi` does;
`manageOnWrite` passes the manage checks; the write handle also gets Rust's read-only check). This also caused the id
cascade (Go uploaded into a doc that should have been locked). Test `TestDocsManageTools`. (2) Comments had an extra
`external_id` (the fork's `CommentOut` has none). (3) Relation conflict text "remove it first".
`tools/list` + `initialize`: 34/34 byte-equal again (17 credentials).

### Needs from others
- **S5 (Drive, real bug):** in `drive/mcptools.go` `RunTool`, each `case` declares `x, err := toolID(…)` /
  `toolOptionalID` / `toolPaging`, which shadows the outer `err`; the repository error is lost and the tool answers
  `<orbit-data>null</orbit-data>` (isError false) instead of "The name is already used…", "Drive item is not
  available", "A folder cannot move into itself…" (16 steps; also for Donna's Drive tools). Patch (declare with `var`,
  assign with `=`, 11 places): `/root/ops/go-port/s8c-scripts/drive-err-shadow.patch`; with it the sweep is clean.
- **S4 (`tokenapi/plan.go` `planManageForbidden`):** text must be Rust's "This needs a member who may manage the
  project" (Go: "Deleting statuses and labels needs …"); MCP `delete_label` as a member and the public API.
- Known, not MCP: chat file `mime_type` of a `.txt` upload is `application/octet-stream` on Go (S2 detection, round 2).

### Jean bridge smoke on Go
Go (this head) on 127.0.0.1:4790 with the S8c base, the bridge's own `bridge.ts` (unchanged) with a test
`JEAN_BRIDGE_HOME` (probe token, owner in `allowed-users`) and a throwaway Jean session (Haiku, deleted after); the
live bridge was not touched. Result: 2 channel mentions dropped by the filter, the owner's DM delivered → the session
answered with `orbit-jean-reply` → reply in the Orbit DM; second DM with `smoke.txt` → downloaded to
`files/<event>/1-smoke.txt`, the session read it and replied with its first line and an uploaded `pong.txt` (5 bytes,
attached to the bot's message). **Passed.**

### Left (S8c)
- The sweep on Postgres: the base is made through the Rust server on SQLite (agent cards via REST); a Postgres base
  needs the same prep with `ORBIT_DATABASE_URL` (not done).
