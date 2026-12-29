# Connectors UX: research, design and build plan

Status: built and live (2026-12-23): phase 1 (per-person sign-ins, Connect card, ask to connect) in c412a28, phase 2
(Settings → Connectors, Connect apps, agent access, bundles) after it. The prototype below is gone; screenshots of
it stay in `/root/ops/demos/connectors-ux/` (`d-*`/`m-*` 01–17), the real ones are 20–38. Request: David's voice
note of 2026-12-23: "MCPs, connectors and APIs work, but the UX is not the best. Look how Grok Bot and Muse do it (David
confirmed "Grokbot" = xAI's Grok Bot, not Rovo): you
connect in chat and that's it. Orbit is technically better; make the setup easy and clean."

Code: `server/internal/agent/connectors*.go`, `apps/web/src/features/connectors/`, `packages/api/src/connectors.ts`,
iPhone `apps/mobile/src/app/(tabs)/settings/connectors.tsx`. Not built yet: health job (Failing, Tools changed), the
ChatGPT sign-in card, `@connector` in the composer, Google Workspace and HubSpot. Registered OAuth apps
(an owner or admin pastes a client ID and secret once, chosen by the issuer) are built for Google since 2026-12-28
(Google Analytics; Search Console and YouTube since 2026-12-29, `docs/agent.md` → Registered OAuth apps); a new Google
MCP server is only a catalog entry now, a Google REST API without one a Google tool set (`google_tools.go`), a new
provider (HubSpot) one more `OAuthApps` row.

## 1. What Orbit had before (2026-12-23)

Since 2026-12-24 the Agentic settings are Settings → Agents, and Connected services is Connectors → Advanced
(`.ai/agentic-settings.md`).

| Piece | Where (UI) | Model / code | Who |
|---|---|---|---|
| Agent tools: remote MCP servers and HTTP APIs | Settings → Agentic → Workspace → **Connected services** (last card) | `agent_integrations` (kind `mcp`/`http`, slug, URL, one sealed credential, roles, enabled tools, tool snapshot), `server/internal/agent/integrations.go`, `apps/web/src/features/agentIntegrations/AgentToolsPage.tsx` | owners and admins (`agents.manage` / `integrations.manage`) |
| MCP OAuth "Connect" | Same card: Connect / Reconnect / Disconnect | `oauth_sealed_connection`, `oauth_account`, `oauth_grant_expires_at`, `oauth_invalid_at/_reason`, `agent_integration_oauth_states`; `agent/mcp_oauth.go` (PRM RFC 9728, CIMD or DCR, PKCE) | **one shared sign-in per integration**, admins only |
| Shopify | HTTP API preset (base URL, OAuth client credentials, `X-Shopify-Access-Token`, GraphQL reads switch) + `drive_image_to_shopify` | `oauth_token_url`, `oauth_sealed_client`, `agent/shopify.go` | admins |
| Which agent may use what | Each agent's **Edit** dialog → "Connected services" tick boxes | `agent_profile_integrations` (allow list, custom agents), `agent_default_integrations_off` (deny list, default agent) | admins |
| Sign-in card in chat | Agent message with nonce `signin:<integration>:…` + "Sign in to X" button | `agent/signin.go`, web `SignInCard.tsx`, mobile `SignInCard.tsx`, `/agent-sign-in` popup page; after sign-in an `action` input (`sign_in`) re-runs the driver | button only for an owner/admin who is the driver; members get text only |
| Expiry | Row text "sign-in ends in 10 days … Reconnect before then" + one email to admins 14 days before | `oauth_expiry_notice_at`, `agent/notices.go` | admins |
| Approvals | Allow / Always allow / Deny card in chat | `agent.Approve`, `approval_policy.go` | the driver |
| Orbit as an MCP server for Claude, Codex, Grok | Settings → **API & MCP** (URL, CLI commands, API tokens, Connected apps) and Account → Agentic | `docs/mcp.md`, OAuth grants | everyone (tokens: admins) |
| GitHub | Settings → GitHub and Account → GitHub | `docs/github.md` | admins / each person |
| Routine triggers (incoming hooks, e.g. 4 Shopify webhooks) | Agentic → Routines → a routine → Triggers | `20261211095507_routine_triggers` | routine owner |
| Others | Webhooks, Apps, File storage, chat channel webhooks | separate pages | admins |

