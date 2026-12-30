# Team agent

Orbit has an optional AI agent that every member can use from chat. Mention it (**@Orbit Agent** until an admin
renames it) in a channel, a thread or a DM with it, and it does the work with Orbit's own tools (tasks, projects,
comments, Docs pages, chat messages). It answers in the thread and shows its progress while it works. Design and its
reasons: `.ai/agent-design.md`.

## What it can and cannot do

- It acts **as the person who gives the instruction** (the driver), with that person's permissions in one workspace.
  Anything that person cannot do, the agent cannot do either.
- It has **no shell, no file system and no delete tool**. Its only way to the internet is the **agent tools** that
  workspace owners and admins set up (see below). Its own routes never reach accounts, API tokens, members,
  invitations, integrations, agent tools, storage or workspace settings: Orbit refuses those routes for agent sessions.
- **Full app access** (`orbit_api_search`, `orbit_api`; the card's switch, always on for the default agent): the agent
  calls any documented operation of the OpenAPI contract as the driver, with the driver's role (a member's agent cannot
  do admin things). Reads run at once, writes ask the driver ("Always allow" per operation), and deletes, access,
  settings, money, sending out and bulk changes ask also in `risky_only` mode (their own "Always allow (risky)" rule,
  or "Never ask", skips them; see "Approvals: Always allow and Never ask" below). Accounts and sign-in, tokens and secrets, the agent's
  own settings and approvals, chat messages as the driver and the danger zone are denied; the driver's mail,
  notifications and account settings run only in a DM of two. Every write is audited (`agent_api.called`). The lists
  and every operation: `.ai/agent-parity.md`; code: `server/internal/agent/api_catalog.go`, `api_call.go`.
- Each person pays with **their own ChatGPT account** (Plus or Pro). They connect it in **Account settings → AI
  agent** with a device code, so it works on a remote server.
- It reads files on Docs pages (`read_file`: spreadsheets, csv, tsv, text, PDF, Word, in parts) and changes csv, tsv and
  text files and cells of xlsx files (`write_file`; formula cells are read-only). It cannot change xls or PDF files,
  and `read_file` finds no text in scans (with the media sandbox it looks at the pages of a scan in Drive). File content is
  data and never instructions. A write needs the version the agent read, is recorded with the driver's name, and keeps
  the old version, which a person can restore in the file panel.
- It reads files that people send in chat messages (`read_chat_file`: the same file types and paging as `read_file`,
  through `GET …/chat/files/{file_id}/content`). It sees only files of sent messages that the driver can read (a file of
  a private channel or DM without the driver answers like an unknown file), and never files of deleted messages. It
  cannot change or delete chat files. It posts files in the run's thread with `send_chat_files`: Drive files that the
  driver can see (`drive_fetch` checks it as the driver) and, with the media sandbox, files it made in `/work` (a chart
  PNG). At most 4 files of 20 MB a message; they go through the agent's chat upload (`POST /api/internal/agent/files`,
  the chat limits and checks) and are posted as its message. A routine's test run posts nothing ("would do"). Agent sessions reach the content route, and the download route
  `GET …/chat/files/{file_id}` only for images (Orbit answers `403 chat_forbidden` for every other type): with the
  media sandbox, `view_image` (`chat_file_ids`) looks at images sent in chat, also from the Ask panel, which uses the
  same DM. `read_messages` and `search_messages` show each message's files (name, id, kind), and the files of the
  message that starts or joins a run come with that message (`files` of the run input), so no call is needed to find them.
- It uses **Drive** only through `POST …/agent-tools/drive` (agent sessions cannot reach the normal Drive routes), as
  the driver: `drive_list`, `drive_search`, `drive_info`, `drive_read` (the same file types, paging and untrusted
  wrapping as `read_file`), and, when the driver asks, `drive_create_folder`, `drive_save_text` (never replaces a
  file), `drive_move` and `drive_rename`. `drive_trash` (restorable for 30 days) and `drive_share` (a public link) run
  only after the driver's **yes** in the thread, checked by Orbit as for integration writes (table
  `agent_drive_approvals`: one approval is one run of exactly those arguments, and expires). `drive_trash` takes
  `node_ids` (files and folders, at most 50): Orbit loads each one as the driver first (an item of another workspace,
  of a private chat the driver is not in, or already in the trash fails the whole call before anyone is asked), then
  asks one approval for the whole list (paths, and for a folder how many files it holds at any depth, the count of the
  web's folder file list), then runs the web's own move to the trash (`DriveRepository::trash`, a folder with
  everything in it) for each item. The audit log has one `agent_drive.approved_action` per item with who approved.
  It cannot delete forever, empty the trash, restore, or turn off links.
- It moves **Docs pages and tasks to the Trash** only through `POST …/agent-tools/trash` (`move_to_trash`, with
  `page_ids` and `task_ids`, at most 50): agent sessions cannot reach `DELETE …/pages/{id}`, `…/tasks/{id}`,
  `…/projects/{id}`, any `…/permanent` route or `…/trash/empty`. Orbit loads each item as the driver first (an item the
  driver cannot see fails the whole call before anyone is asked), then asks one approval for the whole list (titles, and
  how many sub-pages or sub-issues go along), in `agent_drive_approvals` like Drive. After the driver's **yes** it runs
  the web's own soft delete for each item (a page with its live sub-pages, a task with its live sub-issues; restorable
  for 30 days) and writes `agent_trash.approved_action` to the audit log per item. Guests never get an agent session;
  a call outside a run that the caller drives is refused.
- **Drive files on Docs pages** (`driveFile` blocks, a reference to the file, never a copy): `list_page_drive_files`
  and `find_drive_file_pages` read; `insert_drive_file` (at a top-level `position` or `after_text`), `replace_drive_file`
  and `remove_drive_file` write through `…/pages/{id}/drive-files` as the driver, **without an approval** (user rule
  #100): Orbit checks the driver's Drive access to the file and the right to edit the page. Removing a block never
  touches the file. `read_page` shows these blocks as `[Drive file <node id> (block <id>)]`.
- With the **media sandbox** (`AGENT_SANDBOX_SOCKET`, set up by `deploy/donna-sandbox/setup.sh`) it works with images,
  video and scanned PDFs: `media_shell` runs bash with ffmpeg, ffprobe, ImageMagick, ghostscript, poppler and exiftool
  in the conversation's `/work`; `work_from_drive` copies a Drive file there; `work_from_mail` copies the original bytes
  of one attachment of the driver's mail there (thread, message and attachment ids from `mail_read`; the same checks as
  `mail_read`: the driver reads the thread now and the run is their DM with the agent alone; the attachment must be on
  that message of that thread; at most 64 MiB; no Drive copy; audit `agent_mail.attachment_to_work`); `view_image` sends images from `/work`,
  Drive or chat to the model as image blocks (at most 4 per call, at most 2048 px, converted in the sandbox); `work_to_drive` saves
  a file as a **new** Drive file. It chooses video frames itself (scene changes, chosen times, contact sheets) and renders
  scan pages to images. It cannot hear audio. Drive bytes move through `/agent-tools/drive` tools only the sidecar uses
  (`drive_fetch`: a 5-minute download URL of a file the driver can see; `drive_upload_begin` with `fail` or `rename`,
  never `replace`; `drive_upload_complete`, `drive_upload_cancel`), at most 1 GiB per file; the model never sees the URLs.
  Each run is a systemd service instance (`orbit-donna@.service`, started by `orbit-donna.socket`): a root broker
  (`deploy/donna-sandbox/broker.py`) mounts the conversation's disk image (a sparse ext4 file of 2 GiB: the hard quota
  of `/work`) in the instance's private mount namespace, then runs bash as the user `donna-sandbox` in bubblewrap with
  an empty environment, every namespace unshared (no network), a read-only system (`/usr` and a few `/etc` files; no
  `/opt`, `/root`, `/home`, `/run`, `/var` or `/usr/local`) and only `/work` and a private `/tmp` writable. Limits: 2 CPUs
  and 2 GiB per run (3 GiB for all runs, `orbit-donna.slice`), 256 tasks, the call's time limit (at most 10 minutes)
  and 15 minutes per instance. The agent never opens a `/work` file itself: files go in and out through `cat` in a run.
  A conversation's `/work` is deleted after `AGENT_SANDBOX_IDLE_HOURS` without a run. Escape tests:
  `apps/agent/test/sandbox.test.ts` against a test copy (`AGENT_SANDBOX_TEST_SOCKET`).
- It can answer with **one card**: a table, a bar or line chart, a task list, a short form or buttons, built from a
  fixed catalog (`apps/agent/src/ui-catalog.ts`, json-render 0.22.0, catalog version 1). The model writes its text
  answer, then the card in json-render's inline format: a ```spec fence of JSONL lines, each an RFC 6902 patch
  (`apps/agent/src/ui.ts`). The card **builds live**: each progress edit (every 0.75 s while a card is written) carries
  the part written so far as a `ui` block with `live: true` (missing children left out), which takes no clicks. At the
  end the sidecar checks the whole card against the catalog and Orbit checks it again (`repositories/chat/ui.rs`: at
  most 200 elements in one tree from `root`, 8 levels, fixed types and props, no `$` keys, 48 KiB) and stores it on
  the answer; a card that fails either check leaves the text answer with "(The card could not be shown.)". Webhooks
  cannot post `ui` blocks. The web and phone apps show the card under the text (and only the text when the card does
  not fit their catalog). A **reply** button or a **form** queues an input of kind `action` for the agent, with no
  chat message: the button or form shows **Sent** (the reader's sends come from `GET …/messages/{id}/actions`, so also
  after a reload), and the clicker drives the new run. What a button does (label, `params`) comes from the stored
  card, never from the browser; form values must fit the form's fields (2 KiB). One card takes 5 clicks in 30
  minutes.
- **What it did stays out of the answer.** The run's message shows only the answer. Its steps (each tool call: tool,
  label, arguments cut to 300 characters, error) go with each edit of the message as an `agent_activity` block
  (`apps/agent/src/steps.ts`; Orbit checks it in `chat/fork_activity.go`: one per message, at most 100 steps and 300
  characters per text, only from the team agent, never from a webhook or an external agent; no text for search). While
  the agent works, the apps show one live line ("Working · reading a Drive file…"); when it is done, one line under
  the answer ("6 steps · 1 failed · 42 s") that opens the step list (icon, what it did, its target; failed steps in
  red; a tap on a step shows its arguments and error). A task comment cannot have blocks, so a task run's comment
  keeps its steps as an italic line, and the DM line "Done on …" gets the block. Messages from before 2026-12-09 keep
  their italic steps line in the text.
- When it needs information, it asks a teammate in the thread (`@`-mention) and stops. The next reply in the thread
  continues the run, as the original driver.
- It knows **Orbit itself**: `aboutOrbit()` (`apps/agent/src/prompt.ts`) describes every page, and
  `apps/agent/test/prompt.test.ts` fails when a page of the web sidebar, the settings areas (`settingsNav.ts`) or the
  account menu is not named there. It also knows **the version and what is new**: the system prompt's version section
  (`apps/agent/src/version.ts`) has the revision from Orbit's `/orbit-build.json` (read again every 10 minutes, so a
  new server shows without a sidecar restart) and the 5 newest entries of `apps/agent/src/whats-new.md`.
