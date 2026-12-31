# Project VMs (code workspaces)

Status: design 2026-12-31, approved feature (David). Build in steps; ship dark (off until the exe.dev key exists).

## Goal

A GitHub repository that is connected to an Orbit project (the existing GitHub project connection) can get its own
exe.dev **standalone VM** for code work. Agents (Donna, Nora, external agents with the `code` power) give a brief; a
coding agent on the VM edits, runs tests and commits; Orbit opens a pull request on a **new branch**. Merge stays a
human action (the existing pull request merge with its approval). This VM keeps no project code or worktrees.

## Sources (read 2026-12-31)

- exe.dev: [docs](https://exe.dev/docs.md), [API](https://exe.dev/docs/api.md),
  [HTTPS API](https://exe.dev/docs/https-api.md), [run on VM](https://exe.dev/docs/https-api-run-on-vm.md),
  [standalone VMs](https://exe.dev/docs/standalone-vms.md), [customization](https://exe.dev/docs/customization.md),
  [billing usage](https://exe.dev/docs/billing/usage.md), [new VM size](https://exe.dev/docs/new-vm-size.md),
  [coding agents on exeuntu](https://exe.dev/docs/upgrade-codex.md).
- Claude Code: [headless](https://code.claude.com/docs/en/headless.md),
  [gateway protocol](https://code.claude.com/docs/en/llm-gateway-protocol.md),
  [CLI flags](https://code.claude.com/docs/en/cli-reference.md),
  [permission modes](https://code.claude.com/docs/en/permission-modes.md).

## exe.dev facts that the design uses (documented only)

- API: `POST https://exe.dev/exec`, `Authorization: Bearer <token>`, body = the command. 64 KB body limit. Most
  commands 30 s; `new` 9 min; `ssh` no limit (stops when the client disconnects). Errors: JSON `{error, code,
  trace_id}`; 401/403/422/429/504; `host_busy` → wait and retry.
- `ssh <vm> <cmd>` runs a command on the VM. With `Accept: application/x-ndjson` the answer is lines
  `{"stdout": b64}`, `{"stderr": b64}`, then `{"exit_code": n}` (or `{"error": …}`); blank lines every 30 s.
  Two quoting layers (lobby lexer, then the VM shell). Detach with `setsid nohup … &`.
- Token: `ssh exe.dev ssh-key generate-api-key --label=… --cmds=… --tag=TAG --exp=…`. `--tag` limits the token to
  VMs with that tag, and VMs it creates get the tag. So Orbit's key **cannot touch any other VM** (not this one).
- Standalone: `new --standalone --name=N --tag=T` (`--cpu`, `--memory` flags of `new`, see new-vm-size). $0.105 per
  2 vCPU / 4 GiB unit-hour, by the second. `pause` stops compute billing (disk stays and counts in the disk
  allowance); `resume`; `rm` ends billing. The exeuntu image has `claude`, `codex` and `pi` installed.
- Egress default `all`. `integrations` egress would block GitHub, npm and Go proxies; not used in v1 (see Risks).

## Decisions

### D1. Orbit drives the VM; the VM calls Orbit only for model calls

Orbit runs every step through `/exec` (`ssh <vm> 'echo <base64 script> | base64 -d | bash'`: base64 is safe in
both quoting layers). Long work is detached (`setsid nohup`), and Orbit polls a state file. So a deploy or restart
of Orbit does not stop a task, and the VM needs no Orbit callback route except the model proxy. No `--setup-script`:
Orbit provisions the VM itself after `new` (idempotent, with a runner version, so a new runner reaches old VMs).

### D2. Coding agent: Claude Code CLI, headless, through Orbit's Anthropic proxy

`claude --bare -p <brief> --output-format json --dangerously-skip-permissions --max-budget-usd N --model M` as an
unprivileged user `coder`. Reasons:

- It is on the exeuntu image, it is the most robust headless coder, and `--bare` skips the repository's hooks,
  `.mcp.json`, skills and CLAUDE.md auto-loading (a repository cannot run hooks or add MCP servers).
- Model access without secrets: Orbit already has an Anthropic Messages proxy with the workspace key, the model
  price list, per-person usage and the monthly budget (`agent/model_access.go`). Claude Code needs only
  `/v1/messages` behind `ANTHROPIC_BASE_URL` (count_tokens is optional). The VM gets
  `ANTHROPIC_AUTH_TOKEN=orbit-code.<random>`: one task, hashed in Orbit, valid only while that task runs, at most
  the task's time limit. The workspace key never leaves Orbit.
- Codex CLI with the person's ChatGPT subscription was the other choice. It would need a second proxy to the
  ChatGPT backend with the person's OAuth token, for a feature that the workspace turns on. Not in v1.
- So code tasks are paid by the **workspace Anthropic key** (Settings → Agents → Models & billing), whoever asks.
  Without a workspace key, `code_task` refuses with that reason.

### D3. GitHub: the write token never goes to the VM

- Clone and fetch: Orbit mints a GitHub App installation token for **one repository** with `contents: read`
  (`POST /app/installations/{id}/access_tokens` with `repositories` and `permissions`), passes it to the VM for
  the fetch only (a git credential helper reads a 0600 file of the runner user; the file is deleted after the
  fetch; `coder` cannot read it).
- Commit, branch and pull request: after the coding agent ends, the runner makes a manifest of changed files (path,
  mode, deleted, base64 content; caps 300 files, 20 MB). Orbit reads it, then mints a token with
  `contents: write, pull_requests: write` for that one repository and creates blobs, a tree on the base commit,
  a commit, the ref `refs/heads/orbit/<slug>-<id>` (create only: GitHub refuses an existing ref) and the pull
  request. Orbit refuses a branch name that is the default branch or not under `orbit/`. Commits made through the
  App API show as the App (verified).
- So the branch-only rule is Orbit code, not a promise of the coding agent. A prompt-injected agent cannot push
  to `main`: it never has a write token.
- `repo_read_file` and `repo_search` use the GitHub API from Orbit (contents and code search, a read token for
  that repository). They need no VM and cost nothing.

### D4. Isolation

- One VM per project, tag `orbit-code`, name `orbit-<12 hex of the project id>`. Nothing of Orbit on it: no
  database, no app key, no other project's code, no exe.dev key, no GitHub write token.
- On the VM: user `exedev` (Orbit's ssh user, sudo) runs the runner; the coding agent runs as `coder` (no sudo)
  in `/home/coder/repo`. Read token and runner state are in `/var/lib/orbit-code` (0700 exedev). The model token is
  in the coding agent's environment only (it needs it).
- Brief and repository content are DATA: the coding agent has no Orbit tools. Its only way back is the files it
  changes and its final text; Orbit shows the final text in the task card as untrusted text.
- The VM reaches Orbit only through the model proxy route (`/api/v1/code-vm/anthropic/v1/messages`), on
  `ORBIT_PUBLIC_APP_URL` when set (production: the app gateway; the main origin is behind the exe.dev login), else
  `ORBIT_PUBLIC_ORIGIN`. The route accepts only a live task token.

### D5. Who may do what

- Installation admin: Admin → Code workspaces (exe.dev key, encrypted with the app key like other secrets; on/off;
  VM size; idle minutes; monthly cap per workspace; task time limit).
- Workspace owner/admin (`IntegrationsManage`): turn on "Code workspace (own VM)" on a project that has a GitHub
  connection; turn it off (confirmation: the VM is deleted). Disconnecting GitHub deletes the VM too.
- Start a task: a member (not a guest) who can see the project (`access.UserSeesProjectSQL`), through an agent
  run they drive. The project id from the agent is checked in the driver's workspace (IDOR). An agent the person
  may not use is refused as everywhere (`may_use`).
- Approval: `code_task` goes through `agent.Approve` with rule key `code_task` and the risky reason "sends outside
  Orbit" (it pushes a branch and opens a pull request on GitHub). So `risky_only` asks, and "Always allow (risky)"
  is per agent as for other risky tools. `code_task_cancel` and the read tools ask nothing.
- External agents: a new card power `code` (off by default) gives `code_task`, `code_task_status`,
  `code_task_cancel`, `repo_read_file`, `repo_search`, acting for the event author like the other powers.

### D6. Cost guard

- VM compute: Orbit meters the seconds each VM runs (from `running_since`) at the size's unit price
  ($0.105 × units per hour) into `code_vm_usage (workspace_id, month)`.
- Monthly cap per workspace (default $20): at the cap, new tasks are refused and running VMs are paused. A task
  that runs when the cap is reached is stopped.
- Idle pause: a VM with no task for `idle_minutes` (default 15) is paused. Paused cost: disk only (in the plan's
  allowance).
- Model cost of a task: the workspace model budget (existing), plus a per-task `--max-budget-usd` (default $5).
- Models & billing shows "Code workspaces: $x this month (VM) of the $cap cap" and each project's VM hours.

## Data (one migration, SQLite + Postgres)

- `code_vm_settings` (id = 1): enabled, api_key_encrypted, cpu, memory_gb, idle_minutes, monthly_cap_cents,
  task_minutes, updated_at.
- `code_projects` (project_id PK, workspace_id): enabled, setup_script (optional, run once as root after clone
  and when it changes), vm_name, vm_status (`none|creating|running|paused|deleting|failed`), runner_version,
  last_active_at, running_since, vm_error, updated_at, updated_by.
- `code_tasks`: id, workspace_id, project_id, requested_by, agent_user_id, conversation_id, root_message_id,
  message_id (the card), brief, status (`queued|starting|preparing|running|publishing|done|failed|cancelled`),
  branch, base_sha, pr_number, pr_url, result_text, files_changed, additions, deletions, error,
  model_token_hash, model_token_expires_at, model_cost_micros, next_step_at, started_at, finished_at,
  created_at, updated_at. One active task per project (a second waits in `queued`).
- `code_vm_usage` (workspace_id, month): seconds, cost_micros.

## Flow

1. Agent → `code_task {project_id, brief}` → `/agent-tools/code` (agent package) → checks (D5) → approval →
   `codevm.Service.Start` inserts the task (`queued`) and posts the task card in the thread (as the agent, no
   notify). Answer: task id; the agent says "started".
2. The `code-vms` service (one loop, every 10 s, `TrySingleton`; reads before it writes; transient errors retry
   next round) moves each due task one step; network calls are outside write transactions:
   - `starting`: VM `none` → `new`; `paused` → `resume`; then provision if `runner_version` is old.
   - `preparing`: mint read token → `runner prepare` (clone or fetch, clean checkout of the default branch at its
     head, setup script if new) → base sha.
   - `running`: mint model token → `runner start` (detached) → poll `runner status` each step; time limit →
     `runner cancel`.
   - `publishing`: `runner manifest` → GitHub blobs/tree/commit/ref/pull request → `done`; no changes → `done` with
     "no changes".
   - Each change edits the card (`message.updated`) and the last one notifies; the asking agent gets a follow-up
     input in the thread with the result (it tells the person), and `code_task_status` reads it any time.
3. Idle VMs pause; disabled or disconnected projects' VMs are deleted (`rm`), and their tasks are cancelled.

## Runner (on the VM, installed by Orbit)

`/opt/orbit-code/runner` (bash), commands: `prepare <task>`, `start <task>`, `status <task>`, `cancel <task>`,
`manifest <task>`. Inputs come as files that Orbit writes in the same command (brief, tokens). Output of `status`:
`{"state": "running|done|failed", "exit_code", "result", "cost_usd", "tests"}` (from Claude Code's JSON).
The prompt asks the agent to make the change, run the project's tests, not to commit, push or touch git remotes,
and to end with a short summary and the test result.

## Tools (sidecar, `apps/agent/src/code.ts`)

`code_task(project_id, brief)`, `code_task_status(task_id)`, `code_task_cancel(task_id)`,
`repo_read_file(project_id, path, ref?)`, `repo_search(project_id, query)`, plus `ToolCatalog` rows and `routeNeed`
for `/agent-tools/code`. `list_projects` already gives project ids; the code tools say which projects have a code
workspace.

## UI

- Web: Admin → Code workspaces (key, switch, limits, all VMs with state and cost). Project settings → GitHub:
  "Code workspace (own VM)" switch (owners/admins, confirmation to turn off), status (off/running/paused), last
  task, VM cost this month. Chat: task card (running → pull request link, files, +/−, tests).
- iPhone (next build): read-only status in project settings; the card is a normal message body, so the installed
  build already shows its text.

## Risks and limits

- Egress `all`: a prompt-injected coding agent can send the repository's code (already on that VM) and the model
  token (one task, the workspace budget, the per-task cap) to the internet. No other secret is on the VM. Later:
  `--egress=integrations` with exe.dev's GitHub integration and a package-mirror integration.
- The task brief and the coding agent's final text pass through exe.dev's `/exec` (TLS). The read token passes
  there too (one repository, read only, 1 hour).
- Exact flags of `new` (`--cpu`, `--memory` format) are checked with `new --help` on the first real run.

## Build steps (each one deployable, dark)

1. Schema, settings, exe.dev client (+ fake), Admin route, project toggle route, VM lifecycle loop (create,
   provision, pause, delete), metering and cap. Tests with the fake.
2. Tasks: GitHub token minting (scoped), runner, model proxy route, publish (Git Data API), card, follow-up.
   Tests with the fake exe.dev and fake GitHub.
3. Agent tools: `/agent-tools/code`, sidecar tools, catalog, approvals, external power `code`.
4. Web UI (Admin, project settings, card) and iPhone read-only status.
5. Merge, deploy dark; real end-to-end on a test repository only after the key exists and the coordinator says yes.