Screenshots of today: `today-01` … `today-06` in the demo folder.

### Pain points

1. **Seven places.** Agent tools, agent access, API & MCP, GitHub (×2), Webhooks, Apps, routine triggers. Nothing says
   "this is where you connect Shopify".
2. **An engineer's form.** "Add tool" asks for Kind (Remote MCP server / HTTP API), Streamable HTTP URL, a credential
   type ("Fixed header credential", "OAuth client credentials"), roles. No catalog, no logos: you must already know the
   MCP URL. The card is the last one on Agentic → Workspace and only admins see it.
3. **Only shared accounts.** One sign-in per integration, made by an admin. Personal services (Gmail, Calendar, Notion,
   a person's GitHub) cannot be connected the right way: the whole team would act as one person.
4. **Chat card is thin.** "Sign in to TikTok Social": no logo, no "what can it do", no "which account". Members get no
   button and no way to tell an admin.
5. **Health is hidden.** A signed-out connection shows as red text on a settings row and an email to admins. The agent
   says "ask an admin". The ChatGPT sign-in of the driver has the same problem (the Codex "logged out silently" issue).
6. **Agent access is buried** in each agent's edit dialog.

## 2. Research: how others make it simple

Sources were read through web search results on 2026-12-23 (summaries of the help pages, not a full read of each page).

| Product | What they do | Source |
|---|---|---|
| **Claude** (claude.ai) | Connectors Directory: one reviewed catalog for web, desktop, mobile and Claude Code; connect from the directory. Custom connector = paste a remote MCP URL (Settings → Connectors), OAuth details under "Advanced". Per-server, per-user OAuth. Team/Enterprise: owners **enable** a connector, then **each member authenticates**; optional org-wide auth (beta). Owners can limit actions (read but not write). Claude **suggests connectors while you work**, one click to install. Per-chat toggles from the "+" menu; "On demand" tool search for many tools. Asks before booking/buying. | [Directory](https://claude.com/docs/connectors/directory), [Use the directory](https://support.claude.com/en/articles/11724452-use-the-connectors-directory-to-extend-claude-s-capabilities), [Custom connectors](https://support.claude.com/en/articles/11175166-getting-started-with-custom-connectors), [Remote MCP](https://claude.com/docs/connectors/custom/remote-mcp), [Connectors for everyday life](https://claude.com/blog/connectors-for-everyday-life), [Tool access](https://support.claude.com/en/articles/13730515-manage-claude-s-tool-access), [Org-wide auth](https://support.claude.com/en/articles/15537633-authorize-mcp-connectors-for-your-entire-organization) |
| **ChatGPT** | "Apps" (renamed from connectors, Dec 2025): directory + Settings → Apps; **Connect** → OAuth; then use with **@mention** or "+ → More". "Disabled by admin" state is explicit. App permissions say when ChatGPT must ask first. Needs refresh tokens (`offline_access`) or access ends. Custom MCP in developer mode. | [Apps in ChatGPT](https://help.openai.com/en/articles/11487775-apps-in-chatgpt), [Custom MCP servers](https://help-lb.openai.com/en/articles/12584461) |
| **Grok Bot** (xAI; the product David meant) | Agent app, separate from the Grok chat app. Small-business connectors launched 2026-12-02 (HubSpot, Zoho, GoHighLevel, WhatsApp Business, Jobber, Google Ads/Analytics/Search Console, TikTok Business; coverage also names Shopify, QuickBooks, Gusto); reports of 150+ connectors and **one click for all of Google Workspace or Microsoft 365**. Connect from **"Connect apps" in the sidebar** (desktop) or **next to the search bar** (mobile), or **ask the Bot to connect an app**. Disconnect in Settings → Connectors. Guides advise per-app **"Ask first"** rules for messages, invoices, refunds, order changes, payroll (third-party, not confirmed by xAI). Custom connectors exist but have no settings form (forum). The Grok chat app has its own Connectors ("+" → Connectors → Add connector, BYO MCP URL with auth, tools discovered). | [Grok Bot small-business connectors (grok.com)](https://grok.com/news/grok-bot-small-business-connectors), [9to5Mac](https://9to5mac.com/2026/12/02/grok-bot-joins-chatgpt-and-claude-in-targeting-small-business-owners/), [Datanorth](https://datanorth.ai/news/grok-bot-small-business-connectors), [Digital Applied](https://www.digitalapplied.com/blog/grok-bot-small-business-connectors-shopify-google-ads), [Tesla North: 150 connectors](https://teslanorth.com/2026/12/17/grok-bot-150-connectors-google-workspace-microsoft-365), [Cursor forum: custom connectors](https://forum.cursor.com/t/grokbot-custom-connectors/169965), [Rebbel guide](https://rebbel.ai/blog/grok-bot-for-small-business), [Grok connectors docs](https://docs.x.ai/grok/connectors), [xAI: Grok connectors](https://x.ai/news/grok-connectors) |
| **Muse** (Meta) | Connect **by asking Muse in chat** or in Settings → Connectors. Takes only the data a task needs. **No important action (sending mail) without approval.** Disconnect any time in Settings. Custom connectors made by asking Muse; credentials go into a secure prompt, never the chat. | [How Muse works with Connectors](https://www.meta.com/en-gb/help/superintelligence/1687253048996149/), [CData guide](https://www.cdata.com/blog/muse) |
| **Atlassian Rovo** | Admin-set connectors with a **"Before you begin"** summary, drafts for unfinished setups; **people sign in to the third-party app before a tool runs** and see only what they may see there. MCP gallery of partner apps (Figma, GitHub, Box, Canva…). | [Rovo connectors](https://www.atlassian.com/software/rovo/guides/admin-guide/rovo-connectors), [MCP gallery](https://www.atlassian.com/blog/announcements/rovo-mcp-gallery), [Manage connectors](https://support.atlassian.com/rovo/docs/manage-rovo-connectors/) |
| **Raycast** | MCP Servers tab **suggests popular servers**; **Connect** starts OAuth, token servers get **Set Up** with a prefilled form. **@server-name** in AI Chat. Read-only tools run alone, others ask. | [Raycast MCP manual](https://manual.raycast.com/ai/model-context-protocol) |
| **Notion AI** | All connectors in Settings → Notion AI; connect also from the **⋯ menu of the AI chat**. Acts as the user (sees only what they see). Workspace-level install survives the installer leaving. | [Notion AI connectors](https://www.notion.com/help/category/notion-ai-connectors), [Guide](https://www.notion.com/help/guides/use-ai-connectors-to-access-more-of-your-teams-knowledge) |
| **Slack** | Slackbot MCP client (Jun 2026) with an **MCP registry in the Marketplace**; agents in one "Agents" tab; "Add to Slack" then "connect your account". | [Slackbot MCP client](https://slack.com/blog/news/slackbots-mcp-client), [Slack is where agents work](https://slack.com/blog/news/slack-is-where-agents-work) |

### Grok Bot vs Muse vs Orbit (direct comparison)

| What Grok Bot / Muse do simply | How Orbit does it today | Covered by this design? |
|---|---|---|
| "Connect apps" is one visible button in the sidebar (and next to search on the phone) | Last card of Settings → Agentic → Workspace, admins only | Yes, plus 3.8: a **Connect apps** entry in the agent's DM header and in the chat composer's "+" menu, and Settings → Connectors |
| Ask the bot "connect Shopify" (Grok Bot, Muse) | Not possible; the agent can only post a sign-in card after a call fails | Yes since this update: 3.3 "ask to connect" (`d-16`, `d-17`), built in P1 as a small agent tool |
| One click for a whole suite (Google Workspace, Microsoft 365) | One integration per MCP URL | Yes since this update: 3.8 bundles in the catalog |
| Small-business catalog with logos (Shopify, QuickBooks, TikTok, HubSpot) | No catalog; Shopify is an HTTP form with a client ID and secret | Yes: gallery + catalog (C1); Shopify becomes a tile |
| "Ask first" per app for sends, money, orders | Approvals already enforced by Orbit (Allow / Always allow / Deny, risky list) but described in engineering words | Yes: "What agents can do" in plain words; the rules stay Orbit's (stronger than a prompt rule) |
| Per-person accounts by default | Only one shared sign-in per integration | Yes: personal vs team (3.4, P2) |
| Where Orbit is already ahead | Orbit makes every call (no token reaches the model), SSRF guard, approvals bound to driver and arguments, per-agent access, MCP Apps in chat, shared team threads | Keep; the design only changes the face |

### What makes them feel simple

1. **One gallery with logos**, search and categories; "custom by URL" is just one more tile.
2. **One button, then OAuth**: no form for catalog entries. Forms only under "Advanced".
3. **Connect from the conversation**: the assistant asks for the connector at the moment it needs it, and goes on after.
4. **Clear identity**: "Connected as …", "only you" or "the team".
5. **Admin enables, each person signs in** (Claude Team, Rovo, Notion per-user permissions).
6. **Plain-word permissions**: "reads without asking / asks before sending".
7. **Status where you work**: "Disabled by admin", "needs reconnect", visible in the chat, not only in settings.

## 3. Design for Orbit

Orbit keeps its advantages (Orbit makes every external call, sealed credentials, SSRF guard, approvals bound to the
driver and the arguments, per-agent access, MCP Apps). The design puts a simple face on them.

### 3.1 Settings → Connectors (one place)

Screens: `d-01`, `d-02`, `m-01`. A new item **Connectors** at the top of Settings → Integrations.

- **Connected** list first: logo, name, **Team** or **Only you**, "as <account>", a status dot (Working, Sign-in ends
  in 9 days, Signed out) and the agents that may use it. A signed-out row has its **Reconnect** button inline.
  "2 need attention" in the header.
- **Gallery**: search, category chips (Orbit, Commerce, Marketing, Productivity, Developer, Finance, Support), tiles
  with logo, one line, a "Connected" / "Signed out" / "Built in" badge. Orbit's own apps (Mail, Drive, Tasks & Docs)
  are tiles too ("Built in": always on, nothing to connect), so the gallery answers "what can my agent use".
- **Custom connector** tile and button: paste an MCP URL, the name comes from the host (`d-10`). API key header and
  the HTTP API form stay under Advanced (today's form).
- A link tile **"Use Orbit in Claude, ChatGPT or Codex"** → API & MCP (the other direction), so people do not mix the
  two.

### 3.2 Connector detail and connect

Screens: `d-03` … `d-08`, `m-03` … `m-08`.

- Header: logo, name, publisher and category, one line.
- **Who connects** (only for connectors that allow both): **Just me** ("agents use your account when you ask;
  teammates connect their own") or **The whole team** ("one shared account that agents use for everyone; owners and
  admins"). Fixed-mode connectors say it in one line (Gmail: each person; Shopify: the team).
- **Connect <name>** → the service's own sign-in page in a popup (web) or the in-app browser (iPhone) → back, done
  (`d-05` is a mock of that page).
- **What agents can do**: "Without asking" and "Asks you first" lists in plain words (from the catalog; for a custom
  server from the tools' `readOnlyHint`). This is the same rule the approvals already enforce.
- Connected: "Connected as …", scope badge, status, "Used 12 min ago", **Reconnect**, **Disconnect**. Signed out: a
  red box that says what happened and that the agent will say so in chat (`d-08`). Ending soon: amber box.
- **Agents that may use it**: one switch per agent.
- **Advanced**: tools list, address, roles (today's controls, unchanged).

### 3.3 Connect in chat

Screens: `d-11` … `d-15`, `m-11` … `m-15`.

- When the agent needs a connector that the driver has not connected, it posts a **Connect card**: logo, "Connect
  Gmail", one line "Can: search and read your mail · Asks you first: send mail", the scope ("Your own account: only for
  your requests" or "Team account: works for everyone"), **Connect Gmail** and **Not now**.
- One tap → sign-in popup → the card turns into "✓ Gmail connected as …", "Donna is going on with your request…",
  and the run goes on (today's `action` input of type `sign_in`).
- **Reconnect card** when a connection signed out: red title "TikTok Social signed Orbit out 2 days ago",
  **Reconnect TikTok Social**.
- A **member** who cannot connect a team account gets **Ask an admin** (sends an inbox item and push to the owners and
  admins with a link to the card) instead of plain text (`d-15`).
- Card state comes from the server message (lesson "card state from the server"), so every device sees "connected".
  Old iPhone builds still read the message text, so the text alone must say what to do.

### 3.4 Per person vs for the team

| | Personal ("Only you") | Team |
|---|---|---|
| Who connects | each person, for themself | owners and admins |
| Whose account the service sees | the driver's own | the shared account |
| Used when | the run's driver is that person (also their routines) | any driver whose role may use it |
| Typical | Gmail, Calendar, Notion, Slack, Linear, a person's GitHub | Shopify, TikTok brand, Stripe, Klaviyo, Sentry, Cloudflare |

Credential order at call time: the driver's personal connection, else the team connection, else a Connect card. Admins
choose per connector which modes it allows. A personal connection is never used for another driver. Results of a
personal connector in a shared thread are visible to that thread (transcripts are shared per thread, lessons.md): the
card says so (open question Q2).

### 3.5 Which agents may use which connectors

Screen: `d-09`, `m-09`. A matrix on the Connectors page (**Agent access** tab): rows are connectors, columns are agents,
one switch each (a phone shows one card per connector). Same switches in the connector detail. Stored in today's
tables (`agent_profile_integrations`, `agent_default_integrations_off`); the edit dialog of an agent links here
instead of its tick boxes.

### 3.6 Status, health and reconnect

- States: **Working**, **Ending soon** (14 days, today's notice), **Signed out** (refresh refused: `oauth_invalid_at`),
  **Failing** (the last calls got 5xx or timeouts), **Tools changed** (a test found new or removed tools).
- Shown in: the Connected list and tile badges, the Connect/Reconnect card in chat when the agent hits it, an inbox
  item + push to the connection's owner (personal) or the admins (team). No silent failure.
- **ChatGPT sign-in of the driver** (Codex "logged out silently"): treat it like a connector. When a run cannot start
  because the driver's ChatGPT sign-in ended, the agent's placeholder message becomes a Reconnect card "Your ChatGPT
  sign-in ended — Reconnect" (same card, nonce `signin:chatgpt`), and Connectors shows "Your AI account" at the top.

### 3.8 From Grok Bot: entry point, ask to connect, bundles

- **Entry point.** Orbit is multi-app, so no new top-level sidebar item (lessons "Orbit is multi-app"): a **Connect
  apps** button in the agent's DM header and in the chat composer's "+" menu opens the gallery as a sheet; Settings →
  Connectors stays the full page.
- **Ask to connect.** "Donna, connect our Klaviyo" → Donna answers with the Connect card at once, without a failed call
  first (`d-16`, `d-17`). Needs a small agent tool `connect_card(catalog_id)` that only posts a card (it cannot connect
  anything itself; the person's tap and the service's sign-in do).
- **Bundles.** A catalog entry can stand for several MCP servers of one vendor with one sign-in when the vendor allows
  it (Google Workspace: Gmail, Calendar, Drive; Microsoft 365). Orbit makes one integration per server and connects
  them in one flow; the gallery shows one tile.

### 3.7 Not in the prototype (later phases)

- `@Shopify` in the chat composer (ChatGPT, Raycast) to point a request at one connector, and a "+ → Connectors" menu.
- The agent suggests a connector before it is set up: the catalog's not-connected entries are searchable by
  `find_tools`, and a `suggest_connector` tool posts the Connect card (Claude's "suggests connectors as you work").

## 4. What must change

Keep: `agent_integrations` (one row per connector of a workspace), the MCP OAuth code, approvals, `find_tools` /
`use_integration`, SSRF rules, per-agent tables, MCP Apps, the sign-in card mechanics (`signin:` nonce, `action`
input), `/agent-sign-in`.

| # | Change | Where |
|---|---|---|
| C1 | **Catalog**: a curated list shipped in the binary: id, name, publisher, category, logo (SVG in the web app), MCP URL or Orbit preset (Shopify HTTP), auth kind, allowed modes, plain-word "reads"/"asks" text. Each URL must be checked against the vendor's docs before it ships. `GET /workspaces/{id}/connectors/catalog`. | `server/internal/agent/connectors/` (new), `apps/web/src/features/connectors/` |
| C2 | `agent_integrations.catalog_id` (nullable) and `connect_mode` (`team`, `personal`, `either`). | migration (SQLite + Postgres) |
| C3 | **Personal connections**: new table `agent_integration_connections` (id, integration_id, user_id NULL = team, sealed tokens, account, connected_at, grant_expires_at, invalid_at, invalid_reason, refresh_until, expiry_notice_at). Move today's `oauth_*` connection columns into a team row (user_id NULL); keep the old columns readable for one release for rollback. | migration + `mcp_oauth.go`, `integrations.go`, `notices.go` |
| C4 | Credential resolution per call: driver's personal → team → `sign_in_required {scope}`. Personal connections only for their owner (IDOR check on every route: the caller owns the connection). Routines use the owner's. | `integrations.go`, `outbound.go`, `signin.go` |
| C5 | Members may connect a **personal** connection to a connector that admins made available; only admins add connectors, custom URLs and team connections. New permission check, not role names (`policy`). | `policy`, routes |
| C6 | Connect card: nonce `connect:<integration|catalog id>:<scope>:…`, body that reads well alone; server-owned state (`message.updated`); **Ask an admin** route → inbox + push to admins. | `signin.go`, `chat`, `push`, web + mobile cards |
| C7 | Health: a short scheduled check that reads (no writes when nothing changed, lessons "read before write"), statuses on the list API, inbox items. ChatGPT sign-in card. | `agent/notices.go`, sidecar |
| C8 | Web: Settings → Connectors page (gallery, detail, matrix), Agentic → Workspace keeps a short link, agent dialog links to the matrix. **Mobile port** of the page and the card (AGENTS.md). | web + `apps/mobile` |
| C9 | Docs: `docs/agent.md` (Connectors), `.ai/FEATURES.md`. | docs |

Security checks to keep: personal tokens sealed with the app key like today; a personal connection never answers for
another driver or in another workspace; custom URLs stay admin-only by default (exfiltration, SSRF); every new route
in `agent/scope.go` deny list (agents cannot connect or disconnect themselves); new routes that show or make
credentials go on the `orbit_api` deny list (lessons "New agent tools").

## 5. Build plan

| Phase | Scope | Server change | Size |
|---|---|---|---|
| **P1: one place, nice face** | Connectors page over today's API, the **Connect apps** entry in chat, the `connect_card` tool (ask to connect): catalog in the web app (logos, presets, plain words), Add from catalog = today's create + Connect, Connected list with today's `connection` status, agent access matrix over today's tables, redesigned sign-in card (logo, permissions, scope) on today's `signin:` nonce. Mobile port. | none (or a static catalog route) | S–M |
| **P2: per person** | C2–C5: personal connections, migration, member connect, credential order, Connect card for members, Ask an admin. Tests on SQLite + Postgres, two-server test for the refresh lease. | yes | M–L |
| **P3: no silent failures** | C7 health job and statuses, inbox items, ChatGPT sign-in card in chat, "Tools changed". | yes | M |
| **P4: in the flow** | Agent suggests connectors (catalog in `find_tools`, `suggest_connector`), `@connector` in the composer, catalog growth, members-may-add switch. | yes | M |

## 6. Open questions

- Q1. May members connect a catalog connector for themselves without an admin enabling it first? Recommended: admins
  enable (default on for personal-mode catalog entries), members connect their own — like Claude Team.
- Q2. Personal connector results in shared channels: allowed with the card's note, or only in DMs? Recommended:
  allowed, with the note.
- Q3. First catalog entries: Shopify, Gmail/Google Calendar/Drive, GitHub, TikTok Social, Klaviyo, Stripe (the Wellrox
  stack)? Each needs its official remote MCP URL checked.
