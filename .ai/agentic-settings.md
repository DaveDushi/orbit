# Agentic settings: audit and clean structure (2026-12-24)

Request (David, 2026-12-24): "Now that we have the Connectors settings, clean up our Agentic settings — it's a mess."
Rule: move, merge, rename, delete duplicates; no change of behavior or data; old addresses keep working.
Screenshots: `/root/ops/demos/agentic-settings/` (`before-*`, `after-*`; `d` = desktop 1536×890, `m` = phone 390×844,
`ios-*` = the iPhone app's web preview).

## 1. Audit: what was there

Settings → Integrations → **Agentic** (tabs) and Account settings → **Agentic**:

| Tab | Card | What it does | Who sees it | Problem |
|---|---|---|---|---|
| You | ChatGPT connection | the person's ChatGPT sign-in (pays for their runs) | everyone | also on Account → Agentic (duplicate) |
| You | Approvals | Ask for everything / only risky, Never ask, Always allow rules | everyone (others' rules: owners, admins) | a safety rule among personal cards |
| You | Ask bar agent | which agent the Ask bar asks | members | about agents, not "you" |
| You | Heartbeat | check-ins per agent, work days | members | scheduled agent work, far from Routines |
| You | Your Orbit browser | sites agents may / may never open | everyone | safety rule |
| You | Cloud browser | browser choice, clear data | when installed | safety rule |
| You | Memories, Summaries | one agent's memory | everyone | also on Account → Agentic (duplicate) |
| Workspace | Team instructions | text every agent follows | everyone reads, owners/admins edit | belongs with the agents |
| Workspace | Workspace model key | Anthropic key, model, budget, use | owners, admins | models split over 2 tabs |
| Workspace | Team PA | agent + channel for team items | members | belongs with the agents |
| Workspace | Connected services | MCP servers / HTTP APIs, Connect, tools, roles | owners, admins | **replaced by Settings → Connectors**; only the advanced editor (HTTP API, tools, roles, address) was still needed |
| Agents | Agents + edit dialog | list, New agent, Edit, Stop all runs, Internet access | everyone (manage: owners, admins) | dialog's "Connected services" tick boxes = **Connectors → Agent access** (duplicate) |
| Agents | Default model, Heartbeat check model | installation's model | installation admins | models split over 2 tabs |
| Routines | Routines, Scripts, Set by the agent | | everyone | — |
| Skills | Skills | | owners, admins (note for others) | — |
| Account → Agentic | ChatGPT, MCP server, Connect a client, Connected apps, Memory | | everyone | every card is also on Settings → Agentic or Settings → API & MCP |

Other names: "Agentic" is a made-up word; "You" and "Workspace" said nothing about the content; "Connected services",
"agent tools", "Add tool" and "Connectors" were four names for one thing.

## 2. The new structure

Settings → **AI** (new sidebar section):

- **Agents** (`/settings/agentic/…`, tabs):
  - **Agents** (`/agents`): the agents (Edit, New agent, Stop all runs, Internet access), Ask bar agent, Team PA,
    Team instructions. The edit dialog shows "Connectors: n of m" with a link to Connectors → Agent access instead of
    tick boxes (saving an agent no longer sends `integration_ids`, so it keeps what Connectors set).
  - **Routines** (`/routines`): Heartbeat (your check-ins), then routines, scripts and follow-ups.
  - **Skills** (`/skills`).
  - **Models & billing** (`/models`): your ChatGPT account, the workspace model key (budget, use), the Default model
    and Heartbeat check model (installation admins).
  - **Safety** (`/safety`): Approvals (Never ask, Always allow), your Orbit browser's sites, Cloud browser.
  - **Memory** (`/memory`).
- **Connectors** (`/settings/connectors`, moved from Integrations): connected list, gallery, Agent access, and the
  old Connected services editor as the collapsed **Advanced** card (HTTP API / Shopify, tools, roles, address).

Account settings → Agentic is gone: its cards are on Models & billing, Memory and Settings → API & MCP.

## 3. Old addresses

| Old | New |
|---|---|
| `/settings/agentic` (You) | `/settings/agentic/agents` (with the agent off: API & MCP, as before) |
| `/settings/agentic/workspace` | `/settings/agentic/models` (its links were about the model key and budget) |
| `/settings/agentic/workspace?agent_tool_connect=…` | `/settings/connectors?agent_tool_connect=…` |
| `/settings/agentic/admin`, `/admin/agent` | `/settings/agentic/agents` (unchanged) |
| `/profile/agentic`, `/profile/agent/*` | `/settings/agentic/models` (ChatGPT sign-in) |
| `/profile/agent-memory` | `/settings/agentic/memory` |
| `/settings/agent/*`, `/settings/agent-tools` | `/settings/connectors` |
| iPhone `settings/agentic?tab=you` / `workspace` | `tab=agents` / `tab=models` |

## 4. Server fix that came with it

Connectors → Agent access did not give a custom agent the `use_integration` tool, so a switch turned on there did not
work for an agent that had no ticked service in its dialog. `PUT /connectors/{id}/agents` now adds the tool when it
turns a custom agent on (the dialog did the same).
