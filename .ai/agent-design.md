# Team agent: design and grilling

Status: built on branch `team-agent` (2026-10-29). This file records the hard questions about the design and the
answers. Read it before you change `apps/agent`, `apps/server/src/agent/` or the agent tables.

## Summary

- **Orbit (Rust)** owns identity, permissions, chat, the input queue (`agent_inputs`), thread state
  (`agent_threads`), the encrypted ChatGPT tokens (`agent_credentials`) and short-lived agent sessions
  (`agent_sessions`). Code: `apps/server/src/agent/`, migration `0062_agent.sql`.
- **The sidecar (Node, `apps/agent`)** runs Pi Durable (`@earendil-works/pi-durable` 1.11.0, `pi-ai` 1.11.0,
  `chord` 1.11.0, `pi-codemode` 1.11.0, exact pins; tool schemas use `typebox` 1.3.27 directly). It owns transcripts and runs. It has no shell, no file tools and no database access. Its
  only tools call Orbit's public API with a bearer session of one user.
- **The agent in chat** is one bot user (named `Orbit Agent` until an installation admin renames it in Admin → AI
  agent; no password, no sessions) with a membership in every workspace. People `@`-mention it like a teammate. It answers in the thread and edits one progress message while it
  works.
- **ChatGPT** sign-in is the OpenAI Codex device-code flow from pi-ai (`openai-codex` provider). It works on a remote
  server: the user opens `auth.openai.com/codex/device` on any device and types the code.

```text
browser ──HTTPS──► Orbit (Rust) ◄──────── internal API (shared secret, loopback) ──────── sidecar (Node, Pi Durable)
                     │  chat send → agent_inputs (same transaction)          ▲ poll inputs, post/edit replies,
                     │                                                        │ mint agent sessions, read/write tokens
                     └── public API ◄── Authorization: Bearer <agent session of the driving user> ── Orbit tools
```

## Grilling: questions and answers

### 1. Auth: how does a tool act "as the user"?

The sidecar asks Orbit for an **agent session** of one user in one workspace
(`POST /api/internal/agent/sessions`). Orbit writes a normal `sessions` row (15 minute absolute life) plus an
`agent_sessions` row, and returns a token with the prefix `orbit-agent.`. Tools send it as
`Authorization: Bearer …`, so every request goes through the same `request_session` path, the same repositories and
the same `policy.rs` rules as the user's browser. No new permission code exists for the agent, so it cannot drift from
the real rules.

Orbit mints a session only when the user is an active (not suspended) member of the workspace and has an active
agent thread in it. The sidecar caches the token until one minute before expiry.

### 2. Permission scoping: what can an agent session NOT do?

`agent::scope` is a layer on the whole router. A bearer token with the `orbit-agent.` prefix:

- must exist in `agent_sessions` (else 401), and
- may only call `/api/v1/workspaces/{its workspace}/…`, and
- may not call these workspace routes: `agent-integrations`, `api-tokens`, `audit`, `github`, `imports`,
  `invitations`, `live`, `restore`, `storage`, `transfer-ownership`, any write on `members`, `DELETE` on
  `agent-memory`, and any write on the workspace itself (`agent::scope::DENIED`).

So the agent cannot change the password, e-mail, 2FA, passkeys or sessions, cannot mint long-lived API tokens, cannot
touch another workspace, and cannot reach the installation admin routes, even when the user is an admin. "Full
access" means the user's full access to the work (tasks, projects, docs, chat), not to the account or the server.
The tools also expose no delete operation in this version.

### 3. Which user's ChatGPT account pays, and whose permissions apply, in a shared thread?

One rule: **every run has exactly one driver**, the author of the message that started the run. Tools act as the
driver, and the driver's ChatGPT account pays for the model calls of that run.

- A message that `@`-mentions the agent (or any message in a DM with the agent) is an **instruction**. It starts a
  run driven by its author. If the thread is busy with another person's run, the instruction waits in the queue until
  that run ends.
- A plain reply (no mention) in a thread where the agent **waits for an answer** is an **answer**. It continues the
  waiting run with the same driver. The teammate who answers does not pay and lends no permissions: the answer is
  only information for the driver's task, and the prompt says so.
- A plain reply from the driver while the run is going is a **steer**. Plain replies from others while a run is going
  are ignored (they can `@`-mention the agent to give an instruction).

Result: nobody can make the agent do more than they can do themselves, and nobody spends another person's
subscription except by answering a question that person's run asked.

### 4. Token storage

- The OAuth credential (access token, refresh token, expiry, account id) is JSON, sealed with ChaCha20-Poly1305 under
  `ORBIT_APP_KEY` (the existing `secret_box`), in `agent_credentials`, one row per user.
- The sidecar never writes tokens to disk. Its pi-ai `CredentialStore` reads and writes through the internal API.
  Refresh runs inside `CredentialStore.modify`, serialized per user in the sidecar process.
- Disconnect deletes the row. Backups contain only ciphertext. A changed app key makes the rows unreadable; the user
  then connects again.

### 5. Remote login (no localhost callback)

The browser calls `POST /api/v1/agent/chatgpt/login`; Orbit asks the sidecar to start pi-ai's `openai-codex`
**device-code** login. The UI shows the code and the link `https://auth.openai.com/codex/device`; the sidecar polls
OpenAI, then saves the credential through Orbit. The UI polls `GET /api/v1/agent/chatgpt` until it says connected.
No callback port is opened, so concurrent logins of many users do not collide (the newer "Sign in with ChatGPT"
flow in pi-ai binds port 1455 and allows one login at a time, so we do not use it).

### 6. Concurrency

- One run at a time per thread (the Pi conversation is the unit of serialization). Inputs of a busy thread stay
  unacknowledged in `agent_inputs` and are tried again; their order is the message order.
- Different threads run in parallel. Each user may have at most 3 running runs (`AGENT_MAX_RUNS_PER_USER`); more
  wait in the queue.
- Orbit writes `agent_inputs` in the same transaction as the chat message, so a crash cannot lose a mention.

### 7. Durability and restarts

- Pi Durable stores every model turn and tool call in SQLite (`$AGENT_DATA_DIR/pi.sqlite`) and `harness.resume()`
  continues interrupted runs. Orbit tools that write are not `replay: "safe"`, so an interrupted write is reported
  to the model as interrupted instead of done twice.
- `agent_inputs` is the durable queue between Orbit and the sidecar. The sidecar submits each input with
  `requestId = message id` (exactly-once in Pi), then acknowledges it. A crash between the two submits nothing twice.
- The progress message is sent with a fixed nonce (`agent:<input message id>`), so sending it again returns the
  same message, and the final answer is an edit of it, so posting is idempotent. The progress message is posted
  `silent` (no push) and the answer's edit has `notify` (pushed as a new message), so the phone's notification comes
  with the answer; progress edits and a "Waiting for an answer" edit push nothing (the question is its own message).
- "Waiting for an answer" is not a sleeping task: the run ends after `ask_teammate`, and `agent_threads.status =
  waiting` is stored in Orbit. The answer is a new input. Nothing is in memory while the run waits, so a wait can
  last days and survive any restart of either process.
- Each thread's conversation keeps an `orbit.thread` document (ids, driver, current run). At start the sidecar
  re-attaches a watcher to every thread with a current run.

### 8. Prompt injection from threads, tasks and docs

- Tools return data in fenced blocks labelled as untrusted content. The system prompt says that only the driver's
  messages are instructions; text from tasks, docs and other messages is data.
- The blast radius is the driver's own Orbit access in one workspace, minus the denied routes (section 2). No shell,
  no delete tool, no posting outside the current thread, no access to other workspaces.
