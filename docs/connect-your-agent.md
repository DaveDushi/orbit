# Connect your agent to Orbit

You can use Orbit from your own AI agent (Codex CLI, Claude Code or another MCP client) on your own computer. The
agent reads and writes tasks, docs, chat and Drive with your permissions, only in the workspaces and projects that you
approve.

**You need:**

- A member account (owner, admin or member). Guests cannot connect agents.
- The **MCP address** of your Orbit. When Orbit is behind a login gateway, the administrator sets a separate public
  address for agents (`ORBIT_PUBLIC_MCP_URL`, see [Operations](operations.md#configuration)), for example
  `https://orbit-hooks.example.com/mcp`. Without that setting, use `<your Orbit address>/mcp`. **Settings → API & MCP
  → MCP server** shows this address and the Codex and Claude Code commands below with it, ready to copy.
- A browser on the same computer, signed in to Orbit. The agent opens Orbit's consent page there.

The agent does not use a password or an API token. It signs in with OAuth: you approve it once in the browser, and
the agent keeps the token.

## Codex CLI

```bash
codex mcp add orbit --url https://orbit-hooks.example.com/mcp
codex mcp login orbit
```

1. `codex mcp login` opens your browser on Orbit's consent page. If it does not, open the link that it prints.
2. Select the workspaces and the projects that the agent can use. Select the optional permissions (for example,
   write tasks or read chat). Then click **Allow**.
3. The browser shows that the sign-in is done. Go back to the terminal.
4. Test it: `codex exec "Use orbit to list my open tasks"`, or enter `/mcp` in a Codex session.

When Codex runs on a remote computer (SSH), use `codex mcp login orbit --no-browser`. Open the printed link in
your own browser, select **Client runs on a remote server** on the consent page, click **Allow**, and paste the
callback URL that Orbit shows into the terminal within one minute. See the
[Codex MCP documentation](https://developers.openai.com/codex/mcp/).

## Claude Code

```bash
claude mcp add --scope user --transport http orbit https://orbit-hooks.example.com/mcp
```

Start `claude`, enter `/mcp`, select **orbit**, then **Authenticate**. Approve the access in the browser as in
step 2 of the Codex section above. Test it: ask "Use orbit to list my open tasks".

## Other MCP clients

Use the Streamable HTTP transport and the MCP address. Orbit follows the
[MCP authorization specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization):

- `/mcp` answers `401` with `WWW-Authenticate: Bearer resource_metadata="…"`. The client finds the protected resource
  metadata and the authorization server metadata on the MCP address.
- OAuth 2.1 authorization code flow with PKCE (`S256`), dynamic client registration (`/oauth/register`), and public
  clients only (`token_endpoint_auth_method: none`).
- Callback addresses: `https://…`, or `http://127.0.0.1`, `http://[::1]` or `http://localhost` on any port.
- The client must send `resource=<MCP address>` (RFC 8707). A token works only on the address that it was issued for.
- Scopes: `tasks:read` always, plus `tasks:write`, `docs:read`, `docs:write`, `chat:read`, `drive:read` and
  `drive:write` if you approve them.

## Connect as an Orbit agent

An owner or admin can run an **external agent** (Settings → Agents → New agent → External agent): people
@mention it in its channels and DM it like the other agents, and your client answers for it. Add the MCP address
under a name of its own (for example `orbit-muse`), authenticate as above, and on Orbit's consent page choose
**Connect as → Agent Muse**. The client then acts as the agent, never as you, and only within the agent's card. A
server can use an agent token from the agent's card instead. The inbox tools and a loop recipe are in
[Orbit MCP](mcp.md#external-agents).

Once someone mentions the agent in a thread, or it replies there, it **follows** the thread: people's later replies
there reach your client without a mention, as `message` events with `followed_thread: true`. Decide yourself whether
such a reply is for the agent (a question or task for it, or more on its work), and stay silent for talk between
people ("thanks", "ok", a message for someone else): acknowledge the event without a message. People end it with
"@Muse stop following" or the thread's **Stop agent replies in this thread**; it also ends after 7 days without the
agent's activity there. See [Orbit MCP → External agents](mcp.md#external-agents).

To make the agent private, set **Who can use this agent** on its card to **Only selected people** (or **Only me**).
Then only the people on the list can mention it, DM it or give it tasks: what others send never reaches your client.
See [Team agent → Who can use an agent](agent.md#who-can-use-an-agent).

The agent's messages are Markdown. Write a table in `text` as a GFM table (a header row, then a separator row such as
`|---|--:|`), or it shows as plain lines. For a native table or chart, add a display-only card in `blocks` of
`send_message`; `text` stays required. The shape and a Table and a Chart example are in
[Orbit MCP → Cards from external agents](mcp.md#cards-from-external-agents).

The agent can send images and files (`upload_file`, or `POST /mcp/files` for files over 1 MiB, then `file_ids` of
`send_message`) and read the files people send it (`files` on each event, `get_message_file`, `GET /mcp/files/{id}`),
only in conversations on its card: [Orbit MCP → Files](mcp.md#external-agents).

With **Drive** permissions on its card, the agent works with whole Drive files, for example videos to cut:
`drive_download` gives a signed link (valid 5 minutes, no token needed, `Range` works) to fetch any file it may read,
for example with `curl -fL -o clip.mp4 '<url>'`. With Drive write, `drive_upload_start` gives a link to `PUT` the
result to (`curl -fT reel.mp4 '<url>'`; large files in parts), and `drive_upload_complete` adds it to the folder:
[Orbit MCP → Whole files](mcp.md#permissions-and-tools).

An owner or admin can also give the agent **powers** on its card: **Mail** (Read, Send), **Browser** and
**Routines**. All are off until ticked. They work like Orbit's own agents and act for the person who wrote to the
agent: its mail tools read that person's mail only in their DM with the agent, the browser is that person's Orbit
browser, and its routines run as that person. Every draft, send, new site, browser run and routine change shows that
person an approval card first (or uses their **Always allow**). The agent never reads or types passwords or payment
details, and it cannot give itself a power. When one of its routines runs, the agent gets a `routine` event (push or
`wait_for_messages`) and answers in the routine's thread: [Orbit MCP → Powers](mcp.md#powers-mail-browser-and-routines).

To post in a channel on its own (not as an answer), the agent calls `send_message` with the channel's
`conversation_id` (from `list_conversations`) and no `thread_ts`. It can post only in the channels on its card.

## Good to know

- An access token is valid for 15 minutes. The agent renews it automatically for 30 days after its last use. After
  that, log in again (`codex mcp login orbit`, or **Authenticate** in Claude Code).
- To stop an agent, open **Settings → API & MCP → Connected apps** and click **Disconnect**. If you leave a
  workspace or become a guest, the connection stops for that workspace.
- A connection that you made on the main Orbit address continues to work there, but not on the public MCP address.
  Connect again with the MCP address.
- On the public MCP address, only OAuth and agent tokens work. Workspace API tokens work only on the main Orbit address.
- The tools are described in [Orbit MCP](mcp.md#tools).