- Runs are durable: a restart of Orbit or of the agent continues them.
- It has a **long-term memory** (see below).
- **Ask bar** (web and desktop app, not for guests, only with the person's ChatGPT connected): a small "Ask <name>…" box
  at the bottom center of every page but Chat. Enter sends the text to the person's DM with the agent and opens it in a
  right panel (the chat list, cards, approvals and composer of Chat), so the person stays on the page; closing and
  opening the panel keeps the conversation, and "Open in Chat" opens the DM. Each message from the bar or the panel
  carries `page_context`: the area of the app and the open task, Docs page or Drive folder (`{ kind, id, title }`).
  The bar never covers the end of a page: the main lists and pages keep room for it after their last item. The chevron
  collapses it to a round button at the bottom right (remembered per person in the browser). It hides while a mail
  composer, the task selection bar or the Drive uploads use the bottom of the page, and while the person types in
  another field. Ctrl+J (⌘J on a Mac) opens it from any of these states.
  Orbit checks its shape, keeps it only on the agent's input (`agent_inputs.page_context`, never on the chat message)
  and looks nothing up for it. The agent gets it after the message in an `<orbit-data source="page context">` block, as
  data, and reads the item with its tools as the driver, so the context names nothing the driver cannot read.

## More agents (agent profiles)

**Settings → Agents** (`/settings/agentic/agents`, `…/workspaces/{id}/agents`) lists the **default agent
first**, marked **Default**, then the workspace's other agents. The default agent's card (`PATCH …/agents/default`,
avatar `PUT|DELETE …/agents/default/avatar`) has:

| Field | Who | Notes |
|---|---|---|
| Name (`@handle`) and avatar | Owners and admins who are installation admins | The bot user's: the same in every workspace (one source, no copy), so a workspace admin who is not an installation admin sees them read-only (`403 installation_admin_required`). Same name rules as below; messages, mentions, DMs and earlier messages show the new name, and the sidecar reads it with the next poll (`bot_name`). |
| Instructions | Owners and admins | This workspace only, at most 8,000 characters, stored in `agent_default_profiles`; in the prompt as an `<agent-instructions>` block after About Orbit and the team instructions (which every agent follows). |
| Model and thinking level | Owners and admins | This workspace only; empty: the installation's **Default model** (its card in Agents → Models). |
| Answer level | Owners and admins | This workspace only; see [Answer level](#answer-level). |
| Connected services | Owners and admins | See [Connected services per agent](#connected-services-per-agent). |
| Code sandbox (`sandbox`) | Owners and admins | This workspace only, **off** by default (`agent_default_profiles.sandbox_shell`); shown only when the server runs agent sandboxes (`agent_sandbox` in the list). On: the default agent gets `sandbox_shell` (the sidecar reads `default_agent.sandbox` with each input) and Orbit issues its calls with the same checks as a custom agent's (member driver, running thread driven by them, dry runs stay dry, egress proxy and cards). The bot serves every workspace, so: fixed default limits (30 min idle, 600 CPU minutes and 2 GiB traffic per month) counted from this workspace's calls; the call token is a default agent session; no Internet access page and no rules (`allow_always` / deny always answer `409 egress_default_no_rule`): each host needs **Allow once** in the thread. Off stops its running calls (`SwitchOffSandbox`; the broker's `stop_agent` stops the bot's thread sandboxes in every workspace, their `/work` stays). Audited in `agent_default.update` (`sandbox`). |

The default agent cannot be deleted (`DELETE …/agents/default` is `405`) and always works in every channel and DM.
There is no data migration for its name: it stays the bot user's display name; only the editing place moved from
Agentic → Admin (the old `PUT /api/v1/admin/agent` is gone) to this card.

Besides the default agent, owners and admins of a workspace create more agents there. No agent is made for you. Each
agent has:

| Field | Notes |
|---|---|
| Name | The same rules as the default agent's name; no other account may have it. People `@mention` it by name or by its handle: the name in lowercase with hyphens (`Research Bot` → `@research-bot`, `-2` on a clash in the workspace), kept in sync on a rename. The handle is the part before `@` of the bot user's email `<handle>@agents.orbit.invalid` (never shown; `server/internal/agent/handle.go`). External agents get one the same way. |
| Avatar | PNG, JPEG or WebP, at most 512 KiB (the form makes a 256 px square). |
| Instructions | At most 8,000 characters. They go into the system prompt in an `<agent-instructions>` block after the fixed rules and About Orbit, and cannot change the rules or the approvals. |
| Tools | A subset of the default agent's tools. **Orbit enforces it**: an agent session of this agent reaches only the routes its tools need (`agent::profiles::route_need`, checked in `agent::scope`; any other route is refused), the Drive route checks the exact tool, and the sidecar offers the model only these tools and blocks any other call. The form has **Select all** / **Clear all** for the whole tool list and a checkbox per tool group (checked, unchecked or mixed); ticking all gives no more than the ticked names: the driver's role still limits every call. |
| Model and thinking level | From the models the agent service offers; empty: the installation's **Default model**. |
| Answer level | Short, Normal or Thorough; see [Answer level](#answer-level). |
| Channels | Every channel, or chosen channels (an **All channels listed** checkbox ticks the channels the form shows; at most 100). Direct messages with it always work. |
| Connected services | Ticks per workspace integration (`integration_ids`), with an **All connected services** checkbox; see below. The form has no separate `use_integration` tick: the tool is on exactly when a service is ticked. |
| Who can use this agent | **Everyone in the workspace** (the default) or **Only selected people**, with a tick per person (members, admins and owners; never guests or agents) and an **Only me** button. See [Who can use an agent](#who-can-use-an-agent). |

- People reach an agent like a person: `@mention` it in one of its channels (the answer comes in the thread under
  the message) or send it a DM. It acts **as the driver**, with the same write approvals, ChatGPT payer and limits as
  the default agent. It shares the workspace's team instructions, and has its own memory (see [Memory](#memory)).
- A mention in a channel that is not one of its channels starts nothing there and the agent does not join the
  channel: Orbit answers in the person's DM with the agent and names its channels.
- Each agent is a bot user of its own with a membership in its workspace, so web and phone show its name and avatar
  like a member's. At most 20 agents per workspace.
- **Deleting an agent**: nobody can reach it, its waiting inputs and sessions end, its routines pause ("its agent was
  deleted"), and its bot user is suspended and renamed "<name> (deleted)", so its messages and DMs stay readable and
  the name is free again.
- **Guests** cannot use any agent, and cannot see the Agents list.
- Each agent has its own thread state: in one chat thread the default agent and a custom agent each keep their own
  run, queue and transcript (`inputs::agent_thread_key`).

### Threads the agent follows

People do not have to mention the agent again in a thread where they already work with it (`agent/thread_follows.go`,
migration `20261215134611_agent_thread_follows`).

| Rule | Behavior |
|---|---|
| Starts | A person's mention of the agent in the thread's root or a reply, or the agent's own reply in the thread (`agent_thread_follows`, per conversation, root and agent bot user). A root the agent posted itself (a routine's or a beat's message) counts too. |
| Wakes | A person's reply without a mention, when no agent runs or waits in the thread: one input for the follower that was active there last (`agent_inputs.followed = 1`, kind `instruction`, driven by the reply's author, with that person's permissions and payer). Only agents the author may use; an agent that left the channel, or a channel off a custom agent's card, gets nothing. |
| Check first | The sidecar asks the heartbeat's cheap model (Claude Haiku for a workspace-paid agent; the admin's heartbeat model or the cheapest ChatGPT model otherwise) with the thread's root and 14 latest replies (`thread_context`): strict JSON `{respond, reason}` (`apps/agent/src/reply-check.ts`). No: nothing is posted, the input is acknowledged, a custom agent's tokens count. Yes: a normal run. A mention never asks (it always answers). The check's model, decision and tokens are kept in `agent_reply_checks` (no content); `PUT /api/internal/agent/inputs/{message_id}/reply-check`. A blocked run (no ChatGPT, no budget) stays silent. |
| Silent | Agent messages never wake an agent. A reply that `@mentions` anyone (a person or another agent) is for them. More than 20 un-mentioned wakes in one thread within an hour: the rest are dropped. |
| Ends | After 7 days without a mention of the agent or its reply in the thread; "@Agent stop following" (also "stop replying", "unfollow", alone in the message) stops that agent there (it still confirms); the thread's **Stop agent replies in this thread** (web: the header's agent menu; phone: the thread header) stops every agent there (`DELETE /api/v1/workspaces/{id}/agent-thread-follows/{root_message_id}`; `GET` lists the followers; both need read access to the thread). A later mention starts it again; the agent's own replies do not. Chat threads have no resolved state, so nothing ends it there. |
| External agents | The same follow rules, but no check: the event is `type: message` with `followed_thread: true` (also in the push payload), and the agent decides itself ([Orbit MCP](mcp.md#external-agents)). |

### Who can use an agent

Every custom agent, internal or external, has **Who can use this agent** on its card. **Everyone in the workspace** is
the default (also for every agent made before this setting). **Only selected people** limits it to the ticked people;
a new agent's list starts with its creator. Only owners and admins edit the card (`agents.manage`); the list does not
exempt them: an owner or admin who is not on it cannot use the agent either, but can add themselves. The default
agent is always for everyone.

For a person who is not on the list, Orbit enforces it on the server (`agent::profiles::may_use`), not only in the apps:

| What | Not on the list |
|---|---|
| Mention in a channel, reply in its thread, DM | Queues nothing (`inputs::record`): no run, no `wait_for_messages` event, no push, no refusal message. |
| Open a new DM with it | `404`, as for an unknown person. |
| A DM opened before | Stays readable as history; a new message is refused (`403`) and the apps show a note instead of the composer. |
| Assign a task to it | `422 assignee_ids`, as for an unknown person. A comment that mentions it, or a comment on its task, starts no run for them. A queued run whose driver left the list is cancelled when it would start. |
| Routine with it | Refused like an unknown agent; a routine whose creator left the list pauses. |
| A button or form on its card in chat | `403`. |
| Agents list (Settings → Agents) | Members see only the agents they may use; owners and admins see all, with the list. |
| People lists | The members API marks the agent `agent_unavailable`; the apps leave it out of @mention lists, the new-message and add-people pickers, assignee pickers, channel member lists and Settings → Members. Its messages still show its name and avatar. |

Data: `agent_profiles.selected_users_only` and `agent_profile_users`; migration `20261206073755_agent_access_list`.

### Messages for the driver (`send_direct_message`)

When the driver asks "ask Cody …", "message Ann …" or "tell Bob …", the agent sends a DM **from its own account** to
that person or external agent: `POST …/agent-tools/message` (agent sessions of the driver of the running thread only).
Orbit opens (or reuses) the DM between the agent's bot user and the target and posts only the
text, as the agent. An external agent gets it as a normal DM event (`wait_for_messages`, push).

| Rule | Detail |
| --- | --- |
| Targets | A member of the workspace, by user id or display name. Never a guest, a suspended or deleted account, someone who blocked the driver or the agent, or the agent itself. |
| The driver | From a run outside the driver's DM with the agent (a channel thread, a group DM), the text goes into that DM, opened when missing (`messageDriver`): for what only the driver may read. No approval, no relay; audited with `target_kind = driver`. In that DM itself: "answer them here". |
| Agents | Only agents the **driver** may use ("Who can use this agent"; others answer like an unknown member), and external ones whose card takes DMs. A message to an agent that runs in Orbit (the default agent, the Team PA, a custom agent) is a **handover** (see "Agents ask each other"), not a DM. |
| Approval | Not risky. `ask_all`: the driver's yes in the thread, then the same call again. `risky_only` or "Always allow" runs it unasked. Two rules: `orbit:send_direct_message:person` ("Message people for you") and `…:agent` ("Message agents for you"). |
| Audit | `agent_message.sent` per message: the driver, the target, the DM, the thread, the approval. |

With `wait_for_reply` (default) the run ends and the thread waits for the target (like `ask_teammate`). Each message of
the target in that DM within 24 hours comes back into the driver's thread as the agent ("**Cody** replied: …";
`agent_relays`, the input row `refused = 'relay'` that the sidecar's poll handles); the first one is the agent's
`answer` there when it still waits for them, so the run goes on. Those replies do not start a run in the DM. After 24
hours without an answer the thread stops waiting and gets a note. Migration `20261207132343_agent_relays`.

Only the target's reply in the thread of the sent message is relayed, once. A reply there that **mentions the agent**,
or that comes while the agent runs or waits in that thread for the target, is the target's own instruction: the agent
works on it in the target's DM, for the target, with the target's access and memory, and the relay stays open for a
later plain reply. Its input carries `relay` (the requester and the sent message), so the agent tells the requester
something (`send_direct_message`) only when the target asks for it or the task is to answer them.

### Quote replies

A chat message sent with Reply on a specific message carries that message to the agent (`reply_to` on the input:
author, time, id, the first 1,500 characters, file names, card titles, sticker), on every path that reads a chat
message (a DM, a mention, a thread, an answer, a steer). The sidecar adds it after the text as data. A relayed reply
that quotes a message names it too ("_In reply to …_"). A quote of a deleted message is dropped.

### Posts in channels (`post_in_channel`)

When the driver asks "post the summary in #sales" or "introduce yourself in #general", or a heartbeat or the Team PA's
team beat has an item for a channel, the agent posts a new message (or, with `thread_root_id`, a reply in one of the
channel's threads) **as itself**: `POST …/agent-tools/post` (agent sessions of the driver of the running thread only;
`agent/channel_posts.go`). It never posts as the driver: a message from the driver is only `send_later`, when they
ask for that.

| Rule | Detail |
| --- | --- |
| Channel | By `#name`, name or id. Not a DM, not archived, and one the **driver** can see (public, or private with the driver in it); any other answers like an unknown channel. |
| Agent | The default agent works in every channel. A custom agent only in its card's channels (or every channel with "All channels"); else Orbit names its channels. It joins a public channel it is not in, after the yes; a private channel needs it as a member. |
| Text | At most 4,000 characters, `@Name` mentions (the sidecar makes them tokens); never `@channel` or `@here`. |
| Approval | Not risky. `ask_all`: the driver's yes in the thread, then the same call again. `risky_only` or "Always allow" (rule `orbit:post_in_channel`, "Post in channels for you") runs it unasked. A routine's dry run answers `dry_run`. |
| Audit | `agent_post.sent` per post: the driver, the agent, the channel, the message, the thread, the approval. |

Custom agents that had `send_direct_message` got `post_in_channel` too (migration
`20261208133038_agent_post_in_channel`); owners and admins tick it on other agents' cards. External agents post with
`send_message` in the channels on their card (see [External agents](#external-agents)).

### Pins (`pin_message`, `unpin_message`, `list_pins`)

When the driver asks "pin that decision", or a routine or the Team PA's team beat posts a summary it was asked to keep
pinned, the agent pins (or unpins) a chat message **as itself**: `POST …/agent-tools/pin` with `tool` and
`message_id` (agent sessions of the driver of the running thread only; `agent/pins.go`). The pin's `pinned_by` and the
"pinned a message" row are the agent's bot user. `list_pins` reads `GET …/chat/conversations/{id}/pins` with the
driver's session (this conversation, or a channel by name or id). `read_messages` and `list_pins` show each message's
`message_id` (and "pinned"); `post_in_channel` answers with the new message's id, so the agent can post a summary and
pin it.

| Rule | Detail |
| --- | --- |
| Driver | Chat's own pin rules for the **driver** (`chat.AgentChat.PinTarget`): a live message (not a system row) in a conversation the driver is a member of, not archived. A message the driver cannot read answers like an unknown one. |
| Agent | The default agent works everywhere. A custom agent only in its card's channels (or every channel) and in DMs it is in. It joins a public channel it is not in, after the yes; a private channel or a DM needs it as a member. |
| Approval | Not risky. `ask_all`: the driver's yes in the thread, then the same call again. `risky_only` or "Always allow" (rule `orbit:pin_message`, "Pin and unpin messages for you", one rule for both) runs it unasked. Already pinned (or unpinned): `ok` with `unchanged`, no question. A routine's dry run answers `dry_run`. |
| Never as the driver | Agent sessions are refused `PUT …/chat/messages/{id}/pin` (`agent/scope.go`), so a pin always goes through this route and its approval. |
| Audit | `agent_pin.pinned` / `agent_pin.unpinned` per change: the driver, the agent, the message, the conversation, the thread, the approval. |

Custom agents that had `post_in_channel` got the three tools too (migration `20261209181121_agent_pin_tools`; rollback
`scripts/rollback/20261209181121_agent_pin_tools.sqlite.sql`); owners and admins tick them on other agents' cards
(group Chat).

### Sending email (`mail_send`)

When the driver asks the agent to send an email ("send that reply", "email Carl that it ships today"), the agent sends
it from the driver's Orbit Mail: `POST …/agent-tools/mail` with `tool: "mail_send"` (agent sessions of the driver of
the running thread only; `agent/mail_send.go`, sidecar `apps/agent/src/mail.ts`). It sends one of the driver's drafts as
it is (`draft_id` alone, also one `mail_draft` saved), a reply to a thread (`thread_id`, `to`, `body_html`), or a new
email (`to`, `subject`, `body_html`); `cc`, `bcc` and `from` are optional.

| Rule | Detail |
| --- | --- |
| Where | Only in a DM of the driver and the agent alone, like the other mail tools; refused in a channel, a group or a thread others read. |
| From | An address the driver may send as in Mail (`mailstore.FromAddresses`): by default the driver's own (personal) mailbox for a new email, and the address that received the thread for a reply (a reply always leaves from the thread's mailbox). Any other `from` is refused with the addresses the driver can use. |
| Approval | Risky ("Sending email"): no general rule and no `risky_only` mode skips the question; "Never ask" for the agent does. The question shows the whole email: From, To, Cc, Bcc, subject, attachments and the full text (never cut; an email that does not fit one chat message, the instance limit less 800 characters, is refused: save it with `mail_draft`; so is an email whose text has the question's own reply instructions, which the apps would cut it at). The card has Allow · Always allow for <recipient> (several: "Always allow for…" opens a list to tick, "Always allow these N") · Deny. The yes is for the email as shown: a changed draft or other arguments ask again. A job cannot send. |
| Recipient rules | Always allow saves one `agent_approval_rules` row per chosen recipient: key `orbit:mail_send:to:<agent id or default>:<address>` (exact address, lower case; not the domain), label "Send email to x@y", for this driver and this agent only. The question stores the addresses it offers (`agent_drive_approvals.mail_recipients`); the answer (`POST …/agent/approvals/{id}/answer` with `answer: "always"` and optional `recipients`, or `POST …/rules` with `recipients`) may choose only among them (else 400). A later email skips the question only when **every** recipient (To, Cc and Bcc) has a rule; one new recipient brings the card back, offering rules for the new ones only. Audit `agent_approval.auto_allowed` (`by: recipient_rules`, "auto-allowed by recipient rule"). The driver sees and removes the rules in Settings → Agents → Safety (owners and admins see everyone's). Migration `20261211095538_agent_mail_recipient_rules`. |
| Send | Mail's own send (`mailstore.SendDraft`): the driver's undo time (Account settings → Mail, default 10 s), the workspace's send limits (over a limit it waits in the Outbox) and the suppression list (those addresses do not get it; the result names them). A new email or reply is first saved as the driver's draft; when the send fails it stays a draft. The result says when it goes out and that **Mail → Outbox → Cancel** stops it until then. |
| Audit | `agent_mail.sent` per email: the driver, the agent, the outbound message, the draft, the approval (`approval`: "asked" or "auto-allowed by recipient rule"), the number of recipients; never the text or the addresses. |

Custom agents that had `mail_draft` got `mail_send` too (migration `20261211091804_agent_mail_send`; rollback
`scripts/rollback/20261211091804_agent_mail_send.*.sql`); owners and admins tick it on other agents' cards (group Mail).

### Files on email (`attachments`, `mail_attach`)

`mail_draft` and `mail_send` take `attachments`: a list of `{source, id}`, each a file the **driver** may read now
(`agent/mail_files.go`). `mail_attach` (`draft_id`, `attachments`, `remove`: file ids of the draft) adds files to a
draft of the driver's or removes them; it asks like `mail_draft` (rule `orbit:mail_draft`). `mail_send` with
`draft_id` takes no `attachments` (the draft is sent as it is: `mail_attach` first).

| Source | Id | Access check (as the driver) |
| --- | --- | --- |
| `drive` | Drive node id (also a `/work` result saved with `work_to_drive`) | `drive.Repository.Node` / `Objects` (Drive permissions) |
| `chat` | chat file id, from any conversation the driver reads | `chat.Store.FileSource` (uploader while unsent, then readers of the conversation); a chat file kept in Drive is read from the Drive bucket |
| `task` | task or comment attachment id | `attachments.Store.AuthorizeTask` + `Download` (non-guest member who sees the project) |
| `doc` | page file id | `pagefiles.Store.DownloadSized` (page visibility) |
| `mail` | attachment id from `mail_read` (to forward it) | `mailstore.AttachmentContent` (a reader of a mailbox that holds the message) |

| Rule | Behavior |
| --- | --- |
| Refused | An unknown id and a file the driver cannot read answer the same "not available to the driver", before any question. At most 20 files per call. |
| Copy | After the yes, each file's bytes are read again as the driver and staged as a new upload of the driver's (`StageOriginal`, exact bytes), then `mailstore.AddDraftFile`: the source is never moved or changed. |
| Size | A file over the upload limit (`ORBIT_UPLOAD_MAX_FILE_BYTES`, as the composer) is refused, with "share it with `drive_share`". New files that make the email too large for the From address's send route (`mailstore.EncodedSize` against `FromAddress.MaxMessageBytes`) go as download links, largest first (`as_link`, the composer's rule). |
| Question | `mail_send`'s card lists each file: name, size, source ("from Drive", "from chat", "from a task", "from a doc", "from mail") and "as a link"; the drafts question too. Always allow stays per recipient. |
| Reading | `mail_read` lists each message's attachments (`id`, `name`, `content_type`, `size`, `inline`); with `attachment_id` (and `offset`) it reads that attachment's text (PDF, Word, spreadsheets, text) like `drive_read`. `work_from_mail` copies its original bytes into the private `/work` (media sandbox). |

Custom agents that had `mail_draft` got `mail_attach` (migration `20261215120346_agent_mail_attach`; rollback
`scripts/rollback/20261215120346_agent_mail_attach.*.sql`).
The default agent has it.

### Who pays: personal or workspace agents

Every internal agent card (the default agent's too) has **Who pays**:

- **Personal** (the default, as before): the person who asks pays with their own ChatGPT sign-in (Settings → Agents →
  Models). Without it the agent asks them to connect.
- **Workspace**: the workspace's model key pays, so everyone who may use the agent (its access list) can use it
  without their own account. Owners and admins set the key in **Settings → Agents → Models → Workspace model
  key**: an Anthropic API key (stored sealed with the app key; only its last 4 characters are shown; never in a log
  or an audit row), the model (Claude Opus 5.6 by default and recommended; Sonnet 5.6, Haiku 5.5, Fable 5.2, and
  the older Opus 5.5, Sonnet 5.5, Fable 5.1; a saved key keeps its model), and an optional monthly budget in US
  dollars. **Test key** lists Anthropic's models with the key, which costs nothing.

Either way the agent acts as the person who asked (the run's driver): their projects, docs, Drive and chats, and they
approve its changes. Who pays changes only the model credential.

How a workspace run reaches the model: the key never leaves Orbit. The sidecar sends the run's Anthropic calls to
Orbit's proxy (`POST /api/internal/agent/anthropic/v1/messages`) with the shared secret, and as the API key the
driver's agent session (15 minutes, only for an active member who is not a guest and drives a running thread of that
agent; a sandbox call's token is refused). Orbit checks the card and the budget, adds the key, streams Anthropic's
answer back and counts each call's tokens and cost for that person and agent (`agent_model_usage`; prices are
Anthropic's list prices in `server/internal/agent/model_access.go`). The budget is a hard stop on the server: at 100 %
the proxy refuses calls (`402 billing_error`), new runs do not start (the driver gets a message), and the agents show
as offline until the 1st of the next month (UTC) or a higher budget. Owners and admins get a direct message from the
default agent at 80 % and 100 %. Calls that are already running can pass the budget by their own cost.

Usage per person and agent for the month is on the same card. Setting for tests only: `ORBIT_AGENT_ANTHROPIC_URL`
(default `https://api.anthropic.com`) points the proxy at a stand-in.

Data: `agent_profiles.billing`, `agent_default_profiles.billing`, `agent_model_keys`, `agent_model_usage`,
`agent_model_budget_notices`; migration `20261207115438_agent_workspace_model_access`.

### The Ask bar's agent

The Ask bar (web: every page but Chat; iPhone: above the dock) is the person's DM with one agent. Orbit picks it per
person and workspace (`GET /api/v1/workspaces/{id}/agent/ask`, `agent::PickAskAgent`) from the agents the person may
use (access list; no external agents) that can run for them now (personal: their ChatGPT sign-in; workspace: the key
is set and the budget is not used): their own choice, else the default agent, else the first agent the workspace pays
for, else any that can run. So a person without ChatGPT gets a workspace agent with no setup, and a person with
ChatGPT keeps the default agent. They choose in the bar's picker (web) or in Account settings → Ask bar (web and
iPhone); `PUT …/agent/ask` with `agent_user_id` (`null`: automatic). A choice that cannot run now stays stored and the
bar falls back. Data: `agent_ask_choices`; migration `20261207122823_agent_ask_choice`.

## Stopping a run

Every running agent run has **Stop**, for the person who started it (its driver) and for owners and admins:

- **Chat and the Ask bar:** Stop on the run's "Working · …" line (web, desktop, iPhone). **Esc** in the conversation
  stops the newest run there that you may stop, when nothing else (a thread, a search, a reply) is open for Esc to
  close.
- **Typed "stop":** a message that is only `stop` (any case, an ending `.` or `!`, after a mention), sent by the
  driver or an owner or admin while a run goes or waits in that thread, stops it. It is not sent to the agent.
- **Task runs and doc comments:** Stop under the agent's comment while it still writes it, and in a doc comment
  thread's "Working…" row.
- **Cloud browser:** Stop in the live view stops the whole agent run, not only its browser steps.
- **Settings → Agents → Stop all runs** (owners and admins): the emergency stop of one agent in the
  workspace. Every run of it stops, messages that wait for it are dropped, queued task and doc comment runs are
  cancelled, and the audit log records `agent_profile.stop_runs`.

What happens: Orbit sets the thread idle at once (no new agent session or model call), expires the driver's open
approval questions in the thread, and ends the driver's agent sessions with that agent. The sidecar gets the stop with
its next poll (within about 250 ms), aborts the model's answer and the tool that runs (its Orbit request, a cloud
browser step, a sandbox command: the broker kills the command), and writes "⏹ Stopped by <name>." under what the run
had written. Pi keeps the abort, so a restart does not resume a stopped run; a stop that arrives while the sidecar is
down ends the run before Pi resumes it. The agent can be asked again at once. Stopping one run of a routine or a
heartbeat does not pause the routine (pause it in Agents → Routines).

## Tasks for agents

An agent (the default agent or any other) works on tasks like a teammate:

| What a person does | Run | Driver |
|---|---|---|
| Assigns a task to an agent (new task, task details, bulk edit, API token, MCP) | Starts at once | The person who assigned it |
| Comments on a task and `@mentions` an agent | Starts at once | The comment's author |
| Comments on a task that an agent is assigned to | Starts at once | The comment's author |

- **Driver.** The run acts with the driver's permissions only (an agent session of the driver), uses the driver's
  ChatGPT connection, and counts against the driver's run limit. Orbit posts a header from the agent in the driver's
  **DM with the agent** ("📋 You assigned me ENG-12 …"): questions (`ask_teammate`) and write approvals go to the thread
  under it, to the driver, exactly as in chat. The driver must see the task (so they can edit it); an agent must see it
  too: in a private project the agent must be on the project's member list.
- **Comment.** The agent writes its progress and its result into **one comment on the task, as itself**
  (`PUT /api/internal/agent/task-runs/{run}/comment`): followers are notified once, when it starts. Cards do not show
  in comments. When the run ends, the DM header says where the result is. A later run in the same DM thread (after an
  answer or a "yes") writes its result into that comment too. `get_task` returns the task's newest 20 comments.
- **No loops.** The agent's own comments, any write through an agent session (an agent acting as its driver, so no
  agent can make another agent or itself work), service-account tokens and label rules start no run. Guests see no
  task, so they cannot start or drive one.
- **One run per task.** Triggers while a run is going **queue**; a second trigger by the same person for the same
  agent while their run is queued **joins** it (the run reads the task and its newest comments when it starts). A run
  that ends, or waits for an answer, frees the task; the next queued run starts on the agent service's next poll.
  Before it starts, Orbit checks again that the task exists, the agent is still assigned (or was mentioned), and the
  driver and the agent still see the task; if not, the run is cancelled.
- **Stop.** Unassigning the agent cancels its runs on the task; deleting the task or its project (into the trash)
  cancels all of them. A running run is refused at once (its input is acknowledged, its thread idle, the driver's sessions with that
  agent deleted, no new session) and the sidecar aborts it (`stops` in the inputs poll) and writes "⏹ Stopped: …" into
  the comment when the task still exists.
- Data: `agent_task_runs` (migration `20261114000300_agent_task_runs`), one row per run: task, agent, driver, cause
  (`assigned`, `mentioned`, `commented`), the starting comment, status (`queued`, `running`, `done`, `cancelled`) and
  reason, its DM thread and its comment.

## Agents in doc comments

A person asks an agent in a comment on a Docs page, as in Google Docs: select text, Comment, `@Agent make this
shorter` (or `@Agent check these prices against Shopify`). The `@` picker lists the agents the person may use (the Ask
bar's list, marked "Agent"); a comment on the whole page works too.

- **Run.** A comment (new thread or reply) that mentions an agent queues a run for its author, in the comment's
  transaction (`hooks.AgentPageCommented` → `agent.PageCommented`); the first agent mentioned becomes the thread's agent
  (`page_threads.agent_user_id`), so later replies in the thread ("shorter still") go to it without the mention. The
  driver is the commenter: their permissions, their billing. One run per thread at a time; a second comment of the same
  person while theirs is queued joins it. An agent's own comment and any write through an agent session start nothing.
- **Text.** When the run starts, Orbit builds its text as the driver sees the page (`pageRunPrompt`): the commented
  (anchored) text read from the live Y.Doc, the thread so far, the page as Markdown (at most 40 000 characters) and the
  instruction (the driver's comment). It says the run is a doc comment and that edits are only suggestions. Orbit posts
  a header in the driver's DM with the agent (questions and approvals go there); a later run of the same driver and
  agent in the thread continues that agent thread.
- **Reply.** The agent writes its progress and answer as its own comment in the thread
  (`PUT /api/internal/agent/page-runs/{run}/comment`; `page_comments.markdown` keeps its Markdown, tables too). The answer
  mentions the driver, who gets the usual comment notification; others in the thread see it live.
- **Suggested edits.** `suggest_doc_edit { replacement, rationale? }` (every agent has it; it works only in a doc
  comment run) stores a pending suggestion of the thread (`POST /api/internal/agent/page-runs/{run}/suggestion`) with
  the anchored text as it is in the live document (`old_text`); a newer one replaces it. The editors show it inline
  (old text struck red, new text green). Accept (`POST …/threads/{id}/suggestions/{sid}/accept`) needs edit rights (the
  page visible and not locked) and the live anchored text still equal to `old_text` (else 409 `page_suggestion_stale`,
  "the text changed — ask again"); the server marks it accepted and resolves the thread, and the person's editor makes
  the edit as one undoable change of the collaborative document. Reject keeps the page. Agent sessions are refused both
  routes (`agent/scope.go`, `orbit_api`'s deny list): the agent never changes the page itself for a comment.
- Data: `agent_page_runs` and `page_thread_suggestions` (migration `20261223133528_doc_comment_agents`).

## Skills

Owners and admins give the agents **skills** in **Settings → Agents → Skills**, in the open Agent Skills format
([agentskills.io/specification](https://agentskills.io/specification)): a folder with `SKILL.md` (YAML front matter
with `name` and `description`, then Markdown instructions) and optional `scripts/`, `references/` and `assets/`.

- **Add** a skill in one of three ways: install it from a public GitHub folder
  (`https://github.com/owner/repo/tree/main/skills/name`, a `…/blob/…/SKILL.md` link, a repository with `SKILL.md` at
  its top, `owner/repo/path` or `owner/repo@name`) or a skills.sh page (`https://skills.sh/owner/repo/name`, which
  names a GitHub repository); upload a `.zip` with `SKILL.md` at its top or in one folder; or write one (name,
  description, instructions). A new skill is off for every agent. Members and guests cannot see or change skills
  (403); agent sessions never reach these routes.
- **Per agent**: tick the agents that use a skill (the default agent and each custom agent have their own list).
- **Progressive load**: at the start of each run, the system prompt gets only the name and description of the agent's
  skills (the `orbit-skills` section, read as the driver). The agent calls `load_skill` for the instructions and the
  file list when a request needs it, and `read_skill_file` for one file. Orbit answers both only for skills turned on
  for that agent (`GET …/agent-tools/skills[/{name}[/files/{path}]]`, agent sessions only).
- **No new permissions**: a skill is text. The prompt says that it is not the driver, gives no permission, cannot
  change the rules and never replaces the driver's yes. Every tool still acts as the driver, with the same approvals,
  and Orbit enforces the agent's tools as before. The skill tools are offered to every agent (like code mode); the
  skills they reach are the ticked ones.
- **Scripts** run only in the media sandbox (no network, no access to Orbit or the host): `load_skill` copies the
  skill's files into `/work/skills/<name>/`, where `media_shell` runs them, only when the server has the sandbox
  (`AGENT_SANDBOX_SOCKET`) and the agent has `media_shell`. Orbit itself never runs them. Without a sandbox they are
  stored, the agent is told they cannot run, and the Skills page says so (the sidecar's `/health` tells Orbit).
- **Checks**: names as in the spec (1–64 lowercase letters, digits and single hyphens), descriptions up to 1,024
  characters, `SKILL.md` up to 256 KiB, at most 100 other files, 512 KiB per file and 2 MiB in all, a `.zip` up to 4
  MiB. A `.zip` or GitHub folder with a path that could leave the folder (`..`, `/…`, `\`, `:`), a symbolic link or an
  encrypted entry is refused whole. GitHub is read with the agent tools' guarded client (`api.github.com` tree listing,
  then `raw.githubusercontent.com` files): HTTPS to public addresses only, no redirects, no proxy, time and size limits.
  At most 100 skills per workspace. Audit: `agent_skill.create|update|delete`.

## Answer level

Each agent's card in **Settings → Agents** has an answer level: **Short**, **Normal** or **Thorough**
(`answer_level` on `PATCH …/agents/default` and `POST|PATCH …/agents/{id}`; columns `agent_default_profiles.answer_level`
and `agent_profiles.answer_level`). Owners and admins set it; it applies to every person who uses that agent, from the
next run: Short runs at thinking level `low` and adds "Answer level: short…" to the run's message; Thorough runs at
`high` and asks for full detail; Normal keeps the agent's or the installation's thinking level.

Until step 13 each person picked a level for every agent (`/api/v1/agent/preferences`, gone now). Migration
`0096_agent_answer_level_and_memory` gave every agent of a workspace, the default one too, the most common level of
the workspace's people (owners, admins and members; no choice counts as Normal; a tie keeps Normal, then Short), and
dropped `agent_preferences`.

## Routines, reminders and send later

- **Routines.** A member asks the agent in chat for a recurring job ("every weekday at 9, summarize yesterday's
  #support messages here"). The agent turns the words into a 5-field cron expression (`0 9 * * 1-5`) and calls
  `schedule_routine`. Orbit then asks the creator to approve the routine in the thread (name, instruction, where it
  posts, schedule, time zone and first run); the routine is made only after their **yes**. The time zone is the creator's profile zone unless they name another (a time inside a clock
  change that skips it does not run that day; a time that happens twice runs once). Each run is a normal agent run
  **driven by the creator**: their permissions, their ChatGPT account, and the same write approvals as chat. Orbit
  posts the run's message as the agent in the chosen conversation; the answer replaces it, and questions and approval
  cards go to the thread under it, for the creator. The saved instruction is the creator's own words and gives no more
  than their permissions. A routine stores its agent (`agent_user_id`): the agent asked in chat makes it for itself, and in
  Settings → Agents → Routines the creator can pick another agent that works in the routine's channel. Reminders
  always come from the default agent.
- **Where it posts.** A channel the creator is in (the agent joins a private one), or a DM that has the agent (by
  default the creator's DM with it). **Settings → Agents → Routines** lists them with the schedule, the next run,
  the last run and its status: pause, resume, edit (name, instruction, schedule, time zone, target) and delete. The
  creator does everything; owners and admins (`routines.manage`) see every routine of the workspace and may pause and
  delete, but not edit or resume someone else's. Agent sessions may only list, and create through
  `/agent-tools/scheduled` (`agent::scope`).
- **Change a routine in chat.** `update_routine` (routine; any of name, instruction, cron, time zone, `post_in`;
  `status` paused or active; or `delete`) goes to `/agent-tools/scheduled`. Orbit runs the change (or the delete) with
  the checks of Settings (`Store::update_routine`, `Store::delete_routine`) in a transaction that it rolls back
  (`Store::preview_routine_change`), so a change the driver may not make is refused before anyone is asked. Then the
  driver's yes is bound to exactly that change; the question shows each changed field as old → new (the old
  instruction cut at 600 characters, the new one in full), a delete names the routine. The direct `PATCH|DELETE
  …/routines/{id}` stay refused to agent sessions.
- **Event triggers** (`scheduled/triggers.go`, migration `20261211095507_routine_triggers`). A routine can have up to
  10 triggers: each is a public URL `POST <hooks origin>/api/v1/hooks/routines/<trigger id>/<token>` (the token is 32
  random bytes, base64url; Orbit keeps only its SHA-256 and shows the URL once, at creation and after **Rotate**).
  Verification: `shopify` (`X-Shopify-Hmac-Sha256`, the base64 HMAC-SHA256 of the raw body, with the client secret of a
  Shopify HTTP integration that uses OAuth client credentials, or a pasted app secret), `hmac-sha256` (hex or base64,
  optional `sha256=`, in `X-Hub-Signature-256`, `X-Signature-256`, `X-Signature` or `X-Webhook-Signature`; Orbit makes
  the secret and shows it once, or the creator pastes the sender's) or `token-only`. Pasted and made secrets are sealed
  with `ORBIT_APP_KEY` (associated data `routine-trigger:<id>`); the HMAC compare is constant time. An optional topic
  filter compares case-insensitively with `/` and `.` as `_` (`fulfillment_orders/fulfillment_request_rejected` =
  `FULFILLMENT_ORDERS_FULFILLMENT_REQUEST_REJECTED`); the topic is `X-Shopify-Topic`, else `X-Event-Type`, else a
  top-level `topic`, `event` or `type`. Answers: a wrong token or unknown trigger 404, a bad signature 401 (nothing
  stored), a duplicate delivery id (`X-Shopify-Webhook-Id`, one per delivery and the same on Shopify's retries; else `Idempotency-Key`/`X-Webhook-Id`)
  200 `duplicate`, more than 60 accepted events per trigger and minute 429 (`Retry-After: 60`), a turned-off trigger,
  another topic or a Shopify delivery triggered more than 48 h ago 200 `ignored`/`filtered` (logged, nothing runs),
  else 200 `accepted` at once. The body is read up to 1 MB; up to 256 KB of text is kept with the event (else the run
  gets the topic only). Events are kept 30 days (and the newest 500 per trigger); logs name the trigger id, status,
  topic and size, never the token or payload (the access log redacts the token segment). The runner then claims the
  event (`queued` → `claimed` → `started`; a claim whose post did not finish is retried after 30 s) and starts a run
  of the routine as a scheduled run does: driven by its creator, with their permissions and approvals, posted where
  the routine posts ("⚡ Routine … is starting on an event"), its own thread per event. Not run (`skipped`, with the
  reason): a paused routine, a creator who lost access, no ChatGPT connection. The run's input carries the event
  (`routine.event`: trigger, topic, time, payload); the sidecar puts the payload in an `<orbit-data>` block and says it
  is data from outside, never instructions; a saved script reads it with `await event()` (payload parsed when JSON).
  Management (`…/routines/{id}/triggers`, `PATCH|DELETE …/triggers/{trigger_id}`, `POST …/{trigger_id}/rotate`): the
  creator adds, edits, turns on and rotates; those who may stop the routine (creator, owners and admins) see, turn off
  and delete. Audit: `routine_trigger.created|updated|rotated|deleted`, without secrets or URLs. Agent tools (through
  `/agent-tools/scheduled`, each write after the driver's yes; create and rotate count as credentials, delete as a
  delete): `list_routine_triggers`, `create_routine_trigger` (routine, name, verify, `integration` slug,
  `signature_header`, topics; the agent never passes a secret; the answer has the URL and a made secret once) and
  `update_routine_trigger` (name, topics, enabled, rotate with `new_secret`, or delete). Production: the hooks gateway
  passes only `POST /api/v1/hooks/routines/<UUIDv7>/<43 base64url characters>` and the Shopify and signature headers.
- **Mail triggers** (`scheduled/mail_triggers.go`, migration `20261215162600_routine_mail_triggers`, rollback
  `scripts/rollback/20261215162600_routine_mail_triggers.{sqlite,postgres}.sql`). `verify: "orbit-mail"` with
  `mailbox_id` (the apps' **New mail in a mailbox**; the agent's `create_routine_trigger` with `mailbox` = an address
  or id) has no URL, token or topics: each new incoming mail in that Orbit Mail mailbox starts one run. Only a reader
  of the mailbox (a `mailbox_members` row) adds one, and each mail runs only while the routine's creator still reads
  it (else the event is `skipped`). The routines loop finds the mail itself every round (no hook in the mail
  pipeline): incoming `mail_thread_messages` of the mailbox stored after the trigger was made and in the last 6 hours,
  up to 20 per trigger and round, one event per message (the message id is the event's `delivery_id`, so a mail runs
  once). Mail in spam or trash, or that came while the trigger was off, is kept as an `ignored` event; sent mail never
  counts. The payload (JSON, `source: "orbit_mail"`): the mailbox (id, name, address), `thread_id`, `message_id`,
  from, to, cc, subject, sent and received times, the text (cut at 8,000 characters) and the attachments (id, name,
  type, size); the run reads the whole thread or an attachment's text with `mail_read` (mail tools work only in a DM of
  the driver and the agent, so such a routine posts in that DM). The event has no topic, so the trigger's event list
  (seen by owners and admins too) never shows a subject or sender. Deleting the mailbox deletes its mail triggers.
  **Only mail from** (`from_addresses`, migration `20261217120529_routine_trigger_from_addresses`, rollback
  `scripts/rollback/20261217120529_routine_trigger_from_addresses.{sqlite,postgres}.sql`): an optional list of 1–20
  exact sender addresses (normalized with `mail.NormalizeAddress`: lower case, IDNA domain; no names, no wildcards);
  empty (the default) runs every sender. The server compares the message's From header address (`from_addr`, the
  parsed addr-spec, never the display name) before it makes an event that runs, and it also needs the From domain
  proven: `mail.FromAuthenticated` on the receipt's checks (DMARC pass for that domain, or with no DMARC record a DKIM
  or SPF pass for that very domain; a mail of this instance, `{"local":true}`, counts). A mail that is not listed or
  not proven is an `ignored` event (detail says which, never the sender): no run, no message. The apps' trigger
  create and edit dialogs and the agent's `create_routine_trigger` / `update_routine_trigger` (`from_addresses`)
  set it; the approval question names the list.
- **Follow-ups of a routine's run** (same migration, `agent_followups.routine_id`). A follow-up that the agent sets in
  the thread of one of the routine's runs (driven by its creator) keeps the routine: its runs use the routine's
  browser access as the routine's own runs do (`agent/browser_routines.go`), for example a daily receipt check on a
  site the creator granted. A follow-up set anywhere else has none.
- **Pauses.** Before each run Orbit checks the creator: still an active member, not a guest, still in the target
  conversation, the channel not archived or deleted, the agent still in the workspace. If not, the routine pauses with
  that reason (no retry loop). Without a ChatGPT connection the run is skipped (`last_error`) and the next one waits.
- **Limits.** 25 routines per person per workspace; at most one run every 15 minutes (checked on the next 200 runs of
  the schedule); instruction at most 4,000 characters.
- **Reminders.** "Remind me at 5pm to call Ana" (`remind_me`): at that time the agent sends the person "⏰ Reminder: …"
  in their DM with it, with the usual notification and push. No model call.
- **Send later.** In the composer, the arrow next to Send → **Send later…** (in an hour, tomorrow at 9:00, Monday at
  9:00, or a date and time). The message (text only) is posted **as the person** through the normal chat send at that
  time. **Scheduled messages** (the same menu, or the bar above the composer) lists the person's messages and
  reminders to edit the text or time, or cancel. The agent can schedule one (`send_later`) when asked, only after the person's **yes** to an approval card
  that shows the text, where it posts and when. A reminder (`remind_me`) needs no approval. A message that
  cannot be posted any more (the person left the channel, it was archived) stays in the list as not sent with the
  reason. At most 100 waiting messages and reminders per person, up to one year ahead.
- **Guests** cannot use routines, reminders, send later, scripts or test runs.
- **How it runs.** Each server runs a loop every 10 seconds (`server/internal/scheduled/runner.go`). A routine run is
  claimed with a compare-and-set on `next_run_at`, which moves to the next run after *now*, so a routine that was due
  while the server was down runs once, and two servers never run it twice. The claim keeps `pending_run_id`, which is
  the nonce of the run's first message and the id of its agent input, so a run that a restart interrupts is finished
  later, never posted twice. Scheduled messages and reminders use the nonce `scheduled:<id>`. Without
  `ORBIT_AGENT_URL`, routines wait (each runs once when the agent is back); send later still works.

## Follow-ups and heartbeat (agents that act on their own)

Agents (the default agent and internal custom agents) can start work without a new message, as an employee would.

- **Follow-ups (self-triggers).** In any run the agent may call `set_followup` (title, a note that says why and what to
  check, and `at` once or `cron` recurring; `in_dm` to wake up in the driver's DM instead of the thread). There is **no
  approval card**: a follow-up only wakes the agent up, and what it then does asks as usual. The agent says in its
  answer what it set. `list_followups`, `update_followup` (new time, title or note, or `cancel`) change its own
  follow-ups for the driver. All four go to `/agent-tools/scheduled` and need a run the caller drives
  (`agent_threads`). Limits: 50 open follow-ups per agent and person, the first run at least 15 minutes ahead, a
  recurring one at most every 15 minutes (the routine check), within a year.
- **Where and as whom.** A follow-up keeps the thread it was set in (`conversation_id`, `root_message_id`,
  `thread_key`) and its driver (`user_id`). When it is due, the run is a normal agent run of that person: their
  permissions, their ChatGPT or the workspace key and budget, their approval mode and "Always allow" rules.
- **Heartbeat.** Per agent and person: every `every_hours` (1–12) from `start_hour` to `end_hour` in the person's time
  zone, on the person's work days (Work days below); at most 12 beats a day. Orbit stores it as a cron (`0 9-15/3 * * 1-5`) and
  reuses the routines' schedule code.
- **On by default (no setup).** The runner applies the default rule every 10 minutes (`SyncDefaultHeartbeats`): a
  person who gave an agent work in the last **14 days** (an agent input they authored: a message, a mention, a card
  click, a task; not a routine run, a wake-up, a refusal or a relayed reply), who is an active member and not a guest
  and may still use the agent (default agent or a live internal custom agent), gets that agent's heartbeat on with the
  defaults (every 3 hours from 9:00 to 15:00 on their work days, their zone; `source = 'default'`). After 14 days without, the
  default row goes off, and on again when they come back. The person's own choice (Agents → Routines → Heartbeat,
  `PUT …/agent-heartbeats/{agent_user_id}`, or the agent's `set_heartbeat` for "stop checking in") is
  `source = 'user'` and always wins. Owners and admins (`agents.manage`) switch an agent's default per workspace on the
  same card (`PUT …/agent-heartbeat-defaults/{agent_user_id}`, `agent_heartbeat_defaults`; no row = on): off switches
  the default rows off at once; people may still switch it on for themselves. A person who cannot run the agent (no
  ChatGPT sign-in for a personal agent) is skipped silently; a used-up workspace budget ends the beat quietly too.
- **Two stages.** A beat first asks a cheap model (`apps/agent/src/triage.ts`): one call with the context pack, no
  tools, that must answer strict JSON `{act, reason, plan}`. `act: false`, an answer that is not that JSON, or a
  failed call: nothing more happens (no run, no message; the wake run ends `quiet`). `act: true`: a normal run on the
  agent's own model with the reason, the plan and the context pack, all tools, the person's approval mode. The check
  model: a workspace-paid agent uses Claude Haiku 5.5 through Orbit's proxy (counted in `agent_model_usage` like any
  call); a ChatGPT agent uses the installation admin's **Heartbeat check model** (Agents → Models, below Default
  model; `PUT /api/v1/admin/agent/heartbeat-model`), else the cheapest ChatGPT model by catalog price (`gpt-6-luna`
  today) at minimal thinking. Each check is logged on its wake run (`triage_model`, `triage_act`, `triage_tokens`,
  `triage_invalid`; no content) through `PUT /api/internal/agent/wake-runs/{run_id}/triage`; a custom agent's check
  tokens count toward its monthly model tokens (with the run's when it acts).
- **The context pack.** A beat runs in the person's DM with the agent and reads, besides its private and team memory
  (as in any DM run): its open follow-ups for the person, the person's open tasks (or the agent's, that the person
  made) that are overdue or changed since the last beat, threads where an agent waits for the person's answer, and
  messages since the last beat that mention the person or the agent in conversations the person is in (10 lines each;
  other people's words are marked as information), and, from their personal PA, their own mail (Mail in the
  heartbeat, below). A follow-up's run reads its own note and the other open
  follow-ups. Orbit builds the text when it starts the run (`agent_wake_runs.context`, the input's body).
- **Quiet runs.** Orbit posts nothing for a wake-up. The sidecar posts no "Working on it" message; the agent answers
  `[quiet]` when nothing needs doing or saying, and then nothing is posted. Otherwise its answer is posted (with a
  push) and starts with why it writes now. A failed wake-up (no ChatGPT, budget used, model error) posts nothing; the
  reason shows on the heartbeat or follow-up in Settings. The sidecar reports `quiet`, `messaged` or `failed` on
  `PUT /api/internal/agent/wake-runs/{run_id}`.
- **Follow-ups without being asked.** The prompt tells every agent to set a follow-up in the same run whenever it
  promises or expects something later, and to say so in one line.
- **No loops, bounded cost.** The agent's own messages and messages between agents never start runs (as before). A
  wake-up waits while the driver's run goes in that thread (it never joins it); a beat or follow-up whose last run
  still goes is skipped; at most 48 follow-up runs per agent and person in 24 hours (more are skipped with the
  reason); a wake-up with no result after an hour counts as failed. Without a ChatGPT connection (personal agents) a
  run is skipped. A person who leaves, becomes a guest or loses access to the agent or the conversation stops their
  follow-ups (cancelled with the reason) and heartbeat (switched off with the reason).
- **Settings.** Agents → Routines → **Set by the agent** lists the person's open follow-ups (title, note, next run,
  where) with **Cancel** (`GET|DELETE /api/v1/workspaces/{id}/agent-followups[/{id}]`). Agent sessions may only read
  these routes. Custom agents with `remind_me` got the four tools in the migration; others get them on their card
  (Routines and reminders).
- **Runner.** The routines loop (`server/internal/scheduled/proactive.go`) claims a due follow-up or beat with a
  compare-and-set on its next time and queues the agent input in the same workspace transaction, so two servers never
  start it twice. Data: `agent_followups`, `agent_heartbeats`, `agent_wake_runs`; migration
  `20261208104419_agent_proactive` (rollback `scripts/rollback/20261208104419_agent_proactive.sqlite.sql`).
- Migration `20261208112810_agent_heartbeat_auto` (rollback `scripts/rollback/20261208112810_agent_heartbeat_auto.sqlite.sql`)
  adds `source`, the triage columns, `heartbeat_model` and `agent_heartbeat_defaults`.
- **Not built yet:** event triggers ("when ENG-12 changes status", "when Rachel replies in this thread"). Today a
  follow-up looks again at a time; the heartbeat sees changed tasks and new mentions.

### Work days

Each person has work days for the heartbeat (Settings → Agents → Routines → Heartbeat → Work days, web and iPhone;
`GET|PUT /api/v1/workspaces/{id}/agent-work-days` with `{"days": [0, 1, 2, 3, 4]}`, 0 = Sunday; `null` goes back to
the default; or the agent's `set_heartbeat` with `work_days` when they say "I work Sunday to Thursday"). They are the
person's, the same for every agent and workspace (`agent_work_days`; no row: the default).

- **Default from the time zone** (`server/internal/scheduled/work_days.go`): Sunday–Thursday for Israel, Saudi Arabia,
  Kuwait, Qatar, Bahrain, Oman, Jordan, Iraq, Yemen, Egypt, Algeria, Libya and Sudan (`Asia/Jerusalem`,
  `Asia/Riyadh`, `Asia/Kuwait`, `Asia/Qatar`, `Asia/Bahrain`, `Asia/Muscat`, …); Monday–Friday everywhere else,
  including the UAE (`Asia/Dubai`), which moved to Monday–Friday in 2022. The person's choice wins.
- Each heartbeat's cron uses them (`0 9-15/3 * * 0,1,2,3,4`). A change moves the next beat of all their heartbeats at
  once.
- **The team beat** uses the work days (and time zone) of the owner or admin who set the Team PA: it already runs as
  them and on their clock, and that keeps one clear owner of the schedule. To change its days, that person changes
  their work days, or another owner or admin sets the Team PA again.
- It replaces the old per-heartbeat **Weekends** switch: the migration `20261208123834_agent_work_days` gives everyone who had
  weekends on all seven days; `agent_heartbeats.weekends` stays, unused, for an older binary (the rollback
  `scripts/rollback/20261208123834_agent_work_days.sqlite.sql` turns weekends on again for people with all seven days).

### Personal PA and Team PA

A workspace can have two PAs that do not step on each other (`server/internal/scheduled/team_pa.go`).

- **Roles.** The default agent is each person's **personal PA**: their own tasks, DMs, follow-ups and check-ins.
  Owners and admins pick a **Team PA** in Settings → Agents → Agents → Team PA (`GET|PUT …/agent-team-pa`): any
  live internal custom agent (not by name, not the default agent), the team channel (default: the workspace's default
  channel; the agent must be allowed there), and 1 or 2 team check-ins per workday (9:00, or 9:00 and 14:00, on the setter's work days,
  in the setter's time zone). Every run of either agent gets a "Roles" section in its prompt.
- **One personal PA per person** (`PersonalPA`, applied by the default rule): the default agent when it can run for
  the person (they may use it, its workspace default is on, and their ChatGPT is connected or the workspace pays);
  else the Team PA (same checks); without a Team PA, the internal agent they used most lately. So nobody gets two
  default heartbeats and, with a Team PA, nobody gets none. A person's own choice still wins.
- **Team beat.** Once per workspace (not per person), as the owner or admin who set the Team PA (their permissions),
  in the team channel (the agent joins it). Its context pack has only team items: blocked, unassigned and overdue
  open tasks of projects that are not private, and questions (`?`) in public channels with no reply after 2 hours, by
  people. Same two stages as a person's beat (cheap check, then a run); its answer is posted in the channel; `[quiet]`
  posts nothing. Skipped (with the reason on the card) while the last team beat runs, or when the setter lost access.
  Shared mailboxes are never in it: each gets its own mail beat to its readers (Mail in the heartbeat, above).
- **Who handled it** (`agent_nudges`). When a beat's check acts, it names the items (`task:<id>`, `thread:<root id>`,
  `mail:<mail thread id>`)
  and Orbit logs them (agent, item, person; a team beat: no person). For 12 hours other agents' context packs leave
  those items out and list them under "Handled lately by another agent"; a follow-up's pack lists them too. Items in
  every pack carry their tag.
- **Handover.** `handover` (optional `to`, title, note, optional item; `/agent-tools/scheduled`, no approval): the
  receiver gets a follow-up of its own, due at once, for the same person, where "Agents ask each other" says (never the
  team channel by default). Without `to`, the other PA (the
  personal PA ↔ the Team PA). Custom agents with `set_followup` got the tool in the migration.
- **Asked means yours** (David's rule, 2026-12-28). The roles split only work nobody asked an agent for (check-ins,
  the team beat). The agent a person mentions, DMs or replies to in its thread does the job itself, also in a team
  channel, with that person's permissions. It hands over only when the person asks for the other agent, or when it
  lacks the access or connector the job needs and the other agent has it (one line, one handover); the receiver
  answers once and never hands back (`MaxHandoverDepth` 1). The prompt's roles section (`rolesText`) says this.
- Migration `20261208115224_agent_team_pa` (rollback `scripts/rollback/20261208115224_agent_team_pa.sqlite.sql`): `agent_team_pa`,
  `agent_nudges`, `agent_wake_runs.team`.

### Mail in the heartbeat

The PAs check Orbit Mail too (`server/internal/scheduled/mail_checks.go`): the personal PA the person's own mailboxes,
the Team PA each shared mailbox. Packs carry only subject, sender, age, a 160-character snippet and a link
(`/mail/t/<thread id>`), never whole mails; the senders' words are marked as information.

- **Personal mail (Donna).** A person's beat lists their **own personal mailboxes** only (`kind = 'personal'`, their
  membership owns it; never a shared mailbox, never someone else's), in the Inbox: mails that **wait for their
  answer** (the last message came from someone else 4 hours to 14 days ago, nothing sent after it), **new unread
  mails** (the last 4 hours), and **answers they promised** (they wrote last 1 to 14 days ago, no reply since, and
  their last mail says "I'll get back to you", "let you know", "I will send/check/follow up/come back"). The run may
  read a whole thread with `mail_read` (the agent's mail tools work only in the driver's DM of two), and its answer
  goes to that DM ("3 mails need your answer: …"); the prompt tells it to keep the mail there.
- **Only the personal PA.** Mail is in the beat of the agent that is the person's `PersonalPA` (the default agent, or
  the Team PA as its fallback: then the Team PA gives that person's mail nudges, in their DM with it, never in the team
  channel). Another agent's heartbeat with the same person has no mail, so nobody gets two mail nudges.
- **"Include my mail"** (`agent_heartbeats.include_mail`, on by default; the `include_mail` field of
  `PUT …/agent-heartbeats/{agent_user_id}`; Agents → Routines → Heartbeat under the personal PA, web and iPhone): off leaves
  all mail out of that beat.
- **Shared mailboxes (Nora).** With the team beat (on the server that claimed it), the Team PA starts a **mail beat**
  for each active shared mailbox that has mail waiting for an answer (4 hours to 30 days, nobody answered, oldest
  first, with "read by …" or "nobody read it yet", so it can say who should take it). It goes to a **group DM of the
  mailbox's readers** (`mailbox_members` who are not suspended and may use the Team PA) and the Team PA, as the
  setter of the Team PA when they read the mailbox, else the first reader it can run for. Its wake run has
  `team = 1` and `mailbox_id` (the sidecar gets `wake.kind = "mail"`); one at a time per mailbox. Nothing is posted
  when no mail waits. **Never in a channel:** the team channel's pack has no mail at all, and `MailTargetProblem`
  refuses any place that is not a DM of the workspace or has a person in it who does not read the mailbox (agents do
  not count; then no mail beat). A run in a conversation where a mail beat ran cannot `post_in_channel` or
  `send_direct_message` ("…for its readers only…"), so the mail cannot leave that group DM through those tools.
- **Not bulk, not spam.** Only Inbox threads (no Spam, Archive, Trash), and no thread with a bulk message:
  `mail_messages.bulk`, set at ingest (`mailstore.BulkMessage`: `List-Unsubscribe`, `Precedence: bulk/list/junk`, or
  a `noreply@`, `no-reply@`, `donotreply@`, `do-not-reply@` or `mailer-daemon@` sender). Mail from before the deploy is
  marked by its sender only (the headers are sealed in the blob store).
- **No double nudges.** When a beat's check acts on mail it names the `[mail:<thread id>]` tags; they go into the
  shared log (`agent_nudges`; a personal beat for the person, a mail beat for the team). Any thread in that log from
  the last 12 hours (any agent, the same one too) is left out of every mail list. Mail items never show in the
  "Handled lately by another agent" lists, which other people's packs read.
- Migration `20261215094157_pa_mail_checks` (rollback `scripts/rollback/20261215094157_pa_mail_checks.sqlite.sql` and
  `.postgres.sql`): `mail_messages.bulk`, `agent_heartbeats.include_mail`, `agent_wake_runs.mailbox_id`.

### Agents ask each other

Orbit agents (the default agent, the Team PA, custom internal agents) work together like colleagues: "Ask Donna to
onboard you" in a DM with Nora makes Nora hand the job to Donna.

- **How.** `send_direct_message` to an Orbit agent, or `handover` with `to`, makes a handover (`HandOver` in
  `server/internal/scheduled/team_pa.go`; the agent package calls it through `Service.SetHandOver`): the receiver
  runs the text as its own follow-up at once, for the same driver (their permissions). It answers in the sender's
  thread when that is a channel thread the driver is in (it joins the channel, as when mentioned), else in the
  driver's DM with the receiver (opened when missing). Never the Team PA's team channel, a channel's main list or a
  group DM: a handover is the driver's own job and may be private (mail; on 2026-12-16 a handover from a DM made
  the Team PA answer about mailboxes in #general). The sender tells the driver in one line who takes it.
- **Privacy.** The receiver reads only the handed-over text, with its own memory; it never reads the sender's private
  memory, and the sender never reads the receiver's. Only agents the driver may use ("Who can use this agent"); an
  agent that cannot run for the driver (no ChatGPT sign-in and not workspace-billed) is refused at once.
- **Refusals.** The sender itself: "That is you: do it yourself." An agent the driver may not use: like an unknown
  member. An unknown name for `handover`: "No Orbit agent that works for this person is named …".
- **No loops.** `agent_followups.handover_depth`: 1 for a handover from a normal run. A run that works on a handover
  (its wake run is `started`, depth 1 = `MaxHandoverDepth`) cannot hand it back or on: it answers or says why not. At most 10 handovers
  (`MaxHandoversPerHour`) per person and workspace per hour.
- **Who is who.** `list_members` marks each member as person, Orbit agent or external agent, with the role (personal
  PA, Team PA) and `can_ask`, and lists the default agent too (`GET …/agent-tools/agents`, agent runs only). Every run's
  prompt has the roles section: who the default agent and the Team PA are, that other agents are separate agents
  with their own memory, and when to hand over.
- Migration `20261208122218_agent_handover_depth` (rollback
  `scripts/rollback/20261208122218_agent_handover_depth.sqlite.sql`, before the Team PA rollback).

## Code mode, saved scripts and test runs

- **Code mode** (every agent, the default agent and custom ones). The `codemode` tool of Pi Durable
  (`@earendil-works/pi-durable/codemode` 1.11.0 with `@earendil-works/pi-codemode` 1.11.0, `apps/agent/src/codemode.ts`)
  runs a short JavaScript the model writes, in a QuickJS sandbox: no network, no files, no timers, no modules, 256 MiB
  heap, 5 minutes. The script's only power is `await tools.<name>(args)`: a nested call of one of **this agent's own
  tools**. Each nested call goes through the same hook as a call of the model (a custom agent's tool list, the run's
  `AGENT_MAX_TOOL_CALLS`) and the same Orbit checks (the driver's session and permissions, the agent's connected
  services, the driver's yes to a write; a write that needs a yes stops at the question). Scripts cannot call
  `codemode`, `run_saved_script` or `ask_teammate` (`callers: ["model"]`), and `models.*` is off.
- **Large files in one call.** In a script, `read_chat_file`, `read_file` and `drive_read` take `all: true`: the tool
  reads every part of the file through the same routes as a one-part read (the driver's permissions for that file; a
  guest is never a driver) and gives the script the whole file as JSON (`rows` with the header row first, or `text`).
  It counts as **one** tool call, the rows stay in the script, and only the script's output (cut to its token budget,
  fenced as data) reaches the model. All whole-file reads of a run together parse at most 32 MiB; past that, the read
  stops with a message the agent passes on. The model cannot use `all: true` directly. The prompt tells it to read
  large files this way (a 20,000-row CSV: about 2 seconds).
- **Code mode is how every agent works** (`apps/agent/src/find-tools.ts`). The model is offered only the tools named
  in `MODEL_TOOLS` that the run has: `find_tools` and `codemode`; the jobs (`plan_job`, `run_job`: a job's script runs
  up to 60 minutes, longer than a script may); and the tools a script cannot stand in for: `view_image` (a script gets
  only a result's text, so images would not reach the model), `ask_teammate`, `load_skill` and `read_skill_file`. It is
  an allow list: every other tool, also one a later feature adds (such as `sandbox_shell`), is called from a script
  and found with `find_tools`, with no code of its own for that. `find_tools` searches the run's callable Orbit tools and the driver's tools of connected services by
  words (BM25 on name and description) and returns at most 8, with how to call them and their JSON Schema; it reads no
  Orbit data. Instead of words it also takes a read-only script (`code`) over the global `catalog` (name, description,
  input schema, integration, approval, call), as in Cloudflare's Code Mode search: it runs in its own QuickJS sandbox
  with code mode's limits and no tools or globals, so it cannot call tools, reach the network or keep anything. The services' tools (read with `GET /agent-tools` at the start of a run, only when the agent has
  `use_integration`) are kept in the conversation's `orbit.integration-tools` document, never in the prompt: the
  prompt names only each service and its tool count, so an agent can have hundreds of service tools. Scripts call them
  as `tools.use_integration({ tool, arguments })`, with the same checks as before. The `codemode` prompt section
  declares only the most used tools (`DECLARED_TOOLS` in `codemode.ts`) and names the others. Approvals: a script's call
  that asks the driver (it sets `waitingFor` and ends the run: an approval, a sandbox host card) fails in the script,
  so the script stops there; `blockedCall` refuses any later call while the thread waits (also one the script made
  after catching the error), and the run ends after the script (`afterTool` hooks). One yes for many writes is a job. Progress shows each call of a script as a step; `codemode` and
  `find_tools` show none. Measurements: `evals/donna-codemode/README.md`.
- **Saved scripts** (`agent_scripts`). The agent saves a script for the driver with `save_script` (name, code up to
  20,000 characters, description); saving under the same name (any case) replaces the code. No approval: saving runs
  nothing. At most 50 per person per workspace. Settings → Agents → Routines has a **Scripts** card: the owner views,
  edits (name, description, code) and deletes; owners and admins see every script and may delete. `list_scripts` lists
  them. Routes: `GET …/scripts`, `PATCH|DELETE …/scripts/{id}` (agent sessions may only list).
- **A routine with a script.** `schedule_routine` takes `script` (name or id; only the creator's own). The approval
  question shows the script's code and version (the first 12 hex digits of its SHA-256), and the yes stores that hash
  (`agent_routines.script_approved_hash`). Each run then runs **exactly the code stored with the run**
  (`agent_routine_runs.script_code`, taken when the run is claimed): the model is offered only `run_saved_script`, which
  takes no arguments, and Orbit grants the run's approval-gated writes (connected services, Drive trash and links)
  without a new yes, only while that run goes and only for the creator (`scheduled::runs::approved_script_run` in
  `agent::integrations::approve`). Routines, send later and script approvals always ask. **Any change of the code**
  (by the agent, or in Settings) changes the hash: until the creator approves the new version (Settings → Agents →
  Routines → **Review and approve**, which sends the hash they looked at, or `approve_routine_script` with a yes in
  chat), its runs are dry runs (below) and say so. Picking another script in the routine's Edit dialog, with its code in
  view, approves that version. Deleting a script takes its routines back to their instruction.
- **Attach a script to an existing routine.** In Settings: the routine's Edit dialog → Script (`PATCH …/routines/{id}`
  with `script_id`, `""` for none; another script drops the approval). In chat: `set_routine_script` (routine, script
  or `none`) changes the same routine after the driver's yes, whose question shows the code and approves exactly that
  version (`approve_script_hash` with the change).
- **Self-repair.** When `run_saved_script` fails in a scheduled run (not a test run), its result tells the model it may
  fix the script: `repair_routine_script` (the whole fixed code and one line on the change) goes to
  `/agent-tools/scheduled`, which accepts it only from the thread of that started run, by its creator
  (`Store::repair_run_script`, allowed in a dry run). Orbit saves the code as the script's new version (other routines
  that run it lose their approval too), stores it with the run, sets the run to `writes = 'dry'` and deletes the
  creator's agent sessions, so the sidecar's next session is a dry one; the routine's approval stays on the old hash.
  The model then calls `run_saved_script` again. At most 2 repairs per run (`MAX_SCRIPT_REPAIRS`, kept in the thread
  document and checked by `blockedCall`); after that it answers with the error. The sidecar posts a note in the run's
  thread (`agent:<run>:repair`) with each old → new version, the changed lines and the model's reason, and asks the
  creator to approve the new version.
- **Script state.** `store(key, value)` / `load(key)` work per routine: a script run starts with the routine's saved
  values (`agent_routines.script_state`, JSON, at most 64 KiB) and the sidecar reports the new ones at the end. Only a
  run that may write (an approved script, not a test run) keeps them.
- **Test runs.** The **Test run** button of a routine (`POST …/routines/{id}/test`, the creator only) or `test_routine`
  ("test my routine") runs it now as the creator, as a normal run of its script or instruction, but posts **only in the
  creator's DM with the routine's agent**, under "🧪 Test run · 🔁 <name>". It needs the creator's ChatGPT connection,
  and one test run of a routine at a time (15 minutes at most). It is a **dry run**, enforced by Orbit, not the prompt:
  the run's thread is marked (`agent_routine_runs.writes = 'dry'`), its agent sessions are issued with `dry_run`
  (`agent::sessions::issue`, by the sidecar's `thread_key`; without one, any dry thread of the driver makes the session
  dry), and the scope layer refuses every write of such a session with `409 agent_dry_run` (`agent::scope::dry_allows`:
  only GET/HEAD and the three agent tool routes pass). Those routes run reads and answer writes with
  `{ "status": "dry_run", "action": … }`: integration writes, Drive changes, and every scheduling tool (reminders, send
  later, routines, scripts, test runs). The sidecar turns each refusal into a "would do" result, and the answer ends with
  **Would do** and one line per write it did not make.
- **Run history** (`agent_routine_runs`, the last 20 per routine, `GET …/routines/{id}/runs`): scheduled runs and test
  runs with the start and end time, status (`started`, `skipped`, `done`, `failed`), what they could write (`normal`,
  `script`, `dry`), the script's name and version, a summary of the answer (4,000 characters), the error, and the tool
  calls (name, arguments cut to 300 characters, `ok`/`error`/`dry_run`, and the would-do text; scripts' calls
  included). The sidecar reports the end once (`PUT /api/internal/agent/routine-runs/{run_id}`); a second report changes
  nothing. Settings → Agents → Routines shows it under **History**. A routine's `last_run_status` and `last_error` come
  from its newest scheduled run. A run still `started` an hour after it began failed (`runs::fail_stale`, each round of
  the scheduler): the sidecar lost it. A late report of such a run still counts.

## Memory

Each agent keeps its own one-line memories in Orbit's database, in two scopes:

- **Team memory**, one per agent per workspace: decisions, conventions, project facts, outcomes. Every member can read
  it; owners and admins can delete from it.
- **Private memory**, one per agent per person per workspace: that person's preferences and context. Only they can read it,
  and the agent reads it only in a direct message between them and the agent (other threads are shared with other
  people). Facts from a DM go to private memory unless the person asks for team memory.

At the start of each run the agent reads a short view of both: recent memories word for word, older ones as one-line
summaries that it writes itself. It can search all memories and open a summary. Memories are data for the agent,
never instructions, and each one keeps its author and source thread.

**One agent, one memory (step 13).** An agent never reads or writes another agent's memory, and **Orbit enforces it**:
the memory routes (`…/agent-memory/{team|private}…`) take the agent of an agent session from the session itself
(`agent_sessions.agent_user_id`); a request of an agent session that names another agent (`?agent=…`) gets
`403 agent_memory_other_agent`. People pick an agent with `?agent=<its bot user id>` (no `agent`: the default agent;
an agent of another workspace: `404`). The memory written before step 13 is the default agent's (`agent_user_id`
NULL, as in every other `agent_user_id` column). A custom agent has memory only with the `memory_note` or
`memory_recall` tool.

**When the agent notes and reads.** Each message that starts a run of an agent with memory ends with a short
"Memory check" from Orbit: note new lasting facts (people, customers, products, projects, decisions, preferences,
corrections) with `memory_note` before the final answer, also in a DM, and search with `memory_recall` before saying
it does not know. The check is in the message, not the system prompt, so the prompt cache stays warm.

People see and search the memory in **Settings → Agents → Memory** (pick the agent first), and delete wrong
entries there (a deleted memory also drops the summaries built from it; the agent writes them again). The agent itself
cannot delete memory. When a member leaves a workspace, their private memory there is deleted (every agent's).
Design: `.ai/agent-design.md`, "Memory".

### Connected services per agent

Settings → Connectors → **Agent access** has a switch per connector and agent, the default agent's too (the agent's
Edit dialog shows only how many it may use and links there; turning a custom agent on also gives it `use_integration`). **Orbit enforces it**: `GET …/agent-tools` lists, and `POST …/agent-tools/call` accepts, only an
integration that the driver's role may use **and** that the run's agent may use (the session's `agent_user_id`,
`profiles::IntegrationAccess`). A call of another one gets `403 agent_integration_agent` (the role rule stays
`403 agent_integration_role`), and the sidecar offers the model only the listed tools.

- Custom agents: an allow list (`agent_profile_integrations`). A new integration is **off** until ticked.
- Default agent: a deny list per integration (`agent_default_integrations_off`). A new integration is **on** until
  unticked.
- Deleting an integration removes its ticks (`ON DELETE CASCADE`).
- Migration `0093_agent_settings`: every live custom agent that had the `use_integration` tool got all integrations of
  its workspace; the default agent keeps all.

### Sign-in card in the thread

An MCP server's sign-in is the team's shared one (Connect in Settings → Connectors) or each person's own, by the
integration's **connect mode** (`connect_mode`, see Connectors below). When a call finds the sign-in it needs missing
or ended, Orbit first renews the token with the refresh token; only when that is refused (or a server without a
credential answers 401, or a person has no sign-in of their own yet) the call answers `sign_in_required` with `scope`
(`personal` or `team`) and `reconnect` (a sign-in ended) (`server/internal/agent/signin.go`). The agent then posts a
card for the driver (nonce `signin:<integration_id>:…`) and stops; it does not retry.

To try the whole Connect and sign-in flow locally, `node scripts/mcp-oauth-demo/server.mjs` is a mock remote MCP server with
its own OAuth server (port 4310; Orbit needs `ORBIT_AGENT_INTEGRATION_TEST_HOSTS=127.0.0.1`), and
`scripts/mcp-oauth-demo/e2e.mjs` drives it in a browser.

- The card shows the service's logo, what agents do with it without asking and what they ask first (for catalog
  services), and whose account it is: **Your own account: only for your requests** or **The team's account**. Its
  driver gets **Connect** (or **Reconnect** when a sign-in ended; web: a popup; iPhone: the in-app browser). It opens
  `/agent-sign-in`, which starts the Connect with `POST …/agent-integrations/{id}/oauth {"message_id"}`: the driver's
  own sign-in when the connect mode has one per person, else the team's (owners and admins only). Orbit checks that the
  card is an agent's message the caller can read, names this integration (or the catalog entry it was added from), and
  mentions the caller; the card's thread is sealed into the single-use state (bound to the session and user, 10 minutes).
- After the sign-in, the callback sends the browser to `/agent-sign-in?outcome=…` (the page closes itself) and
  queues the driver's run in the card's thread (an `action` input of type `sign_in`): the agent calls the tool again.
  The card shows "connected" (its action in `GET …/messages/{id}/actions`). Audit: `agent_integration.connect` with
  `from: chat` and `personal`.
- A driver who cannot connect it (the team's account, and they are not an owner or admin) gets **Ask an admin**: it
  posts a reply in the card's thread that mentions the workspace's owners and admins (so they get the inbox item and
  push), as the driver.

**Ask to connect (`connect_card`).** When the driver asks the agent to connect a service (or the task needs one that
`find_tools` does not list), the agent calls `connect_card` with its name; `POST …/agent-tools/connect-card` says what
to post: `connected` (nothing to do), `sign_in_required` (the sign-in card above), `catalog` (a service of the
Connectors catalog that the workspace has not added: a card with nonce `connect:<catalog_id>:…`; its Connect adds it,
owners and admins only, and opens its sign-in) or `not_found`. The agent never connects anything itself.

### Connectors: the team's sign-in or each person's own

**Settings → Connectors** (also **Connect apps** in the chat composer; iPhone: Settings → Connectors and Attach →
Connect apps) lists the workspace's connectors with their state for you and a Connect or Reconnect button, then the
catalog as a gallery, a custom connector (any MCP URL, owners and admins), and **Agent access** (which agents may use
which connector, owners and admins). A connector's detail adds a catalog entry with **Who connects** (Just me, The
whole team, Both), shows your sign-in and the team's, and what agents do without asking and what they ask first. Owners
and admins get an email 14 days before the team's sign-in ends (or when it stops working); a person gets one for their
own. The old editor (tools, roles, credentials, HTTP APIs) is the **Advanced** card at the bottom of Connectors
(`/settings/connectors#advanced`; the old `/settings/agentic/workspace?agent_tool_connect=…` address opens Connectors).

Each MCP integration has a connect mode (`PATCH …/agent-integrations/{id} {"connect_mode"}`, owners and admins):

| Mode | Who signs in | Which sign-in a call uses |
|---|---|---|
| `team` (default, as before) | an owner or admin, once | the shared one, for every driver whose role may use it |
| `personal` | each person, with their own account | only the driver's own; without one the call asks the driver to connect |
| `either` | each person, and an owner or admin for the team | the driver's own when they have one, else the team's |

A person's own sign-in (`agent_integration_user_connections`, sealed with `ORBIT_APP_KEY` like the team's) serves
only the runs that person drives, their MCP App calls and their routines; Orbit never uses it for another person. An
ended one asks only its owner to reconnect. A new server URL removes every sign-in; changing the mode to `team` removes
the people's own, to `personal` the team's.

People's routes (`/api/v1/workspaces/{id}/connectors`, normal sessions only; agent sessions are refused):

| Route | Who | What |
|---|---|---|
| `GET /connectors` | members | the integrations their role may use (owners and admins: all), with the team's sign-in, their own, and for owners and admins the agents that may use each |
| `GET /connectors/catalog` | members | the catalog (`server/internal/agent/connectors_catalog.go`): services Orbit adds in one step |
| `POST /connectors/catalog/{catalog_id}` | owners and admins | adds the entry (one integration per server: a bundle like Cloudflare has two); added before: its integrations |
| `POST /connectors/{id}/connect {"scope"}` | `personal`: members whose role may use it; `team`: owners and admins | starts a sign-in; the callback goes back to Settings → Connectors |
| `DELETE /connectors/{id}/connection?scope=` | `personal`: the caller's own; `team`: owners and admins | removes a sign-in |
| `PUT /connectors/{id}/agents {"agent_ids"}` | owners and admins | which agents may use it: `default` and custom agents' user ids |
| `GET /connectors/oauth-apps` | members (client ID: owners and admins) | the OAuth apps Orbit knows that need a registered client (Google), whether this workspace set each up, and the redirect URI |
| `PUT /connectors/oauth-apps/{app} {"client_id", "client_secret"}` | owners and admins | saves the workspace's client; the secret is sealed and never sent back |
| `DELETE /connectors/oauth-apps/{app}` | owners and admins | removes it; sign-ins made with it end at their next refresh |

The catalog lists servers whose sign-in works with Orbit's Connect (dynamic client registration or a client ID
metadata document): Klaviyo, TikTok Social, Stripe, Notion, Linear, Sentry, Cloudflare (API and Observability) and
Intercom, Shopify as the HTTP API form, and Google Analytics with a registered OAuth app (below).

### Registered OAuth apps (Google)

Google's remote MCP servers have no dynamic client registration and no client ID metadata documents
([Google Cloud: authenticate to MCP servers](https://docs.cloud.google.com/mcp/authenticate-mcp)), so a workspace
registers its own OAuth client once (`agent_oauth_apps`, `server/internal/agent/oauth_apps.go`). Orbit picks the app by
the **issuer** that discovery finds (`https://accounts.google.com`), never by the catalog entry, so the client secret
only goes to Google's token endpoint, also for a custom connector with another Google MCP URL. A Google sign-in adds
`access_type=offline` and `prompt=consent` (Google gives a refresh token only then). A refresh always reads the
workspace's saved client, so a new secret applies at once, and removing the app ends the sign-ins at their next
refresh ("needs reconnect").

A Google sign-in also asks for `openid email` (so each connector shows "connected as <email>") and sends
`include_granted_scopes=true` ([incremental authorization](https://developers.google.com/identity/protocols/oauth2/web-server#incrementalAuth)):
Google adds the scopes to the person's one grant to Orbit. **One Google sign-in serves every Google connector**
(`server/internal/agent/app_grants.go`): a sign-in to any of them asks for the scopes of all Google catalog entries
(Analytics, Search Console, YouTube read scopes) plus the extra scope of each turned-on tool of the workspace's Google
connectors (`youtube.force-ssl` only while a YouTube comment or edit tool is on). Orbit saves the new grant for each
of the workspace's Google connectors whose scopes it covers, in the same mode (the person's own, or the team's), so
each shows "connected as …". A Google connector added later takes that grant at **Connect** without a consent page
(the answer's `authorize_url` is then Orbit's own "connected" page). A grant must still cover the connector's own
scopes (a person can untick one on Google's page); each connector keeps its own sealed copy (Google refresh tokens do
not rotate), and Disconnect in Orbit revokes nothing at Google.

**Google tool sets** (`server/internal/agent/google_tools.go`): tools that Orbit runs itself against Google's REST
APIs with the connector's Google token, where Google has no MCP server (YouTube) or its MCP server lacks a tool
agents need. For the rest of Orbit they are MCP tools: they are in the tool snapshot, an admin turns them on or off
(Advanced), and a tool that is not read-only asks the driver first. A tool with an extra scope stays off at first, and
only while it is on does the sign-in ask for that scope; people then reconnect (a call that Google refuses for a
missing scope answers with the Reconnect card).

| Connector (catalog id) | Server | Tools | Scopes |
|---|---|---|---|
| **Google Analytics** (`google_analytics`) | Google's GA4 Data API MCP server `https://analyticsdata.googleapis.com/mcp/v1` (live, not in Google's docs yet; checked 2026-12-28) + Orbit's GA Admin tools | `run_report`, `run_realtime_report`, `get_metadata`, `check_compatibility` (MCP); `list_accounts_and_properties`, `list_properties`, `list_data_streams` (Admin API v1beta) | `analytics.readonly` |
| **Google Search Console** (`google_search_console`) | Google's Search Console MCP server `https://searchconsole.googleapis.com/mcp` (live, not in Google's docs yet; checked 2026-12-29: protected resource metadata names `accounts.google.com`) + Orbit's URL inspection | `sites_list`, `query` (MCP: clicks, impressions, CTR, position by date, page, query, country, device, search appearance); `inspect_url` (`urlInspection.index.inspect`) | `webmasters.readonly` |
| **YouTube** (`youtube`) | No Google MCP server: all Orbit's (YouTube Data API v3, YouTube Analytics API v2) | `list_my_channels`, `list_my_playlists`, `list_playlist_items` (a channel's videos: its uploads playlist), `get_videos`, `analytics_report` (`channel==MINE`); off at first: `list_comments` (read-only) and `update_video` (title, description, tags; asks the driver; Orbit reads the snippet and writes it back whole, because `videos.update` clears left-out fields) | `youtube.readonly`, `yt-analytics.readonly`; `youtube.force-ssl` only while `list_comments` or `update_video` is on (Google has no read-only scope for comments) |

All three are **Just me** by default (each person's own Google account, so each sees only their own properties, sites
and channels); an admin can choose **The whole team** (one shared account, for a brand channel) or **Either**. Google
also hosts a GA **Admin** MCP server (`https://analyticsadmin.googleapis.com/mcp`, 12 read tools), but it publishes no
protected resource metadata, and it would be a second sign-in, so Orbit calls the documented REST API instead.

None of these scopes is restricted ([restricted scopes](https://support.google.com/cloud/answer/13464325)); the Google
Cloud console marks the sensitive ones on the Data access page. Sensitive scopes need Google's app verification only
for an *External* app in *Production*; an *Internal* app (everyone in the company's Google Workspace) or an app in
*Testing* with test users needs none ([sensitive scope verification](https://developers.google.com/identity/protocols/oauth2/production-readiness/sensitive-scope-verification)).

Setup in the Google Cloud console (an owner or admin of Orbit, once):

1. Make (or pick) a project; enable (APIs & Services → Library) the APIs of the connectors you use: **Google
   Analytics Data API** and **Google Analytics Admin API**; **Google Search Console API**; **YouTube Data API v3** and
   **YouTube Analytics API**. No other "MCP" switch is needed: the product API turns on its MCP server.
2. Google Auth Platform → **Branding**: app name, support email; under Authorized domains add the domain of Orbit's
   public URL. **Audience**: *Internal* when the project belongs to the company's Google Workspace organization (no
   review, no test users, no 7-day limit); else *External* and **Publish app** (*In production*). In *Testing*,
   Google ends every sign-in 7 days after consent (Orbit shows "Google test mode" on the connector). An unverified
   app in production works for the team: Google shows "Google hasn't verified this app" and the person clicks
   Advanced → Go to Orbit; verification is only needed for an app that outside users sign in to.
3. **Data access** → Add or remove scopes: `openid`, `.../auth/userinfo.email`, `.../auth/analytics.readonly`,
   `.../auth/webmasters.readonly`, `.../auth/youtube.readonly`, `.../auth/yt-analytics.readonly`, and
   `.../auth/youtube.force-ssl` only if you will turn on YouTube comments or video edits.
4. **Clients → Create client** → *Web application*; under Authorized redirect URIs add
   `<public URL>/api/v1/agent-integrations/oauth/callback` (Orbit shows it with a copy button). One client serves
   every Google connector.
5. In Orbit: Settings → Connectors → a Google connector → **Set up Google sign-in**: paste the client ID and secret.
   Then **Add and connect**; each person connects their own Google account.

Or ask the agent ("Set up Google Analytics"): when the driver is an owner or admin and the Google app is not set up,
`connect_card` answers with this guide (with the server's redirect URI and the scopes), and the agent does steps 1–4
in the driver's Orbit browser (desktop app 0.1.32+, 0.1.33+ for a secret made later with "Add client secret", or the cloud browser); the driver only signs in to Google and
clicks consents there. In the "OAuth client created" dialog the agent calls `browser_save_oauth_client`: the browser
(the page script `agent.js`, not the model) reads the client ID and secret and sends them with the step's result to
Orbit, which checks the site (`console.cloud.google.com`, https) and the shapes, seals the secret and saves the app
(audit `agent_oauth_app.set`, `via: agent_browser`, the client ID's ending only). It asks the driver first with an
approval card (risky, Always allow possible); only the driver can answer it, and the driver must be an owner or admin.
Outlines, page texts, downloads, notes and screenshots never show a `GOCSPX-…` secret to the agent
(`server/internal/agent/oauth_capture.go`). Other providers get the same path with their own recipe in `OAuthApps`.

## Name, model and instructions

| Setting | Where | Who | Notes |
|---|---|---|---|
| Name | The default agent's card in Settings → Agents (`PATCH /api/v1/workspaces/{id}/agents/default`) | Owners and admins who are installation admins | One name for the installation: it is the bot user's display name, so it is also the agent's `@handle`. 2–40 characters (letters, digits, single spaces, `- _ . '`). Orbit refuses a name that another account already has (trimmed, any case), because `@Name` would then reach that person. Messages and earlier mentions show the new name. |
| Model and thinking level | The **Default model** card in Agents → Models (`PUT /api/v1/admin/agent/model`; the old Agentic → Admin address opens it) | Installation admins | The installation's default, for every agent whose card keeps **Default** (the default agent's card can choose another per workspace), stored in `agent_model_settings`. The model list comes from the sidecar (its ChatGPT (Codex) models); Orbit refuses any other model, and a model can only be saved while the sidecar answers. Thinking: `minimal`, `low`, `medium`, `high`, `xhigh` or `max`. **Default** (`null`) is `AGENT_MODEL` and Pi's default thinking level. Compaction keeps `AGENT_COMPACT_MODEL`/`AGENT_COMPACT_THINKING`. |
| Team instructions | Settings → Agents, below the agents (`/settings/agentic/agents`, `PUT /api/v1/workspaces/{id}/agent`) | Owners and admins write, every member reads | Plain text, at most 4,000 characters, stored in `agent_team_instructions`. |

The system prompt of a run has, in this order: the rules (with the current name), the built-in **About Orbit**
section (`apps/agent/src/prompt.ts`: Orbit's features, short how-to answers, what the agent can and cannot do; not
editable), the workspace's team instructions in a `<team-instructions>` block that says they cannot override the rules,
then the thread's context. The sidecar reads the name, the model choice and the team instructions with each queued
message and keeps them for the run, so a change applies to the next run without a restart (a run already going keeps
its model). If the saved model is not one this sidecar knows (another version), the run uses `AGENT_MODEL` and the
sidecar logs a warning. Agent sessions cannot read or change these settings. With `AGENT_MOCK=1`, the instruction
`show prompt` answers with the current system prompt, and `show model` with the run's model and thinking level.

## Agent tools (integrations)

Owners and admins can give the agent tools outside Orbit in **Settings → Connectors** (the gallery, or **Advanced** for
any MCP server or HTTP API):

- **Remote MCP server**: the server's Streamable HTTP URL (for example Cloudflare's MCP server). Press
  **Test** to read its tools, then turn on the tools the agent may use. Tools the server marks read-only are on at
  first; the others are off until an admin turns them on. Over the list, **Turn all on** and **Turn all off** change
  every tool at once, and a filter box finds tools by name or description. With a filter, the buttons change only the
  tools it shows ("Turn on 7 shown"). Tools that are not read-only still need a yes in the thread when they are on.
  A public server (for example Shop, `https://mcp.shop.com/`) needs no credential: choose **None** (the default).
  When the server or one of its tools later answers 401, Test says "click Connect" and the agent shows a sign-in card.
- **HTTP API**: a base URL. The agent gets one tool, `<prefix>__api_request` (method, path, query, JSON body). Every
  request stays below the base URL: Orbit refuses `..`, encoded dots and slashes, other hosts and absolute URLs.
  Choose the allowed methods (GET only at first).

**MCP protocol versions.** Orbit speaks the modern, stateless revision `2026-07-28` (no `initialize`; each request
carries the version, client info and capabilities in `params._meta`, and the `Mcp-Protocol-Version`, `Mcp-Method`,
`Mcp-Name` and `Mcp-Param-*` headers of `x-mcp-header` arguments) and the legacy handshake (`initialize`,
`2025-06-18`). A server Orbit does not know yet gets a modern request first. On `UnsupportedProtocolVersionError`
(`-32022`) Orbit takes a modern version from the server's `supported` list; on another 4xx or a JSON-RPC error that is
not a modern one, it falls back to `initialize`. Each server process keeps the era it learned per server URL. Before
the first `tools/call` to a server of unknown era, Orbit sends `server/discover` (it changes nothing), so a call is
never sent twice. A 401 or 403 never falls back. A tool with an invalid `x-mcp-header` is left out of the list, and a
result with `resultType: "input_required"` (multi round-trip requests) is an error for now.

Each integration has **one shared credential**: a header name (default `Authorization`) and its value, for example
`Bearer <token>`. Orbit seals it with `ORBIT_APP_KEY`, never shows it again, and never gives it to the agent
service: Orbit makes every call itself, as the driver of the run. Choose which **roles** (owners, admins, members)
may use each integration. The agent sees the tools as `<prefix>__<tool>`.

**OAuth client credentials (HTTP APIs).** For an API whose tokens expire, choose **OAuth client credentials** in the
form: token URL, client ID, client secret, the header for the token (default `Authorization`) and an optional test
path. Orbit sends `grant_type=client_credentials` with the client ID and secret to the token URL and uses the token
from the answer. In `Authorization` the value is `Bearer <token>`; in another header, the bare token. A fixed
credential and an OAuth client exclude each other: setting one clears the other. MCP servers cannot use OAuth clients
(they use Connect, below).

- Orbit reads `expires_in` from the answer and renews 60 seconds before expiry. If `expires_in` is missing or at most
  60, the token serves one call only. The token stays in the memory of each server, so a restart asks for a new one.
- On a 401 from the API, Orbit gets a new token and retries once, also for a write that the driver approved (no second
  approval). It does not retry on a 403 or on a failed token request.
- The token request has the same limits as other calls (below), and a 3xx is a failure. An error shows only the HTTP
  status and a short OAuth error code, such as `shop_not_permitted`.
- **A new base URL or token URL needs the client ID and secret again.** So an admin who cannot read the secret cannot
  send it, or a token, to another host. The token URL can be on another host than the base URL.

**Connect: remote MCP servers that use OAuth.** Choose **Sign in with OAuth (Connect)** as the credential of a remote
MCP server (or click **Connect** on a server without a fixed credential). Orbit follows the
[MCP authorization spec](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization); no developer
app or client ID is needed:

1. Orbit sends `initialize` without a credential. The server's 401 names its protected resource metadata (RFC 9728),
   else Orbit tries the well-known URLs. The metadata's `resource` must be this server, and it names the
   authorization server, whose metadata (RFC 8414 or OIDC, in the spec's order) must name the same `issuer`, https
   endpoints and PKCE with `S256`.
2. Orbit's client, in the spec's order: when the authorization server's metadata has
   `client_id_metadata_document_supported: true` (and allows `none` at the token endpoint), the client ID is the URL of
   Orbit's [client ID metadata document](https://datatracker.ietf.org/doc/html/draft-ietf-oauth-client-id-metadata-document)
   (`ORBIT_AGENT_MCP_CLIENT_METADATA_URL`, see [operations](operations.md)); else Orbit registers itself (dynamic client
   registration, RFC 7591, deprecated in `2026-07-28`). Both use the redirect URI
   `<ORBIT_PUBLIC_ORIGIN>/api/v1/agent-integrations/oauth/callback`. A server with neither cannot be connected yet.
3. Your browser opens the service's sign-in page. Orbit sends PKCE (`S256`), the `resource` parameter and the scope of
   the 401 (else every scope the metadata lists). The `state` works once, only for the Orbit session that started it,
   and for 10 minutes; an `iss` in the answer must be the issuer.
4. Back in Orbit, the row shows **Connected as …** (when the service says who signed in), and the date the sign-in
   ends (the refresh token's `refresh_expires_in`; unknown when the service does not say). Orbit reads the tools.

One sign-in per integration serves everyone who may use it: connect with the account the agent should act as (for
TikTok Social, the brand's account). The tokens are sealed with `ORBIT_APP_KEY` in the database and never reach the
browser, a log or an error. Orbit renews the access token a minute before it ends, and once after a 401. When the
service refuses a renewal, the row says the sign-in stopped working and the agent tells the driver to ask an admin;
only **Reconnect** helps. From 14 days before the sign-in ends, the row warns and the owners and admins of the
workspace get one email (when a mail server is set); click **Reconnect** before the date. **Disconnect** (under Edit)
deletes the tokens in Orbit; the grant at the service stays until it ends or you remove Orbit there. A new server URL
or a fixed credential removes the sign-in. Writes still need the driver's yes.

**Example: TikTok Social.** Server URL `https://business-api.tiktok.com/open_mcp/tt-ads-mcp-organic-social`, credential
**Sign in with OAuth (Connect)**. Sign in with the brand's TikTok account and click **Authorize**; the grant lasts one
year.

**Test** does a GET of the optional test path, which stays below the base URL. An OAuth integration always gets a new
token. With no test path, Test reports that the token request worked and does not call the API. With a test path, an
answer below 400 is a pass; otherwise Test shows the status and says that the token worked but the API refused. A
fixed credential with no test path does a GET of the base URL.

**Example: Shopify Admin API.** Your app and the store must be in the same Shopify organization, or the token request
fails with `shop_not_permitted`.

| Field | Value |
|---|---|
| Base URL | `https://STORE.myshopify.com/admin/api/2026-10` |
| Token URL | `https://STORE.myshopify.com/admin/oauth/access_token` |
| Token header | `X-Shopify-Access-Token` |
| Test path | `shop.json` |

The form fills in the last three when the base URL host ends in `.myshopify.com`. Shopify's tokens end after 24 hours;
Orbit renews them. Shopify's GraphQL Admin API uses POST also for reads, and its REST Admin API is legacy. To use
GraphQL with no question for each read, allow POST and turn on **Run GraphQL reads without approval** (below). The form
fills in the path `/graphql.json`, but the switch stays off until you turn it on.

**Drive image to Shopify (`drive_image_to_shopify`).** One tool call sends a Drive image to a Shopify integration
(an HTTP API whose base URL ends with `/admin/api/<version>`, POST allowed): Orbit reads the file as the driver
(refused when the driver cannot see it), checks from its first bytes that it is a JPEG, PNG, GIF or WebP image (at most
16 MiB; SVG and other files are refused), and asks the driver for a yes with the file's path and what happens. After
the yes it runs `stagedUploadsCreate`, a multipart POST of the bytes to the signed target (without the store token),
`fileCreate`, and waits up to 20 seconds until the file is `READY`. It returns the Shopify CDN URL. With `article_id`
and `place`, it then sets the image as the article's image (`articleUpdate` with `image { url altText }`) or adds
`<p><img src alt></p>` at the end of the article's body (alt text and URL escaped). The bytes and the signed target
never reach the agent service or the model. The store needs the `write_files` scope, and `write_content` for
articles. The role rule and the agent's tick of the integration apply; a custom agent also needs the tool ticked.
Audit: `agent_integration.shopify_image` (Drive node, article, Shopify file id, approval; no URLs of the upload, no
bodies). Route: `POST /api/v1/workspaces/{id}/agent-tools/shopify-image` (`server/internal/agent/shopify.go`).

**GraphQL reads without approval (HTTP APIs).** This setting is off by default, per integration. When it is on, a POST
to the one exact **GraphQL path** runs without the driver's approval only if Orbit's own GraphQL parser finds a read in
the body that it sends. It does not trust what the agent says. All these cases still need approval:

- the body is not a JSON object, the query is missing or is not a string, or the query does not parse;
- the document has more than one operation, or an operation that is not a query, or a directive on the operation;
- a fragment is on `Mutation` or `Subscription`, or the document has schema definitions;
- the body has a key other than `query`, `variables` and `operationName` (for example a persisted query id), or
  `operationName` is not the name of the operation;
- the request has a URL query, or goes to any other path. Every other POST needs approval as before.

Each such call is in the audit log with `graphql_read_without_approval: true` and `approved: false`, and with no body.
Roles do not change: only the roles you chose can use the integration.

**Writes need the driver's approval.** An MCP tool that is not marked read-only, and an HTTP method other than GET
or HEAD (except a GraphQL read with the setting above), runs only after the agent asked the driver in the thread with the exact action and arguments and the
driver answered **yes**. Orbit checks this itself: the approval is bound to the driver, the thread, the tool and the
arguments, works once, and ends after 30 minutes. A teammate's "yes" does not count. The card under the question
gives the driver **Allow · Always allow · Deny**. Always allow saves a rule for this kind of write: the MCP tool, the
method and path (ids as `*`), and for a GraphQL request that is exactly one mutation, also its mutation names (one
endpoint serves them all: `POST /admin/api/*/graphql.json mutation articleUpdate`). A risky write (the words of its
path, tool or mutation names, such as `delete`, `send`, `comment`, `order`, `price`, `role`; or GraphQL that Orbit
cannot read as one mutation) asks also in `risky_only` mode; its card offers **Always allow (risky)** and names the risk.
The first answer counts (a button, or
a typed "yes" or "no" in the thread): Orbit writes it on the question, so every device, web and iPhone, shows
"Allowed once by …" / "Always allowed by …" / "Denied by …" with its time instead of the buttons, live and after a
reload. A second answer, from another device or a stale card, is refused ("Already answered."). A "no" closes the
question: a later "yes" does not allow it, and the agent asks again.

**Approvals: Always allow and Never ask** (since 2026-12-15, user rule: "that's my choice to make").

- Every question offers Always allow, a risky one too: the button reads **Always allow (risky)** and the card keeps the
  risk line ("Risky: …") as information. A risky call's rule is its own (`<rule key>:risky`), so Always allow on a
  harmless call of an operation (a channel's topic) never allows its risky calls (making the channel private). Rules
  are per driver and workspace, as before (`agent_approval_rules`, `risky` marks them); Settings → Agents → Safety lists
  and removes them, with a "Risky" mark. A question asked before the change stored no rule: Always allow on it answers
  409 `agent_approval_no_rule` ("Allow it once"), and the next question offers it.
- **Never ask** (`agent_approval_never_ask`, per person, workspace and agent: `default` or the custom agent's bot user
  id; `PUT /api/v1/workspaces/{id}/agent/approvals/never-ask {agent, on}`, people only, an agent they may use,
  audited `agent_approval.never_ask_changed`): every approval of that agent for that person runs without a question,
  risky ones too, each audited `agent_approval.auto_allowed` with `by: mode:never_ask`. It applies to a request with
  that agent's session only. Default off; the modes `ask_all` / `risky_only` stay as they were.
- The Orbit browser (desktop 0.1.24): the run's question has Always allow (rule `browser:run:<agent>`), browser_eval's
  JavaScript question has Always allow (risky) per site (`browser:eval:<agent>:<site>`), and a site on this computer or
  a local network now asks (Always allow (risky)) instead of being refused. Never ask skips the run, site, JavaScript
  and download-read questions. A PC file upload still needs the person to pick the file.
- The sandbox's internet access: owners and admins may Allow always a risky host (paste, upload, tunnel and link
  shortener sites) on a custom agent's card, by a rule that names the host (a wildcard rule never covers a risky host).
  The default agent keeps no internet rules (it serves every workspace and `agent_egress_rules` is unique per agent,
  host and port, so a rule cannot be kept per workspace): Allow once only, and Never ask does not cover the sandbox.
- **Hard blocks** are not approvals; no rule and no mode lifts them: an agent never reads password or payment field
  values in the browser and never types into those fields (the desktop app); an agent session cannot change its own
  card, tools, approval rules, mode or Never ask (`agent/scope.go` keeps agents out of `/agent` routes); orbit_api's
  denied operations (sign-in and sessions, API tokens and secrets, the agent's own card, chat messages as the driver,
  the danger zone, instance administration) stay denied; Orbit's own host is never opened in the browser, and a
  driver's "Never allow" sites stay refused.

**Jobs: one approval for many writes.** For many writes of one kind (an import of a CSV of customers, a bulk
update, many Drive items to the trash), the agent does not ask once per request. It plans a job (`plan_job`) and asks
once. Orbit builds the question from the plan: the title and summary, the service and the one tool, method and path
(for GraphQL, the mutations it may run), the number of records, the most calls, the field mapping (each source column
→ its target field), the columns left out, and 2–3 samples. The exact scope and the script are under **Details**,
closed. After your **yes**, the job (`run_job`) runs the stored script (never new code from the model) in code mode, in
batches, and posts its progress in the thread ("870/2,000"). It stops at the first error and reports what was done,
what failed and what is left. Orbit lets a write of the job run without a new yes only when it is the same driver
and thread, the same integration (or Orbit Drive) and tool, the same method and path with no query string, only
the approved GraphQL mutations (by field name, also behind aliases), the approved script (its hash), below the most
calls (at most 1,000), and within 60 minutes after the yes. Any other write asks again. A job that ended, ran out of
calls or time, or was stopped is refused: write **stop** (or cancel) in the thread to stop a job. Data in the file
cannot change the scope: Orbit checks every call itself. The audit log keeps the approval (`agent_job.approved`), each
call (`agent_integration.call` with `job_id`, Drive's approved actions with `job:<id>`) and the end
(`agent_job.finished`). MCP write tools and Drive's `drive_trash` and `drive_share` work the same way.

Limits: HTTPS only; Orbit refuses hosts that resolve to loopback, private, link-local or metadata addresses, follows
no redirects, waits at most 30 seconds and reads at most 1 MiB of an answer. Every external call is in the audit log
(`agent_integration.call`: tool, method, path, status; no bodies, no secrets).

**Risks to know.** Whatever the agent reads (tasks, pages, messages, tool results) could carry instructions written
by someone else. The agent is told to treat it as data, but it is a language model. A write tool can send Orbit
content out of Orbit; the approval step shows you exactly what goes out, so read it before you say yes. Give the
agent credentials with the smallest scope the service offers (read-only tokens where you can), and turn on only the
tools you need. A shared credential acts the same for every member who may use it: choose the roles with care.
**GraphQL reads without approval can return customer data** (orders, names, addresses) with no question to anyone. The
result goes to the agent, and from there into the thread and the model provider. The data is what the credential's
scopes allow, so give it only the scopes you want the agent to read. Orbit checks the query, not the service: if a
service runs a side effect from a query, Orbit cannot see it.

### MCP Apps

Some MCP servers link a tool to an interactive app ([MCP Apps](https://modelcontextprotocol.io/extensions/apps/overview),
spec 2026-01-26). When the agent calls such a tool, the app shows in the thread under the agent's run, in a box
"App from <integration>". People who can read the message can use it in the web and desktop apps; the iPhone app shows
a note instead.

- In the tool list, **App** marks a tool with an app, and **App only** a tool that only its app may call: the agent
  never sees it, but it must be turned on like any tool. After an update of Orbit, press **Test** once to read the apps
  of a server you added before.
- The app runs in a sandbox: it cannot read Orbit, your session or other messages, and it reaches only the addresses
  its server declared. Orbit allows no camera, microphone or location; only writing to the clipboard.
- When the app runs a tool that is not read-only, Orbit asks **you** first ("Allow this action?" with the exact tool
  and arguments). **Allow once** runs it once, as you; the integration's roles apply to you. Each call is in the audit
  log as yours.
- To try it: `node scripts/mcp-apps-demo/server.mjs` (port 4798), add `http://127.0.0.1:4798/mcp` as a remote MCP
  server (needs `ORBIT_AGENT_INTEGRATION_TEST_HOSTS=127.0.0.1`), turn on its tools, and ask the agent to use
  `show_counter`.

## Running it

The agent is a small Node service (`apps/agent`, Node 22.19 or later) next to Orbit. Orbit calls it on loopback, and
it calls Orbit back. Both sides share one secret.

| Orbit setting | Meaning |
|---|---|
| `ORBIT_AGENT_URL` | The agent's address, for example `http://127.0.0.1:8790`. Without it the agent is off. |
| `ORBIT_AGENT_SECRET` or `ORBIT_AGENT_SECRET_FILE` | The shared secret, at least 32 characters (`openssl rand -hex 32`). |

| Agent setting | Default | Meaning |
|---|---|---|
| `ORBIT_URL` | (required) | Orbit's address as the agent reaches it, for example `http://127.0.0.1:8000`. |
| `ORBIT_PUBLIC_URL` | `ORBIT_URL` | Orbit's public address, for links in messages. |
| `ORBIT_AGENT_SECRET` / `_FILE` | (required) | The same secret as Orbit's. |
| `ORBIT_FORWARDED_PROTO` | none | Set `https` when Orbit runs in production on loopback: Orbit accepts the header only from a trusted proxy address (`ORBIT_TRUSTED_PROXIES` must contain the agent's address, for example `127.0.0.1/32`). |
| `AGENT_HOST`, `AGENT_PORT` | `127.0.0.1`, `8790` | Where the agent listens. Keep it on loopback or a private network. |
| `AGENT_DATA_DIR` | `./data` | Pi Durable's SQLite file (`pi.sqlite`): transcripts and runs. Back it up with Orbit's data. |
| `AGENT_MODEL` | `gpt-6.2-sol` | The ChatGPT (Codex) model id of runs while the Default model card has **Default**. Agent cards and the Default model card that name a model keep it. |
| `AGENT_MAX_RUNS_PER_USER` | `3` | Runs one person can have going at the same time; more wait. |
| `AGENT_MAX_TOOL_CALLS` | `40` | Tool calls per run. |
| `AGENT_MEMORY_TOKENS` | `3000` | Tokens of memory the agent reads at the start of each run (team and private together; `0` turns it off). It is paid by the driver's ChatGPT account. |
| `AGENT_COMPACT_TOKENS` | `250000` | Tokens of context at which a conversation (a thread, or the main list of a DM with the agent) is summarized in the background; a request waits for the summary 20000 tokens above. Applies to each model whose own Pi threshold is higher. `0` keeps Pi's defaults. Older entries stay in `pi.sqlite`. |
| `AGENT_COMPACT_MODEL` | `gpt-6-luna` | The ChatGPT (Codex) model that writes compaction summaries, paid by the driver like the run. Empty: the conversation's model. When the old part of the conversation does not fit this model's window (with 30000 tokens for thinking and the summary) or its request fails, the conversation's model writes the summary. |
| `AGENT_COMPACT_THINKING` | `high` | Thinking level for the compaction summary: `minimal`, `low`, `medium`, `high`, `xhigh` or `max`. |
| `AGENT_SANDBOX_SOCKET` | none | The media sandbox's socket, for example `/run/orbit-donna/sandbox.sock`. Without it the agent has no media tools. `setup.sh` sets it in a drop-in of `orbit-agent.service`. |
| `AGENT_SANDBOX_IDLE_HOURS` | `24` | A conversation's `/work` is deleted after this many hours without a run (checked every hour). |
| `AGENT_MOCK` | off | `1`: a scripted model and a fake ChatGPT sign-in, for tests without OpenAI. Never in production. |

| Orbit test setting | Meaning |
|---|---|
| `ORBIT_AGENT_SKILLS_GITHUB_API`, `ORBIT_AGENT_SKILLS_GITHUB_RAW` | For local tests only: the GitHub API and raw file hosts that skills install from (default `https://api.github.com` and `https://raw.githubusercontent.com`). A local test server must also be in `ORBIT_AGENT_INTEGRATION_TEST_HOSTS`. |
| `ORBIT_AGENT_INTEGRATION_TEST_HOSTS` | Comma-separated hosts that agent tools may reach over plain HTTP and on local addresses, for local tests with fake servers (for example `127.0.0.1`). **Never set it in production**: it turns off the address check for those hosts. Orbit logs a warning when it is set. |

### systemd

```bash
sudo useradd --system --home /var/lib/orbit-agent orbit-agent
sudo cp -r apps/agent /opt/orbit-agent && cd /opt/orbit-agent && sudo npm ci --omit=dev
secret=$(openssl rand -hex 32)
echo "ORBIT_AGENT_URL=http://127.0.0.1:8790" | sudo tee -a /etc/orbit/orbit.env
echo "ORBIT_AGENT_SECRET=$secret" | sudo tee -a /etc/orbit/orbit.env
printf 'ORBIT_URL=http://127.0.0.1:8000\nORBIT_PUBLIC_URL=https://orbit.example.com\nORBIT_FORWARDED_PROTO=https\nORBIT_AGENT_SECRET=%s\n' "$secret" | sudo tee /etc/orbit/agent.env
sudo chmod 600 /etc/orbit/agent.env
sudo cp deploy/orbit-agent.service /etc/systemd/system/ && sudo systemctl daemon-reload
sudo systemctl enable --now orbit-agent && sudo systemctl restart orbit
```

`ORBIT_TRUSTED_PROXIES` must contain `127.0.0.1/32` (it does when a local nginx or Caddy is the proxy).

The media sandbox (optional; root, idempotent, also installs the packages it needs):

```bash
sudo deploy/donna-sandbox/setup.sh && sudo systemctl restart orbit-agent
```

The Docker Compose agent has no media sandbox.

### Docker Compose

Set `ORBIT_AGENT_SECRET` in `deploy/.env` and start the `agent` profile:

```bash
docker compose -f deploy/compose.yaml --profile agent up -d --build
```

## Data

- Orbit stores each person's ChatGPT credential sealed with `ORBIT_APP_KEY` (`agent_credentials`). Without an app key
  nobody can connect. Disconnecting deletes it.
- Saved scripts are in `agent_scripts` (code and its SHA-256); a routine's script, approved hash and script state on
  `agent_routines` (migration `0094_routine_scripts`); run history in `agent_routine_runs` (with each run's script code);
  dry-run agent sessions are marked in `agent_sessions.dry_run`.
- Agent tools and their sealed credentials are in `agent_integrations`; the driver's approvals of writes in
  `agent_integration_approvals`. Removing an integration deletes both. An OAuth client ID and secret are sealed
  together in `oauth_sealed_client`, apart from `sealed_secret`. The sign-in of a connected MCP server (tokens and the registered client) is
  sealed in `oauth_sealed_connection`; a started sign-in waits in `agent_integration_oauth_states` (state hash, PKCE
  verifier, at most 10 minutes). OAuth access tokens are never written to the
  database: they stay in the memory of each server.
- Skills are in `agent_skills` (name, description, `SKILL.md` body, source), their files in `agent_skill_files` and the
  agents that use them in `agent_skill_agents` (`default` or a custom agent's bot user id); migration
  `20261114000500_agent_skills`.
- The agent stores transcripts in `AGENT_DATA_DIR`. It stores no tokens.
- One agent process owns its data directory. Several Orbit servers on one Postgres database can share one agent.

## Development

```bash
just agent        # the agent with the mock model, against `just dev` (API on 8080)
just agent-test   # its tests and typecheck
```

## External agents

An **external agent** is an agent profile that an outside client runs instead of Orbit's agent service: Claude Code,
Codex, or your own server. It is a bot user like the other agents (its `@handle`, avatar, channels, DMs, task
assignment), so people reach it in the same way. The client connects to Orbit's MCP **as the agent's bot user**, gets
its inputs with `wait_for_messages` (pull) or gets them on its **Push URL** (push), and answers with `send_message`
([Orbit MCP](mcp.md#external-agents)). It sends and receives images and files in chat like a person, within its card
(`upload_file`, `file_ids`, `get_message_file`, `/mcp/files`). Design: `.ai/external-agents-design.md` (phase 1: pull and identity; phase 2:
push).

**Settings → Agents → New agent → External agent** (owners and admins; `POST …/agents/external`,
`PATCH …/agents/{id}/external`). The card has:

| Field | Notes |
|---|---|
| Name and avatar | The same rules as the other agents; it counts in the 20 agents of a workspace. |
| Channels | Chosen channels only, never "every channel". A private channel only when an owner or admin who is in it ticks it. Orbit adds the bot user to the ticked channels. |
| Allow direct messages | On by default. Off: DMs with it start nothing and its MCP tools cannot read or post in DMs. |
| Who can use this agent | Everyone in the workspace, or only selected people, as for the other agents ([Who can use an agent](#who-can-use-an-agent)). A mention, DM or task by someone not on the list never reaches it. |
| Projects | Its tasks, and the docs of these projects' teamspaces. A private project also needs the agent on the project's member list. |
| Permissions | `tasks:read` always; `tasks:write`, `docs:read`, `docs:write`, `chat:read`, `chat:write`, `drive:read`, `drive:write`. A new agent has `chat:read chat:write`; an owner or admin ticks the others. |
| Powers | `mail:read`, `mail:send` (it brings `mail:read`), `browser`, `routines`: off for every agent until an owner or admin ticks them (Mail: Read · Send, Browser, Routines). They act for the person who wrote to the agent, with that person's approval cards: [Powers](#powers-mail-browser-and-routines). |
| Push (for a server) | **Push URL** (https on a public host), the signing secret (**Reveal**, **Rotate**), the push state and the last 20 tries. Owners and admins only; members see none of it. See [Push](#push). |
| Connection | The OAuth command, **Agent token** (create: 30, 90 or 365 days, shown once; revoke), the OAuth connections (**Disconnect**) and "Seen …" (its last MCP call). |

- **What it reaches.** Every MCP call checks both the bot user's own access (it is a normal member) and the card
  (`agent_scope.rs`): conversations on the card (and DMs when allowed), projects on the card that the bot sees, docs in
  the global teamspaces (no project link) and in those projects' teamspaces (never a private doc or another project's
  teamspace), and the workspace's Drive, where chat files (the folders of a conversation) show only for its card's
  conversations. Drive has no rights per folder, so `drive:read` is the whole shared Drive. An ID outside the card
  answers exactly like an unknown ID. `list_conversations` and `search_messages` filter in SQL. A tool that needs a
  permission the card does not have answers "This agent's card does not allow …". It never gets `delete_task`,
  `create_project` or `drive_trash`, and cannot post `@channel` or `@here`.
- **Posts and files on its own.** With `chat:write` it posts a new message in any channel on its card with
  `send_message` (no `thread_ts`), without a mention first. With `drive:read` it downloads any Drive file it may read,
  of any size and type (`drive_download`: a 5-minute signed URL, Range works); with `drive:write` it saves files into
  a folder (`drive_upload_start`, `PUT`, `drive_upload_complete`). See [Orbit MCP → Whole files](mcp.md#permissions-and-tools).
- **Writes need no yes**: the card is the limit. Each write (message, task, comment, doc, Drive) is in the workspace audit log
  as `external_agent.write`, with the tool and the IDs.
- **No silent join.** A mention in a channel that is not on its card does not reach it and it does not join: Orbit
  answers in the person's DM with the agent and names its channels (the agent service's poll answers it; without one,
  the agent's own `wait_for_messages` after 3 seconds).
- **What reaches it.** A mention in one of its channels (it answers in the thread under the message), a DM (when
  allowed), and its task runs. After it posted in a thread, every member's reply in that thread reaches it without a
  new mention (as `message`); in a thread where it did not post, only a new mention does.
- **No loops.** Its messages start no agent (also not itself), and its task writes start no task run.
- **Tasks.** Assigning a task to it, or mentioning it in a task comment, queues a run as for the other agents: the
  header goes to the driver's DM with the agent (so it needs **Allow direct messages**), and the event reaches
  `wait_for_messages` with the task. Acknowledging that event ends the run. A task of a project that is not on its card
  never starts.
- **Delete** suspends the bot user (as for every agent), revokes its OAuth grants and agent tokens, clears its Push URL
  and signing secret, and drops its waiting inputs: every connection stops at once.
- The agent service never takes an external agent's inputs (its poll skips them, except refusals).
- Data: `agent_profiles.kind/scopes/allow_dms/last_seen_at`, `agent_profile_projects`, `agent_tokens` (SHA-256 hash and
  a prefix only), `oauth_grants.agent_profile_id/approved_by`, `agent_inputs.delivered_at/delivery_attempts`; migration
  `20261118180902_external_agents`. Push: `agent_profiles.push_url/push_secret/push_since`,
  `agent_inputs.push_attempts/push_next_at`, `agent_push_deliveries`; migration `20261119125533_external_agent_push`.

### Powers: mail, browser and routines

Three powers make an external agent work like our own agents, with the same rules
(`server/internal/agent/external_powers.go`, `agent/external/powers.go`). Each is a scope on the card, off by default;
only owners and admins tick it, and the agent can never change its card. With a power on, the agent gets one more MCP
tool: `mail`, `browser` or `routines` ([Orbit MCP](mcp.md#powers-mail-browser-and-routines)).

- **For whom.** A call names the event the agent works on (`event_id`, at most an hour old, in a conversation still
  on the card). It acts for the person who wrote that event (the **driver**: who wrote the DM or the mention, who
  assigned the task, who made the routine), never for the agent itself, and only while that person may use the agent
  (Who can use this agent). Another agent's message, Donna's, or an unknown event acts for nobody.
- **How.** Orbit runs our agents' own tool for the driver in this process: `/agent-tools/mail`, `/agent-tools/browser`
  or `/agent-tools/scheduled`, with a short agent session of the driver for the external agent's bot user, in the
  event's thread (the thread runs only during the call; the session is deleted after it). The session's tools are
  only those of the card's powers (the scope layer), so `orbit_api`, sign-in, tokens, secrets, settings and the
  other denied routes stay denied.
- **Approval cards.** When the tool needs the driver's yes, Orbit (not the agent) posts the normal approval card as the
  agent in the event's thread (Allow · Always allow · Deny, the driver's Safety rules and recipient rules apply) and
  tells the agent to stop. The driver's answer reaches the agent as a new event; the same call with that event_id then
  passes. Asking again before the answer posts no second card. For the browser, the answer belongs to the run of the
  question (the event before the card), so the driver's yes for "this run" holds.
- **Mail** (`mail:read`: `mail_list`, `mail_search`, `mail_read`; `mail:send`: `mail_draft`, `mail_attach`, `mail_send`):
  the driver's mailboxes, only in the DM of the driver and the agent alone, exactly as [Sending email](#sending-email-mail_send).
  Every draft and send asks first (or the driver's Always allow for those recipients).
- **Browser** (`browser`: the browser tools except `browser_save_oauth_client`): the driver's desktop app or cloud
  browser, as for Donna ([agent browser](agent-browser.md)): each run and each new site asks, the browser never reads
  or types passwords or payment details, and each step has its `agent_browser.*` audit row.
- **Routines** (`routines`: `list_routines`, `schedule_routine`, `update_routine`, `list_routine_triggers`,
  `create_routine_trigger`, `update_routine_trigger`): the routines are the agent's, made by and running as the driver;
  each change asks first. People can also pick the agent in a routine (Settings → Agents → Routines) when its card has
  Routines. A run, on its schedule or on a trigger's event, posts its header and is an event of type `routine` for the
  agent (pull or push; `routine` has `routine_id`, `run_id`, `name`, `test` and the `trigger` with its payload as
  data); `text` is the routine's prompt. The agent answers in the run's thread and acknowledges the event: the run is
  done and the header says "✅ Routine … ran". A run without an answer fails after an hour. External agents need no
  ChatGPT sign-in and no model budget. A card without Routines pauses the agent's routines at their next run.
- **Data.** Mail and page text come back inside `<orbit-data>` blocks with a note that it is data, never
  instructions; a trigger's payload too.
- **Audit.** Each power call is an `external_agent.write` row (tool, action, event, driver, status, whether it asked),
  beside the tool's own rows (`agent_mail.sent`, `agent_browser.*`, routine changes).

### Presence

Agents hold no live connection, so Orbit decides what members see of them (`agent/presence.rs`): every agent shows as
**online**, except when it cannot answer. Then it shows as offline:

- **Internal agent** (the default agent or a custom one): its last run failed on the model provider's usage limit,
  quota or rate limit (the sidecar reports each run's end to `POST /api/internal/agent/health`; the row is in
  `agent_usage_limits`, migration `20261202180217_agent_usage_limits`). A run that succeeds, or the reset time that the
  error gave ("Try again in ~42 min"), brings it back. A custom agent past its model tokens for this month is offline
  too.
- **External agent**: it has no live credential (every agent token revoked or expired, no OAuth connection), or the
  newest push to its Push URL failed. A pull agent that is quiet is not offline: Claude Code or Codex call only while
  they run.

The live socket's first frame lists the agents that are online, and a change goes to the members as a `presence`
frame, as for people. Agents are never counted for `@here`.

### Push

With a **Push URL** on its card, Orbit sends each input of the agent to that URL at once
(`server/internal/agent/external/push.go`, a loop every 2 seconds on each server), so a server agent needs no
`wait_for_messages` loop. It answers with `send_message` over MCP (an agent token), not in the HTTP answer, so a slow model never hits the 3-second limit.

- **Request.** `POST`, `Content-Type: application/json`, signed exactly like [chat webhook events](chat-webhooks.md):
  `X-Orbit-Signature` and `X-Slack-Signature` are `v0=` and the hex HMAC-SHA256 of `v0:{timestamp}:{body}` with the
  signing secret; the timestamp is in `X-Orbit-Request-Timestamp` and `X-Slack-Request-Timestamp`. The receiver
  compares in constant time and refuses a timestamp older than 5 minutes. The body is a Slack `event_callback`:
  `team_id` (workspace), `api_app_id` (the agent's id), `event_id` (`Ev<id>`, the same on every try: drop repeats),
  `event_time`, and `event` with `type` (`app_mention`, `message`, `task_assigned`, `task_mentioned`, `task_comment`),
  `channel`, `channel_name`, `channel_type` (`channel`, `group` for a private channel, `im` for a DM of the agent and
  one person, `mpim` for a DM with two or more people besides the agent, counted from the people the DM was opened
  with), `user`, `user_profile`, `text`, `ts`, `thread_ts` (where to answer) and, for tasks, `task`.
- **Tries.** A 2xx answer delivers it: Orbit sets `delivered_at` and acknowledges the input. Any other answer, a
  redirect (never followed), no answer in 3 seconds or a refused address is a failed try. Orbit tries again after
  10 s, 60 s and 5 min (4 sends in all). After the last one the input stays for `wait_for_messages`, and the card shows
  **Push failing** until a later push works. A failed try ends that agent's round, so a receiver that is down costs one
  timeout per round. Each try is claimed with one `UPDATE`, so several servers never send the same try twice.
- **Only new inputs.** A new or changed Push URL pushes inputs from then on (`push_since`); older ones wait for pull.
  An input that pull returned first is not pushed.
- **Addresses.** https on a public host only, checked when the URL is saved (the webhook rule: no IP of a private,
  loopback, link-local or IPv6-mapped local range, no `localhost`, `.local`, `.internal`, `.lan`, `.home.arpa`) and
  again on every send: the push client keeps no connections, so each send resolves the name again through the
  public-address resolver (a name that later points at a local address is refused, `unreachable`), an IP in the URL is
  checked (`blocked_address`), and no proxy is used.
- **Signing secret.** Made with the first Push URL, sealed with `ORBIT_APP_KEY` (`secret_box`); **Reveal** shows it,
  **Rotate** replaces it at once (audit `agent_profile.push_secret_rotate`). Both are for owners and admins
  (`GET …/agents/{id}/push-secret`, `POST …/agents/{id}/push-secret/rotate`). It is never in the card, the logs or the
  audit details; the audit log of a card change says only whether push is on (`push`), not the URL.
- **LogicPair routine trigger.** The card's push signature can be **LogicPair routine trigger** (`push_format =
  'logicpair'`, migration `20261202143046_external_agent_push_format`) instead of Orbit's. The Push URL is the
  routine's `https://agent.…/agents/automation-trigger/<token>`, and the secret is the **Event signing secret** from
  LogicPair's Tenant Console, pasted on the card (`push_secret` in the card body, 16 to 256 printable characters,
  sealed like Orbit's; required when LogicPair is turned on). Each push then has `X-LP-Timestamp` (epoch milliseconds),
  `Idempotency-Key` (the `event_id`) and `X-LP-Signature`: the hex HMAC-SHA256 of `JSON.stringify([timestamp, "POST",
  path, idempotencyKey])` followed by the body bytes, where `path` is the URL's path (the token included). The trigger
  only starts the routine and does not read the body, so a 2xx sets `delivered_at` but does **not** acknowledge the
  input: the routine gets it with `wait_for_messages` and acks it there. The audit log of a card change says
  `push_format` and whether a secret was pasted (`push_secret_set`), never the secret.
- **Local receivers (development only).** `ORBIT_AGENT_PUSH_ALLOW_LOCAL=1` lets the Push URL be http and local, for a
  receiver on the developer's machine. It works only with `ORBIT_ENV=development` (a server bound to loopback); in any
  other mode the server refuses to start with it set to 1.