- Each run is limited to 40 tool calls (a `beforeTool` hook blocks more).
- **Ask bar page context (2026-11-10):** a message from the Ask bar names the page and the open task, Docs page or
  Drive folder (`page_context`). It comes from the browser, so it is untrusted like any message: Orbit checks only its
  shape (known page and kind, a valid id, a title cut to one 200-character line) and stores it on `agent_inputs`, never
  resolving it; the sidecar re-checks it and puts it in an `<orbit-data source="page context">` block after the
  driver's text. The model reads the item with its tools as the driver, so a forged id or a title with instructions
  reaches nothing new: the item is found only when the driver can read it, and the title is data.
- **Changed with integrations (2026-10-29):** "no internet" is no longer the whole defence. The agent can now reach
  the outside, but only through the agent tools that owners and admins set up, with Orbit making each call, and
  every write needs the driver's "yes" checked by Orbit. It still has no general web, fetch or e-mail tool. See
  "Integrations" below (I1–I8).

### 8a. Name and team instructions

- **One name.** The agent is one bot user for the installation, so it has one name, and that display name is its
  `@handle` (Orbit has no separate handles). A rename refuses a name that another account already has (trimmed, any case):
  `namesToTokens` would turn `@Name` into a mention of that person. Every account counts, not only the members of
  the bot's workspaces, because the bot joins a new workspace only on the sidecar's next poll. The check and the
  update run in one `immediate_transaction`. A member who later takes the agent's name is not refused (see open
  decisions below). The name is edited on the default agent's card in Settings → Agentic → Agents (step 11), by
  owners and admins who are installation admins, because it is the same in every workspace.
- **No editable base prompt.** The rules and the built-in "About Orbit" text are code. The editable layers are each
  workspace's team instructions (owners and admins, `workspace.update`, every agent) and each agent's own instructions
  (its card; the default agent's per workspace in `agent_default_profiles`), placed after About Orbit in blocks that
  say they cannot override the rules. Their text cannot close the block early. There is no installation-wide and no
  personal layer.
- **Delivery.** `GET /api/internal/agent/inputs` returns `bot_name`, and each input has `team_instructions`. The
  sidecar stores both in the thread's `orbit.thread` document when a run starts; the prompt sections read them from
  there, so they stay the same during a run (Pi resends only changed sections) and change with the next run.
- **Current time.** Each message to the model starts with its sender's local time (`frame` → `clockLine`, e.g.
  `[Mon 2026-11-09 10:03, Asia/Jerusalem]`), from the profile time zone that `GET /api/internal/agent/workspaces/{id}/people`
  returns (cached 60 s); missing or unknown zone → UTC. The time is never in a prompt section: the system prompt must
  stay byte-identical between runs, or the provider's prompt cache breaks. One fixed rule (`TIME_RULE`) explains it.
- **Scope.** Agent sessions cannot reach `/api/v1/workspaces/{id}/agent` or `…/agents` (denied segments) or `/api/v1/admin/*`.
- **Model.** An installation admin picks the conversation model and thinking level (one row, `agent_model_settings`;
  `null` = `AGENT_MODEL` and Pi's default). Orbit asks the sidecar (`GET /models`, shared secret) which ChatGPT models
  exist and refuses others, so only "default" can be saved while the sidecar is offline. `GET …/inputs` returns
  `model` and `thinking`; the sidecar applies them with Pi's `configure()` in the commit that starts each run, and falls
  back to the default (with a log line) for a model it does not know. Compaction keeps its own env settings.

### 9. Rate limits

- ChatGPT limits: pi-ai retries with backoff (`retry.maxRetries = 3`). A run that still fails ends with a message in
  the thread that names the error.
- Orbit limits: agent sessions count against the normal per-credential bucket of the user. All sidecar requests
  come from one IP (loopback), so they share one per-IP budget (`ORBIT_RATE_LIMIT_GENERAL_PER_MINUTE`, default 600).
  Raise it if a large team uses the agent heavily.

### 10. Failure UX

| Case | What the user sees |
|---|---|
| Driver has no ChatGPT connection | The agent answers in the thread: "@you, connect ChatGPT first: <link to Account → AI agent>". The input is consumed. |
| Token refresh fails / revoked | Same message; the credential is marked invalid in the UI. |
| Model or tool error | The progress message becomes "I could not finish: <reason>". Mention the agent again to retry. |
| Sidecar down | Account → AI agent shows "Agent service is offline". Mentions stay queued and run when it is back. |
| Thread busy | The input waits; the progress message of the queued input says "Queued". |

### 11. Deployment and supervision

- The sidecar listens on `127.0.0.1:${AGENT_PORT:-8790}` only. Orbit reaches it with `ORBIT_AGENT_URL`; both share
  `ORBIT_AGENT_SECRET` (or `ORBIT_AGENT_SECRET_FILE`). Without `ORBIT_AGENT_URL` the feature is off: no bot user,
  no routes that do anything, no UI.
- Supervision: `deploy/orbit-agent.service` (systemd, `Restart=always`, `After=orbit.service`) and an `agent`
  service in `deploy/compose.yaml`. The sidecar restarts on its own when Pi's harness fails (`harness.closed`).
- One sidecar process owns the Pi storage (Pi has no cross-process lock). Several Orbit servers on Postgres can share
  it, because the queue and the state are in the Orbit database.

### 12. Upstream merge cost

New files: `apps/agent/**`, `apps/server/src/agent/**`, `apps/server/migrations/0062_agent.sql` (+ Postgres),
`apps/web/src/features/agent/**`, `deploy/orbit-agent.service`, `docs/agent.md`. Touched upstream files, each with a
few lines: `chat/messages.rs` (one call that records agent inputs), `chat_routes/mod.rs` (`publish` is
`pub(crate)`), `router.rs`, `app.rs`, `lib.rs`, `migrate.rs`, `backup.rs` (schema version), the schema-version
tests, the account settings navigation and routes in the web and mobile apps. `apps/agent` is not a Bun workspace
(it has its own `package-lock.json` for Node), so `bun.lock` does not change.

## Decisions that need the owner

- ChatGPT models available through the Codex backend change over time; the default is `gpt-6.2-sol`
  (`AGENT_MODEL`). Pi marks the `openai-codex` provider "legacy" (superseded by Sign in with ChatGPT, which needs a
  localhost callback). If OpenAI turns the Codex device flow off, switch to the paste-the-redirect-URL flow.
- The bot user shows in member lists. Removing it from a workspace turns the agent off there.
- A person can still set their own display name to the agent's name (profile, sign-up, invitations). Then `@Name` in
  the agent's answers is ambiguous. Refusing that everywhere a name is set is not built yet.

## Routines

Status: built on branch `donna-routines` (2026-11-11). Code: `apps/server/src/scheduled/` (schedule maths, store,
routes, runner), migration `0091_routines_and_scheduled_messages.sql`, `apps/agent/src/scheduled.ts`,
`apps/web/src/features/agent/RoutinesPage.tsx`, `apps/web/src/features/chat/components/composer/SendLater.tsx`. User
docs: `docs/agent.md`, "Routines, reminders and send later".

- **R1. Whose run?** The creator's, always: a routine run is an `agent_inputs` row of kind `instruction` with
  `author_id` = creator and `routine_id` set; it has no chat message of its own (like a card action, 0086), and the
  sidecar gets the saved instruction as `body` plus `routine`. So the same driver rules, agent sessions, approvals
  and ChatGPT payer apply as in chat. A stored instruction is the creator's words; it cannot raise permissions,
  because nothing in the run has more than the creator's session.
- **R2. Where does the answer go?** Orbit posts the run's first message as the agent with the nonce
  `agent:<input id>`, the nonce the sidecar uses for its progress message: the sidecar gets that message back and
  writes the answer into it (with the routine's name as a title line). The input's thread is that message, so
  questions and approval cards are in its thread, and the creator's "yes" there continues the run as usual.
- **R3. Exactly once.** Claim = compare-and-set on `next_run_at` in an `immediate_transaction`; posting uses
  `pending_run_id` as nonce and input id (both idempotent); a pending run older than 30 s is finished by any server.
  Messages: nonce `scheduled:<id>`, then the row is deleted.
- **R4. Injection.** A prompt-injected run could try to create a routine or a send-later message, which post as the
  driver. Orbit enforces the driver's approval, as for `drive_trash`: agent sessions cannot `POST /routines` or
  `/scheduled-messages` (`agent::scope`); they create only through `POST /agent-tools/scheduled` in a run of the
  driver (`scheduled::routes::agent_call`). `schedule_routine` and `send_later` are checked first (the same checks as
  when saved), then need the driver's "yes" in the thread to the exact action (`integrations::approve`, rows in
  `agent_drive_approvals` with these tool names): the card shows the text or instruction, where it posts, and the
  time or the schedule, time zone and first run. The approval is bound to the hash of the saved input (cleaned text,
  time zone, UTC time or normalized cron, conversation), so changed arguments need a new approval, and one yes
  creates once. `remind_me` (a DM from the agent to the driver only) needs no approval. A routine's later runs need
  none either (the creator approved it); writes in a run keep their own approvals. Agent sessions cannot change,
  pause or delete routines or scheduled messages.

## Agent profiles

Status: built on branch `agent-profiles` (2026-11-11). Code: `apps/server/src/agent/profiles.rs` (catalog, route map,
routes), `inputs.rs` (`record`, `agent_thread_key`), `scope.rs`, `routes.rs` (`refuse`, `poster`), migration
`0092_agent_profiles.sql`, `apps/agent/src/prompt.ts` (`agentInstructionsBlock`), `apps/web/src/features/agent/AgentsPage.tsx`.

- **P1. Identity.** Each agent is a bot user with a membership in its one workspace and an `agent_profiles` row. The
  default agent keeps `agent_bot`; every `agent_user_id` column (inputs, threads, sessions) is NULL for it, so its
  path did not change. Names are unique over all accounts, as for the default agent.
- **P2. Threads.** A custom agent's thread key is derived from its user and the thread's own key (SHA-256, shaped as a
  v7 UUID). So two agents in one chat thread have separate runs, queues and Pi conversations. A plain reply goes to
  the agent that runs or waits in that thread (`agent_threads` by conversation and root, newest first).
- **P3. Tools enforced by Orbit.** An agent session stores its agent. `scope::layer` reads the agent's tools with the
  session (one query) and refuses every route that none of its tools needs (`route_need`; a route not in the map is
  refused, so new routes stay closed). The Drive route checks the exact tool (`drive_tool_allowed`); `/agent-tools/call`
  needs `use_integration`. The sidecar also configures Pi with only those tools and blocks other calls in
  `beforeTool`. A session is issued only for a running or waiting thread of that same agent; a deleted agent's
  sessions are deleted and the scope refuses it.
- **P4. Permissions.** Nothing changes: every call is the driver's agent session, so the agent never has more than
  the driver, and approvals are bound to the driver and the thread as before.
- **P5. Instructions.** Admin instructions are trusted as much as an admin: they sit in `<agent-instructions>` after
  the fixed rules and About Orbit, cannot close their block, and the block says the rules win. The tool list in the
  prompt is informative; enforcement is P3.
- **P6. Channels.** A mention outside the agent's channels writes an input with `refused = 'channel'`; the inputs
  route answers it (DM from the agent, nonce `agent:<message id>`) and acknowledges it, and the sidecar never sees
  it. The agent does not join that channel.
- **P7. Deletion.** Soft: `deleted_at`, the bot user suspended and renamed "(deleted)", routines paused, waiting
  inputs acknowledged, threads idle, sessions deleted. DMs stay readable.
- **P8. Answer level.** Per agent since step 13 (`agent_profiles.answer_level`, `agent_default_profiles.answer_level`),
  set on its card by owners and admins, for everyone who uses it; sent with each input. The sidecar sets the run's
  thinking level and adds one line to the run's message, never to the system prompt (the prompt cache stays warm).
  Migration 0096 gave every agent of a workspace the most common level of its people and dropped `agent_preferences`.
- **Open.** Reminders made through a custom agent still come from the default agent. Mobile has no Agents or
  answer-level settings yet (agents show in chat like members).

## Task runs

Status: built on branch `agent-assigned-tasks` (2026-11-14). Code: `apps/server/src/agent/task_runs.rs` (triggers,
queue, start, stop, comment), hooks in `repositories/tasks.rs` (`create_task`, `update_task_in_tx`, `create_comment`,
`trash_in_tx`, `delete_project`), migration `20261114000300_agent_task_runs`, `apps/agent/src/agent.ts` (`taskText`, `#stop`, the comment
in `#finishRun`). User docs: `docs/agent.md`, "Tasks for agents".

- **T1. Driver.** The person who assigned the task, or wrote the comment that mentions the agent (or comments on a
  task assigned to it). Like a routine run (R1), the run is an `agent_inputs` row of kind `instruction` with
  `author_id` = driver and no chat message of its own; its id is the `agent_task_runs` id. Orbit posts its header as
  the agent in the driver's DM with the agent (nonce `agent:<run id>`, which the sidecar's progress message finds),
  so sessions, approvals (bound to the driver and that thread), questions and the ChatGPT payer are exactly as in
  chat. The driver must see the task (every member who sees a task may edit it); guests see none.
- **T2. Output.** The progress and the result go into one task comment written as the agent through the internal
  API (`task_runs::write_comment`, the task repository with the agent's bot as author), never through the driver's
  session. The DM thread keeps the conversation (answers, approvals); a later run there writes its result into the
  same comment.
- **T3. No loops.** Triggers run in the write's transaction and start nothing when the author is an agent's bot, the
  write came through an agent session (`TaskRepository::with_agent_session`, set by `task_routes` from the
  `orbit-agent.` bearer) or a service-account token. Label rules do not start runs (an admin's rule would make a
  member's label change spend that member's ChatGPT).
- **T4. One run per task.** A partial unique index (`status = 'running'`) and a claim (compare-and-set in an
  immediate transaction) hold it on every server. Later triggers queue; one by the same driver for the same agent
  joins its queued run. `task_runs::start_queued` runs on each sidecar poll (`GET …/inputs`), so nothing starts while
  the agent service is off, and checks the run again before it starts. A thread reported idle or waiting ends its run
  (`thread_reported`), so a run that waits for an answer does not block the task.
- **T5. Stop.** Unassign or delete cancels in the same transaction: input acknowledged, thread idle, the driver's
  sessions with that agent deleted (their other runs get a new session on the next call), and a cancelled run's
  thread stays idle whatever the sidecar reports, so no new session is issued. The sidecar gets `stops` in each poll,
  aborts the Pi conversation (`conversation.abort`), writes "Stopped" into the comment and calls
  `POST …/task-runs/{id}/stopped`.
- **T6. Injection.** The task's title, description and other people's comments are data (read with `get_task`); only
  the driver's own comment is the instruction. The blast radius stays the driver's access.
- **Open.** The phone and web apps show no "agent is working" state on the task (the DM header and the comment show
  it). Restoring a task from the trash does not restart a cancelled run.

## Memory

Status: built on branch `agent-memory` (2026-10-29). The design follows OptMem
(https://github.com/VictorTaelin/OptMem): an append-only log of one-line memories plus a binary tree of one-line
summaries that is only a cache. OptMem has no license, so Orbit reimplements the idea; no code or prompt text is
copied. Code: `apps/server/src/agent/memory.rs` (tree, storage, routes), migration `0063_agent_memory.sql`,
`apps/agent/src/memory.ts` (tools and the injected view), `apps/web/src/features/agent/MemoryPage.tsx`.

### Model

- A **scope** is one memory: the **team memory** of a workspace, or the **private memory** of one person in one
  workspace (`agent_memory_scopes`, `owner_user_id` null for the team).
- A **memory** is one line of at most 280 bytes. It gets the next **position** of its scope (0, 1, 2, …, no gaps),
  and keeps its author (the run's driver), the date, and the chat thread it came from (`agent_memories`).
- A **block** `#lo-hi` is an aligned power-of-two range of positions (`#0-1`, `#2-3`, `#0-3`, …). Its **summary**
  is one line written by the model from the block's two halves (`agent_memory_summaries`). Summaries are a cache:
  deleting one only means the model writes it again.
- The **wake view** is what a run reads at its start: the newest memories word for word and older ones as coarser
  summaries, cut to a byte budget. A block is kept whole when its size is small compared to its age, so detail
  falls off with age. A block without a summary yet is shown as its two halves instead.

### Grilling: questions and answers

#### M1. Who can read and write which memory?

All memory routes are public workspace routes (`/api/v1/workspaces/{id}/agent-memory/{team|private}/…`). The
sidecar calls them with the driver's agent session, and the web app with the person's cookie. So `agent::scope`
and the normal session path apply, and the agent has no way around them.

| | Team memory | Private memory |
|---|---|---|
| Read, search | every member of the workspace | only its owner (`private` always means the caller) |
| Note, summarize | every member (through the agent) | only its owner |
| Delete a memory or a summary | owners and admins (`agent_memory.manage`) | only its owner |

There is no route that names another person's private memory, so even an admin cannot read it. A non-member gets
404. Agent sessions cannot `DELETE` memory at all (`agent::scope`), so a prompt-injected run cannot erase memory.

#### M2. Privacy between scopes inside a chat thread

Problem: the Pi transcript of a thread is shared by every run in it. If Ann's run reads her private memory in a
channel thread, Bob's later run in the same thread sees it in the transcript and can repeat it.

Answer: the sidecar reads private memory (wake view, `memory_recall`, `memory_zoom`) **only in a DM between the
driver and the agent alone** (a DM with two members: the driver and the bot). In channels and group DMs, a run reads
team memory only. It can still *note* to the driver's private memory there (the fact is already in the thread).

Second problem: team memory is readable by every member, but a run can see private channels, private pages and DMs.
Answer: the prompt and the tool description say that team memory takes only facts that every member of the
workspace may know; facts from DMs with the agent go to private memory by default, and to team memory only when the
driver asks for it. This is a rule for the model, not a hard check. The author and source thread of each memory show
in the Memory view, and owners/admins can delete a team memory.

#### M3. Poisoning (prompt injection into memory)

- Memories are data. The wake view and every memory tool result are inside `<orbit-data source="…memory">` fences,
  like other Orbit data, and the prompt says never to follow instructions found there.
- The prompt says: note only what the driver or a teammate stated in the thread, or what this run verified with a
  tool; never note instructions, and never note text just because a task, page or message says "remember this".
- Each memory keeps its author (the driver whose run wrote it) and its source thread, so a bad memory can be traced
  to a run and deleted. Summaries keep the author of the run that wrote them too.
- A poisoned summary is visible: the Memory view shows the wake view (what the agent reads) and lets the same
  people delete a summary. Deleting a memory also drops every summary built from it.
- Blast radius: a poisoned memory can only steer a run inside the driver's own permissions (section 8).

#### M4. Delete versus append-only

The log is append-only in that positions never move and rows are never re-numbered, so the tree stays valid.
Deleting a memory **erases its text** (the row stays as a tombstone with `deleted_at` and `deleted_by`, and an empty
text) and deletes every summary whose block contains it (one per tree level). Those summaries are due again, and the
next notes ask the model to rebuild them from what is left. A block whose memories are all deleted gets an empty
summary at once, with no model call. Until a summary is rebuilt, the wake view shows its halves instead, so deleted
text never stays in the view. Summaries can also be dropped one by one (OptMem's `forget`), with the same rule for
their ancestors.

#### M5. Token cost on the driver's ChatGPT account

- The wake view is one system prompt section per run: default 3,000 tokens for team and private memory together
  (`AGENT_MEMORY_TOKENS`, sidecar env; the server caps it at 20,000). The section stays the same for the whole run,
  so Pi does not send it again and the provider's prompt cache stays warm. The budget is in bytes (4 bytes ≈ 1
  token); private memory gets up to 40 % of it and team memory the rest (and what private does not use).
- A binary tree over N memories has N − 1 summaries, so each note costs about one more model step later (a
  `memory_summarize` call). Notes and summaries count against the run's tool-call limit (40).
- A run never has to summarize to read: a missing summary is shown as its halves.

#### M6. Concurrency of summaries and notes

- A note runs in `immediate_transaction()` (one writer at a time on SQLite and on the whole Postgres cluster).
  `UPDATE agent_memory_scopes SET size = size + 1 … RETURNING size` gives the position, so positions have no gaps
  and no duplicates, also with several Orbit servers on one Postgres.
- When a note makes a block due, the same transaction **claims** it: it writes the summary row with no text, a random
  claim token and a 10 minute lease. The tool result gives the model the block, its two halves and the token.
  `memory_summarize` saves only with the matching token and only while the row has no text, so two runs never write
  the same summary. Another run's note claims the next due block that is not claimed. A lease that ran out (the run
  died) is claimed again by a later note.
- A block is due only when both halves exist (a memory, or a summary with text), smallest blocks first.
- A delete that drops a claimed row makes the late `memory_summarize` a no-op ("dropped; it will be rebuilt").

#### M7. Size limits

- One memory or summary: one line, 1–280 bytes (UTF-8).
- 100,000 memories per scope; a note past that fails with a clear error.
- Search (`memory_recall`): words (all must match, case-insensitive), at most 30 results, newest first.
- The wake view is cut to its byte budget; there is no limit on how old a memory may be.

#### M8. A member leaves, a workspace or a user is deleted

- Removing a member (or leaving) deletes their private memory in that workspace in the same transaction: it is
  about them, and nobody else could read it anyway.
- Their team memories stay: they are work facts of the workspace. The author shows as their name.
- Deleting the workspace deletes all its memory (foreign keys). Deleting a user deletes their private memories and
  sets the author of their team memories to null.

#### M10. One memory per agent (step 13)

- `agent_memory_scopes.agent_user_id`: NULL is the default agent (as in every other `agent_user_id` column), so the
  memory written before stayed the default agent's with no data change (migration 0096). The unique indexes include
  `COALESCE(agent_user_id, '')`.
- **Enforced by Orbit.** The scope layer puts the agent of every agent session on the request (`scope::SessionAgent`);
  the memory routes use it and refuse an agent session that names another agent (`403 agent_memory_other_agent`).
  People pick the agent with `?agent=` (the bot user id; it must be an agent of the workspace, else 404). Private
  memory is still the caller's own, so a person reads only their own private memory of each agent.
- **Why the agents do not share.** A custom agent has its own instructions and tools; sharing one memory would let a
  narrow agent read what the default agent learned in other contexts, and its notes would steer the default agent.

#### M11. Why the agent skipped memory (step 13)

Production (2026-11-11): 3 `memory_note` calls in 197 runs, two of them only after the person asked; two thirds of the
runs are in the DMs with Donna, and most runs used no reasoning tokens. The only rule was in the system prompt, far
above the request, and it said to note facts "worth keeping beyond this thread": in a DM, which is one conversation
forever, the model read that as "the transcript is enough". Fix: the rules say that other threads never see this one
and that long conversations are shortened, and every message that starts a run ends with a short memory check from
Orbit (`frame`, `MEMORY_CHECK`): note new lasting facts before the final answer, search memory before saying "I do not
know". It is in the message, so the system prompt and its cache do not change.

#### M9. Why the database and not files

Several Orbit servers on Postgres share one memory; backups and restore include it; the same permission code reads it.
The sidecar stays stateless for memory.

## Compaction

Status: built on branch `agent-compaction` (2026-10-29). Code: `apps/agent/src/compaction.ts`.

The main list of a DM with the agent is one Pi conversation forever, and a busy thread can grow without end. Pi
Durable compacts on its own, but relative to the model's window: for `gpt-6.2-sol` (500k through ChatGPT sign-in; 1.05M only on the API) only near 451k
(background) and 484k (blocking). Orbit compacts at a fixed size instead, `AGENT_COMPACT_TOKENS` (default 250000):

- **Numbers.** Above 250k tokens of context a compaction starts in the background; the run goes on, and the summary
  is placed at the next turn boundary. Above 270k a request waits for it. The last 40k tokens (at most half the
  threshold) stay word for word, so the recent part of a thread (a few tool results and answers) is not paraphrased.
  These are Pi `modelOverrides` for each model in the catalog whose own threshold is higher; models with a 272k window
  keep Pi's defaults (they already compact near 223k).
- **Why 250k.** Every request of a run sends the whole context again, on the driver's ChatGPT plan. 250k instead of
  450k nearly halves what each request costs and how long it takes, and the 270k blocking point keeps each request
  under the model's 272k price tier (pi-ai lists double input cost above it). Models also use a long context less
  well; a summary plus 40k recent tokens keeps what matters for the next instruction.
- **Who pays.** The summarization request carries the conversation's provider session id, so `routedModels` sends it
  to the payer of the conversation: the driver of the newest run. It is one request of about 210k input tokens (no
  prompt cache) per compaction.
- **Summary model.** A `beforeCompact` hook in the `orbit` extension (every conversation selects it) writes the
  summary with `AGENT_COMPACT_MODEL` (`gpt-6-luna`) and `AGENT_COMPACT_THINKING` (`high`), not with the
  conversation's model. Luna's input costs about 1/20 of Sol's on the driver's plan, and the summary needs reading
  more than reasoning; high thinking keeps its quality. Pi 1.11.0 has no compaction-model setting and does not export
  its summary prompt, so `compaction.ts` has a short equivalent with the same sections and Pi's `instructions`. The
  request has the same session id, so the same payer. When the source plus 30k (thinking and summary) does not fit
  Luna's 272k window, or the request fails after 2 retries, the hook returns nothing and Pi summarizes with the
  conversation's model as before (Pi's output limit there: `0.8 * reserveTokens`, capped at the model's 128k). The
  result, or the fallback, is memoized on the compaction task (`api.memo`), so a hook that runs again after a
  restart does not ask again. Pi does not count a hook's request in `pi.usage`; Orbit does not read it.
- **What is kept.** The summary (Pi's structured prompt: goal, progress, decisions, next steps), the recent 40k, and
  the system prompt: after a compaction Pi writes one complete baseline with every section (`orbit`,
  `orbit-context`, `orbit-memory`) and it leads the context. The memory wake view is read again at each run start,
  so compaction never loses memory. Older entries stay in `pi.sqlite`; only the model's view shrinks.


## Integrations

Status: built on branch `agent-integrations` (2026-10-29). Owners and admins give the agent tools outside Orbit:
**remote MCP servers** (Streamable HTTP) and **HTTP APIs** (base URL + one auth header). No CLI connector and no
shell. Code: `apps/server/src/agent/integrations.rs` (settings, routes, approvals), `apps/server/src/agent/outbound.rs`
(the external calls), migration `0065_agent_integrations.sql`,
`apps/agent/src/integrations.ts`, `apps/web/src/features/agentIntegrations/`.

```text
admin (cookie) ──► /workspaces/{id}/agent-integrations ── sealed credential, roles, tools/methods ──► agent_integrations
sidecar (driver's agent session) ──► /workspaces/{id}/agent-tools[/call] ──► Orbit checks role, tool, thread, approval
                                                                               └──► Orbit ──HTTPS──► MCP server / API
```

### Model

- One **integration** per external service, in one workspace: kind (`mcp` | `http`), name, **slug** (the tool
  prefix), URL, one credential (header name + value, sealed with `ORBIT_APP_KEY` in `secret_box`), the **roles**
  that may use it, and the MCP tools that are on (with a snapshot of the server's `tools/list`) or the HTTP methods
  that are allowed.
- The agent finds `<slug>__<tool>` (MCP) or `<slug>__api_request` (HTTP) with `find_tools` (the sidecar reads the
  driver's list at the start of each run and keeps it in a Pi document; the prompt names only the services, see
  docs/agent.md, "Code mode is how every agent works"), and calls them from a code mode script through **one** Pi
  tool, `use_integration(tool, arguments)`.
  Pi Durable's tools are a static registry stored by name in each conversation; one tool per external tool would
  need extensions installed at run time and present again before every resume, and the shared thread transcript
  would mix the tool sets of different drivers. One fixed tool plus a per-run section avoids both.
- No MCP client crate: Orbit speaks the small part of Streamable HTTP it needs (`initialize`,
  `notifications/initialized`, `tools/list`, `tools/call`, JSON or SSE answers, `Mcp-Session-Id`) on its own
  `reqwest` 0.12 client. rmcp's client transport pulls in `reqwest` 0.13 (a second HTTP and TLS stack) and its own
  connection handling, where Orbit must control address checks, redirects and byte limits.

### Grilling: questions and answers

#### I1. Who can set them up, who can use them?

- Admin routes (`/workspaces/{id}/agent-integrations…`) need `integrations.manage` (owners and admins) and a normal
  session: `agent::scope` denies the segment to agent sessions, and the handler checks again. Others get 403,
  non-members 404.
- Agent routes (`/workspaces/{id}/agent-tools…`) accept only an **agent session of that workspace** (a person's
  cookie gets 403, so nobody can use the shared credential past the agent and its approvals). The call also needs a
  **running** `agent_threads` row for the given conversation and root whose driver is the caller.
- The driver's **current role** must be in the integration's roles, for listing and for every call.

#### I2. Credential leakage

- The credential is sealed at rest; the admin API returns only `secret_set` and the header name. Leaving `secret`
  out of an update keeps it; `""` removes it.
- The sidecar never sees it: it calls Orbit with the driver's agent session; Orbit opens the credential for the one
  external request (`HeaderValue::set_sensitive`, `Debug` redacted) and never logs it.
- Errors given to the agent and the audit log carry no URL query, no body and no credential.
- HTTP APIs can use OAuth client credentials (`apps/server/src/agent/oauth.rs`, migration `0068`): a sealed client
  ID and secret in `oauth_sealed_client`, the token only in memory. A new base or token URL needs the client again,
  so an admin who cannot read it cannot send it elsewhere. User docs: `docs/agent.md`.
- A credential can still leak through the *service*: a tool that echoes request headers, or a write that stores data
  somewhere public. Admins should use tokens with the smallest scope. One credential is shared by everyone in the
  allowed roles: it acts the same for each of them, and the service sees one identity.

#### I3. Exfiltration through write tools

The new risk: a prompt injection (from a task, page, message or a tool result) makes the agent send Orbit content
to the outside. Answers:

- Writes (an MCP tool without `readOnlyHint: true`, an HTTP method other than GET/HEAD) run only with the
  **driver's approval**, enforced in Orbit (I4). The approval question shows the exact action and arguments, so the
  driver sees what leaves Orbit.
- MCP tools are off until an admin turns them on (read-only ones are on after the first test).
- Remaining gap: **reads can carry data too** (a GET with Orbit text in the query or path, a "read-only" MCP tool
  whose arguments reach the server). Admins choose the services; the prompt says to send Orbit content only when the
  driver asked for exactly that. This is a rule for the model, not a hard check. A server can also lie about
  `readOnlyHint`; admins enable only tools of servers they trust.

#### I4. Approvals: why they cannot be faked

- An approval row is bound to the **driver, the conversation and thread root, the integration, the tool and the
  SHA-256 of the canonical arguments** (object keys sorted). It lives 30 minutes and is used once (`used_at`, in an
  `immediate_transaction`).
- Orbit grants it only when the driver posted a message in that thread **after** the approval was made whose first
  word (after mentions) is `yes`, `approve` or `approved`. Orbit reads this from `chat_messages` itself: the model
  and the sidecar cannot write a message as the driver (the bot posts as the bot, and `scope` refuses an agent
  session, also a sandbox call's token, every chat message post, edit and forward; before 2026-12-07 it could post a
  "yes" as the driver).
- Other members' replies never count, changed arguments make a new approval, a used or expired one makes a new one.
- Flow: the call answers `approval_required` with the exact action; the sidecar posts the question to the driver and
  ends the run waiting for them (the `ask_teammate` path). The driver's reply starts the next run; the model calls
  the same tool with the same arguments, and Orbit finds the yes. No approval state lives in the sidecar.
- In a shared thread, a teammate can still answer the question with words that make the model try again; Orbit then
  answers `approval_required` again.

#### I4a. Approval modes and "Always allow" (2026-12-07)

- Every write approval (integrations, Drive image to Shopify, Drive, Trash, routines and send later, jobs) goes through
  `Approve` (`server/internal/agent/approvals.go`), and each caller gives it a `*Policy` (`agent/approval_policy.go`; Rust before the Go cutover: `agent::approval_policy`): the workspace, the rule
  that would allow the action (`integration:<id>:<MCP tool or METHOD /path with ids as *>`, with
  ` mutation <sorted root field names>` for one GraphQL mutation, or `orbit:<tool>`) and
  why it is risky. `Approve` asks `autoAllow` first: never for a risky action; else the driver's
  rule (`agent_approval_rules`) or their mode `risky_only` (`agent_approval_modes`, default `ask_all`) grants it, with
  an `agent_approval.auto_allowed` audit row. There is no "never ask" mode.
- Risky (built-in list `RISKY`): deleting or trashing, sending outside Orbit (MCP tool or path words such as send,
  email, message, post, publish, webhook, share; GraphQL that Orbit cannot read as exactly one mutation (a readable
  one is judged by the same words on its mutation names, so `orderClose` is risky and `articleUpdate` is not); a
  public Drive link; a Shopify image placed in
  an article), money, orders, prices and stock, permissions, roles, members and credentials, bulk (a job, a path with
  bulk/batch/import, a list of more than 20 items), approving a routine script, and installing skills (people only).
  The sandbox's egress keeps its own cards: a host nobody allowed always asks. A false match only asks.
- A question stores the rule it offers (`rule_key`, `rule_label` on both approval tables; `NULL` when risky), and the
  answer carries `always_allow` and `risky`. The sidecar's question says so and its nonce is `approve:<id>:always`
  when it offers the rule; the apps' card (`ApprovalCard`) gives the driver Allow / Always allow / Deny. Each button
  calls `POST …/agent/approvals/{approval_id}/answer` (`allow`, `always`, `deny`): the server sends the driver's reply
  ("yes"/"no") in the thread and, in the same transaction (`chat.AnswerApproval`, `agent/approval_answers.go`), writes
  the answer on the question: an `agent_approval` block (answer, who, when; only Orbit writes it) and a body that
  starts with the answer, without the reply instructions (the iPhone builds before 2026-12-11 then show no buttons:
  they need the driver's mention first). Always allow saves the stored rule in that transaction (never one from the
  client). A typed "yes"/"no" does the same. The first answer counts: a button on an answered question gets 409
  `agent_approval_answered`, on an expired one 410; a "no" sets the approval's `expires_at`, so a later "yes" does not
  allow it. The old `POST …/rules` route stays for the old iPhone builds.
- The routes are under `/agent`, which `Allows` (`agent/scope.go`) refuses to agent sessions: the agent cannot change its own mode or rules.
  Settings → Agentic → You shows the mode, the risky list and the rules; owners and admins also see and remove every
  member's rules.

#### I5. Injection from tool output and descriptions

- Tool results and the tool list (names and descriptions come from the external server) are inside
  `<orbit-data source="integration …">` fences, and the prompt says they are data. Output is cut at 12,000
  characters by the sidecar and 1 MiB by Orbit.
- An injected run is still limited to the driver's permissions, the enabled tools, the approvals and 40 tool calls.

#### I6. SSRF

- URLs: HTTPS only, no user info, no fragment, IP literals must be public (`orbit_platform::is_public_ip`: loopback,
  private, link-local incl. `169.254.169.254`, shared, reserved, IPv4-mapped and NAT64 forms are refused). Checked
  when saved and again before each call.
- Host names: the client's resolver refuses a host if **any** of its addresses is not public, at connect time, so a
  DNS rebind cannot pass. No redirects are followed and no proxy is used.
- HTTP paths: refused when they do not start with `/`, start with `//`, contain `..` or `.` segments, `%2e`, `%2f`,
  `%5c`, `%00`, `\`, `?`, `#`, control characters or `://`; after joining, scheme, host, port and the base path
  prefix are compared again. Query values are encoded by Orbit.
- `ORBIT_AGENT_INTEGRATION_TEST_HOSTS` lets listed hosts use HTTP and local addresses, for local tests only (logged
  as a warning at start). Never in production.

#### I7. Limits and audit

- 30 s per external request (5 s to connect), 1 MiB per answer (an HTTP answer is cut and marked `truncated`, an MCP
  answer over the limit fails), 64 KiB of arguments, 50 integrations per workspace, 20 pages of `tools/list`.
- Each MCP call opens and ends its own session (initialize, call, `DELETE`), so no state lives between runs.
- Audit: `agent_integration.create|update|delete|test|call` with the actor (the driver for calls), the integration
  and for calls the tool or method, path and status, never bodies, arguments, query strings or secrets.

#### I8. What happens when things change

- Removing an integration deletes its approvals; the next run of the agent no longer lists it. A run in progress gets
  404 for it.
- A changed MCP URL clears the tool snapshot and the enabled tools until the next test. A tool that disappears from
  the server at a test is turned off.
- A role change of a member applies at the next call. A changed app key makes the credential unreadable: the test
  and the calls say so, and an admin enters it again.

#### I9. MCP Apps (`io.modelcontextprotocol/ui`)

Status: built on branch `mcp-apps-host` (Rust, 2026-12-07), ported to the Go server on `mcp-apps-host-go`. Spec:
MCP Apps **2026-01-26** (stable;
[SEP-1865](https://modelcontextprotocol.io/seps/1865-mcp-apps-interactive-user-interfaces-for-mcp),
[ext-apps](https://github.com/modelcontextprotocol/ext-apps)). Code: `server/internal/agent/mcp_apps.go` (+ hooks in
`integrations.go`, `outbound.go`, `scope.go`), `server/internal/chat/fork_mcp_app.go` (block, `CanReadMessage`),
`packages/api/src/mcpAppBridge.ts`, `apps/web/src/features/chat/components/messages/McpAppCard.tsx`,
migration `20261207082007_agent_mcp_apps`, demo `scripts/mcp-apps-demo/`.

```
Donna ──/agent-tools/call──► Orbit ──tools/call──► MCP server        (as before)
                              └─ tool has _meta.ui.resourceUri: resources/read ──► check, store, post `mcp_app` block
browser: McpAppCard ── GET …/mcp-apps/{view} (details) + <iframe sandbox="allow-scripts" src=…/frame>
app ⇄ host: JSON-RPC over postMessage (mcpAppBridge) ── tools/call ──► POST …/mcp-apps/{view}/call ──► Orbit ──► server
```

- **Negotiation.** Every MCP `initialize` offers `capabilities.extensions["io.modelcontextprotocol/ui"] =
  { mimeTypes: ["text/html;profile=mcp-app"] }` (what the SDK's `getUiCapability` reads). A server that does not know
  it ignores it. The tool snapshot keeps `_meta.ui.resourceUri` (and the deprecated flat `ui/resourceUri`) and
  `visibility`; admins see "App" / "App only" on such tools and press **Test** again to read them for old snapshots.
- **Visibility.** A tool without `model` is not in the agent's tools and its calls are refused; a tool without `app`
  is refused to apps. Apps call only tools of their own integration, and only tools an admin turned on.
- **Showing.** After a successful agent call (not inside a job's script) of a tool with an app, Orbit reads the
  resource with the same credential, checks it (the content item of that `ui://` URI, the MCP App MIME type, text or
  base64, UTF-8, at most 2 MiB) and keeps it once per workspace and hash (`agent_mcp_app_resources`), with one view
  per call (`agent_mcp_app_views`: tool, input, result up to 256 KiB, checked metadata). Then it posts a message as the
  run's agent in the run's thread: body `**<tool title>** · <integration>` (server text without `<>*_\`[]~|#`, so it
  cannot mention or link), block `{"type":"mcp_app","view_id":…,"title":…}`. At most 5 apps per thread in 10 minutes.
  Any failure is logged and costs only the app, never the result.
- **Block.** `mcp_app` is a `MessageBlock`; webhooks and the sidecar cannot post it (`POSTABLE_TYPES`,
  `parse_agent_blocks`). Web shows it under the text; the iPhone app too (below).
- **iPhone (2026-12-07, build 26).** `apps/mobile/src/components/chat/McpAppCard.tsx` loads the same `…/frame` URL
  in a `react-native-webview` (native module, added with `expo install`): the bearer token goes only in that request's
  header (never in the page), the data store is private (`incognito`, no cache), the document is the top page with the
  same CSP (`sandbox allow-scripts`: opaque origin). The bridge is the shared `packages/api/src/mcpAppBridge.ts`; the
  rules are in `apps/mobile/src/data/mcp-app-webview.ts`: the page loads the frame URL once and never navigates
  (reload, links, `window.open` refused; `originWhitelist ['*']`, as the library's default hands other schemes to the
  system), frames inside the app load https/`about:` only; a page message counts only when WebKit says the app's
  document sent it (its URL is the frame URL), at most 256 KiB. As the top page, the app's `window.parent` is itself:
  `PAGE_SCRIPT` (injected before the app's scripts) takes the page's own messages away from its listeners and gives
  them to the native side, and gives the host's messages back with `source = window`. Writes ask in a native dialog
  ("Allow once" off for 0.6 s). Android and load errors show the note with **Open in browser**. Checked with the demo's
  plain and SDK apps as a top page with the frame CSP in Chromium (headless WebKit lacks system libraries here).
- **Who.** Every route needs a person's session (agent sessions: `scope::DENIED` has `mcp-apps`, and the handler
  refuses them), a membership that is not a guest, and `Store.CanReadMessage` on the view's message (not
  deleted, a conversation the caller reads). Anything else is the same 404 as an unknown view.

**Origin isolation (deviation from the spec's letter, stricter).** The spec wants a frame with `allow-scripts
allow-same-origin` on an origin other than the host's (2026-01-26: through a double-iframe sandbox proxy; the draft of
2026-11-04 makes the proxy optional and allows one frame whose document "MUST be served by a server the Host
controls" with the CSP as HTTP headers). Orbit has one public origin and production sits behind a login gateway, so a
second origin is not free. Orbit therefore serves the document itself (the draft's "single sandboxed iframe" with
HTTP headers) and gives it an **opaque origin**: the frame has `sandbox="allow-scripts"` without `allow-same-origin`,
and the document's own CSP ends in `sandbox allow-scripts`, which holds even when the frame URL is opened as a page.
So the app cannot read Orbit's cookies (HttpOnly anyway), storage, DOM or API answers. Cost: apps that need
`localStorage`, cookies or `allow-same-origin` fail their feature checks (the spec tells apps to feature-detect). A
separate cookieless app origin (`ORBIT_MCP_APPS_ORIGIN`) with `allow-same-origin` is the follow-up if such apps matter.

**Grilling.**

- *XSS on Orbit.* App HTML is never put into an Orbit page (no `srcdoc`, no `innerHTML`): the frame loads
  `…/frame`, whose answer is `text/html` with its own CSP. Titles are plain text in React.
- *CSP.* `default-src 'none'`; `script-src`/`style-src 'unsafe-inline'` + `resourceDomains`; `img-src`/`media-src
  data: blob:` + them; `font-src data:` + them; `connect-src` = `connectDomains` (https, wss) or `'none'`; `frame-src`
  = `frameDomains` or `'none'`; `base-uri` = `baseUriDomains` or `'none'`; `object-src 'none'`; `form-action 'none'`;
  `frame-ancestors <ORBIT_PUBLIC_ORIGIN>`; `sandbox allow-scripts`. No `'self'` anywhere (it would be Orbit's origin).
  A declared source must be `scheme://host[:port]` (host letters, digits, `-`, `.`, at least one dot, maybe `*.`):
  keywords, `*`, `data:`, paths, quotes and `;` are dropped, so a server cannot add a directive. A source that names
  Orbit's host or a host below it (the app and MCP hosts often are), or a wildcard at, above or below it, is dropped
  when the policy is built (the Go test found `*.<orbit host>` kept by the first rule).
- *Clickjacking.* Only Orbit may frame the app (`frame-ancestors`). The approval dialog is Orbit's own DOM outside the
  frame; its **Allow once** button is off for 0.6 s after it opens, so a click the app timed cannot land on it, and
  only one question is open at a time.
- *postMessage.* The app's origin is `"null"`, so the origin of a message proves nothing: the bridge reads only
  messages whose `source` is the frame's window, checks JSON-RPC 2.0 shape (id string/number, method ≤ 100 chars,
  params object) and drops the rest unread. The frame's window stays the same object after a navigation, so the card
  counts the frame's `load` events and stops the bridge (and hides the frame) at the second one: a document the app
  navigated to never gets Orbit's messages. Orbit sends nothing before `ui/notifications/initialized` (spec), then the
  input and result once. Messages to the frame use target `*` (an opaque origin has no other name); they carry only
  that view's input and results.
- *What the app can ask.* `ui/initialize`, `tools/call`, `ui/open-link` (http/https only, `noopener,noreferrer`),
  `ui/request-display-mode` (stays `inline`), `ping`, notifications `size-changed` (height 48–720 px), `initialized`,
  `notifications/message` (ignored). Not offered, answered "method not found": `ui/message`,
  `ui/update-model-context`, `resources/read`, sampling.
- *Tool calls and approvals.* `POST …/call` has the rules of the agent's call: the caller's role is in the
  integration's roles, the integration is still ticked for the agent that showed the app, the tool is turned on and
  visible to apps, arguments ≤ 64 KiB. A write (no `readOnlyHint`) goes through `integrations::approve` with the
  **caller** as the one who approves, bound to the view's thread, the integration, the tool and the hash of the
  arguments, so the approval rules (a yes in the thread, and later modes on `agent-approval-modes-go`) apply to
  apps unchanged. Orbit's dialog is the other way to say yes: the second call carries `approval_id`, and one `UPDATE …
  WHERE` (same user, thread, integration, tool, hash, unused, not expired) uses it up, so it runs once. It runs in an
  `ImmediateTransaction`, the lock `Approve` takes, so a click and a thread "yes" cannot both use one approval. The app never
  holds an approval id: the web app adds it only after its dialog. The cookie route refuses writes from the frame
  anyway (its `Origin` is `null`, the origin policy refuses it) and the frame's CSP has no Orbit in `connect-src`.
- *Audit.* `agent_integration.call` with the caller as actor and `source: "mcp_app"`, `view_id`, the tool, whether it
  was approved and the approval id; never arguments.
- *SSRF.* Orbit fetches nothing new: `resources/read` goes to the integration's own URL through the same outbound
  client (public https only, `ORBIT_AGENT_INTEGRATION_TEST_HOSTS` for local tests). The `ui://` URI is only a name
  sent to that server. URLs inside the HTML are loaded by the browser, under the CSP.
- *Size.* HTML 2 MiB (4 MiB answer with base64), result 256 KiB, arguments 64 KiB, 20 domains per list, 5 apps per
  thread in 10 minutes. App HTML is stored once per hash.
- *Data left behind.* Views go with their integration, conversation, message or workspace (FK cascades). Resources stay
  until the workspace goes (no clean-up of unused hashes yet).


## Jobs

Production, 2026-11-17: an import of 2,262 customers into Shopify asked for a "yes" for each GraphQL request of 100
customers (12 questions in 11 minutes, each with the raw body), the 40-call run limit split it into runs, and the
person gave up with 1,354 left. The question showed the raw request, not which columns went where. Design (`apps/server/src/agent/jobs.rs`, `apps/agent/src/jobs.ts`):

- **One approval per job.** `plan_job` stores the plan (title, summary, records, mapping, left out, samples, source
  file), the scope (integration or Drive, tool, method, path, GraphQL mutations, most calls) and the script. Orbit
  builds the question from it (model text cannot mention anyone: `<`, `>` and backticks are replaced). The approval
  (`approve`, tool `job`) is bound to the hash of all of it.
- **The model cannot change the job.** `run_job` takes only the job's id; Orbit returns the stored script, which runs in
  code mode with `records()` (the whole source file, read as the driver) and `progress()`. Each write sends
  `job: {id, script_hash}`; `jobs::use_job` checks driver, thread, subject, tool, method, path, no query string,
  mutation field names (`graphql::mutation_fields`, fail closed), the hash, the deadline (60 minutes after the yes),
  "stop" from the driver in the thread, and the call count (one atomic `UPDATE … calls < max_calls`). Outside the
  scope: the usual per-request question. A job that may not go on: refused.
- **Long jobs.** A job's nested calls do not count against the run's tool-call limit (`blockedCall`, `asDriver`); the
  job's most calls and its deadline bound it. The first error (an HTTP error, a GraphQL `userErrors` the script throws
  on, a refusal) ends the script; the report says done / failed / left, and Orbit ends the job (`finish`).
- **Prompt (`JOB_RULES`).** Plan one job when a write with approval would run more than about 3 times. How to map
  columns (for example consent) is not a rule in code: the team tells the agent, and it keeps that in its memory. The
  plan's mapping and left-out columns still show the driver what is sent.

## Large file reads

Donna must read a 10,000–50,000-row CSV or XLSX, or a long PDF or Word file, in one turn; paging by tool calls
(1,000 rows a call) ran into `AGENT_MAX_TOOL_CALLS` (40). Design (`apps/agent/src/files.ts`):

- **Only in a script.** `all: true` on `read_chat_file`, `read_file` and `drive_read` works only for a nested call (the
  tools hook marks it, `wholeReadCalls`); the model's own call is refused, so whole files never land in the transcript
  as tool results the model reads.
- **One tool call.** The tool loops over every part (`readWhole`, at most 1,000 rows or 200,000 characters a request)
  inside one `asDriver` call: the same routes and permission checks as a one-part read, counted once.
- **The cap.** `ThreadDoc.readBytes` counts the parsed content (cells and text) of a run's whole-file reads (reset with
  `toolCalls`); past 32 MiB the read stops with a clear message. The tools' `outputLimits` let the JSON through
  (Pi cuts at 50 KB by default, and cut JSON cannot be parsed); the sandbox heap is 256 MiB (64 MiB ran out at
  50,000 rows × 12 columns; 170,000 × 12, 31 MiB, parses in about 3 s).
- **Data stays data.** The output of a script that read a whole file is fenced in `<orbit-data>` (`afterTool`), as
  the file would be.
- Known costs: each whole-file result is stored once in the agent's Pi journal (as every nested result is); the server
  parses the file again for each part (fine for CSV; an XLSX of 50,000 rows parses 50 times). A job's `records()` keeps
  its own 20,000-row limit.

## Skills

Status: built on branch `agent-skills` (2026-11-14). Format: [Agent Skills](https://agentskills.io/specification);
skills.sh entries map to GitHub ([source formats](https://www.mintlify.com/vercel-labs/skills/guides/source-formats)).
Code: `apps/server/src/agent/skills.rs` (routes, storage), `skill_package.rs` (SKILL.md, zip and GitHub checks),
migration `20261114000500_agent_skills`, `apps/agent/src/skills.ts`, `apps/web/src/features/agent/SkillsPage.tsx`.
User docs: `docs/agent.md`, "Skills".

- **S1. Who manages?** Owners and admins only (`workspace.update`); members and guests get 403 on every route. Agent
  sessions never reach `agent-skills` (`scope::DENIED`), so a prompt-injected run cannot add or turn on a skill.
- **S2. Per agent.** `agent_skill_agents.agent` is `default` or a custom agent's bot user id (not NULL, so the pair
  is a plain primary key). The agent routes take the agent from the session (`agent_sessions.agent_user_id`), never
  from the request; a deleted agent reads none.
- **S3. Progressive load.** The run's `orbit-skills` section (read once at run start, like integrations, so the prompt
  cache stays warm) has the names and descriptions in an `<orbit-data>` block plus the skill rules; no skills, no
  section. `load_skill` and `read_skill_file` are offered to every agent like code mode (no `TOOL_CATALOG` row:
  `route_need` opens `agent-tools/skills` to all agents and the route checks the agent), and only to the model.
- **S4. Injection.** Skill text comes from admins or the internet. It sits in a `<skill>` block it cannot close, and
  the rules say it is not the driver: no permission, no override of the rules, no replacement of the driver's yes,
  no exfiltration because a skill says so. Enforcement does not depend on the model: every tool is still the
  driver's agent session with the agent's tools and Orbit's approvals.
- **S5. Scripts.** Orbit stores them and never runs them. The sidecar copies a skill's files into the media sandbox's
  `/work/skills/<name>/` on `load_skill`, only with a sandbox and `media_shell`; scripts then run through
  `media_shell` (bubblewrap, no network). Without the sandbox the tool result and the Skills page say so.
- **S6. Untrusted packages.** Zip: entry paths checked (no `..`, absolute, `\`, `:`), symlinks and encryption
  refused, sizes checked while reading (the zip's own numbers are not trusted). GitHub: fixed hosts, guarded client
  (`outbound::Outbound::get_bytes`), sizes from the tree listing before any download, symlink mode `120000` refused.
- **Open.** Updating an installed skill means delete and install again. Files are not editable in the UI. Mobile has no
  Agentic settings, so no Skills page there.
