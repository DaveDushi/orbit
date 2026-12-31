/**
 * The team agent's routes for the signed-in person (`/api/v1/agent`). They are not in the OpenAPI contract, so the
 * agent stays a separate module; see `.ai/agent-design.md`.
 */
import type { Client } from './generated/client/index'
import { formDataBodySerializer } from './generated/client/index'

/** A ChatGPT sign-in in progress (device code) or its result. */
interface AgentLogin {
  state: 'pending' | 'connected' | 'failed'
  user_code?: string
  verification_uri?: string
  expires_at?: number
  error?: string
}

export interface AgentConnection {
  connected: boolean
  /** A token refresh failed: connect again. */
  invalid: boolean
  account_id: string | null
  connected_at: number | null
}

export type AgentStatus =
  | { enabled: false }
  | {
      enabled: true
      /** The agent service answers. */
      online: boolean
      /** The server can store a sign-in (it has an app key). */
      can_connect: boolean
      bot_user_id: string | null
      /** The agent's name, which is also its @handle in chat. */
      name: string
      chatgpt: AgentConnection
      login: AgentLogin | null
    }

export async function readAgentStatus(client: Client): Promise<AgentStatus> {
  const { data } = await client.get({ url: '/api/v1/agent', throwOnError: true })
  return data as AgentStatus
}

/** Starts the device-code sign-in, or returns the one in progress. */
export async function startChatgptLogin(client: Client): Promise<AgentLogin | null> {
  const { data } = await client.post({ url: '/api/v1/agent/chatgpt/login', throwOnError: true })
  return (data as { login: AgentLogin | null }).login
}

export async function disconnectChatgpt(client: Client): Promise<void> {
  await client.delete({ url: '/api/v1/agent/chatgpt', throwOnError: true })
}

/** `team`: the workspace's memory, every member reads it. `private`: the signed-in person's own. */
export type AgentMemoryScope = 'team' | 'private'

/** Where a memory came from: a chat thread, or the main list of a DM with the agent. */
export interface AgentMemorySource {
  conversation_id: string | null
  root_message_id: string | null
}

export interface AgentMemory {
  position: number
  body: string
  author_id: string | null
  author_name: string | null
  created_at: string
  source: AgentMemorySource | null
}

export interface AgentMemoryPage {
  items: AgentMemory[]
  /** Pass as `before` for older memories. */
  next_before: number | null
  /** The person may delete memories and summaries of this scope. */
  can_delete: boolean
}

/** A line of what the agent reads: a memory (`lo === hi`) or the summary of memories `lo`–`hi`. */
export interface AgentMemoryLine {
  lo: number
  hi: number
  body: string
  author_name: string | null
  created_at: string | null
}

interface AgentMemoryWake {
  total: number
  lines: AgentMemoryLine[]
  text: string
}

const memoryUrl = (workspaceId: string, scope: AgentMemoryScope) => `/api/v1/workspaces/${workspaceId}/agent-memory/${scope}`

/**
 * Each agent has its own memory. `agent` is the agent's bot user id (`AgentProfile.user_id`); `null` is the default
 * agent. Orbit gives an agent only its own memory.
 */
const withAgent = (url: string, agent: string | null | undefined) => (agent ? `${url}${url.includes('?') ? '&' : '?'}agent=${encodeURIComponent(agent)}` : url)

/** Memories, newest first; with `query`, only those containing every word. */
export async function readAgentMemories(
  client: Client,
  workspaceId: string,
  scope: AgentMemoryScope,
  options: { query?: string; before?: number | null; agent?: string | null } = {},
): Promise<AgentMemoryPage> {
  const params = new URLSearchParams({ limit: '50' })
  if (options.query?.trim()) params.set('query', options.query.trim())
  if (options.before != null) params.set('before', String(options.before))
  if (options.agent) params.set('agent', options.agent)
  const { data } = await client.get({ url: `${memoryUrl(workspaceId, scope)}?${params}`, throwOnError: true })
  return data as AgentMemoryPage
}

/** What a run of the agent reads from this memory, in about `bytes` bytes. */
export async function readAgentMemoryWake(client: Client, workspaceId: string, scope: AgentMemoryScope, agent: string | null = null, bytes = 12_000): Promise<AgentMemoryWake> {
  const { data } = await client.get({ url: withAgent(`${memoryUrl(workspaceId, scope)}/wake?bytes=${bytes}`, agent), throwOnError: true })
  return data as AgentMemoryWake
}

/** Erases a memory; the summaries built from it are written again. */
export async function deleteAgentMemory(client: Client, workspaceId: string, scope: AgentMemoryScope, position: number, agent: string | null = null): Promise<void> {
  await client.delete({ url: withAgent(`${memoryUrl(workspaceId, scope)}/memories/${position}`, agent), throwOnError: true })
}

/** Drops the summary of memories `lo`–`hi` (and those built from it); the agent writes it again. */
export async function forgetAgentMemorySummary(client: Client, workspaceId: string, scope: AgentMemoryScope, lo: number, hi: number, agent: string | null = null): Promise<void> {
  await client.delete({ url: withAgent(`${memoryUrl(workspaceId, scope)}/summaries/${lo}-${hi}`, agent), throwOnError: true })
}

/** The chat link of a memory's source thread. */
export function agentMemorySourcePath(source: AgentMemorySource | null): string | null {
  if (!source?.conversation_id) return null
  return source.root_message_id ? `/chat/${source.conversation_id}/thread/${source.root_message_id}` : `/chat/${source.conversation_id}`
}

/** Admin → AI agent: the model and thinking level of every run. `null` is the agent's default. */
export interface AgentModelSettings {
  model: string | null
  thinking: string | null
  /** What the agent offers now; `null` when it is offline (then only the default model can be saved). */
  available: { default_model: string; models: { id: string; name: string }[] } | null
  thinking_levels: string[]
  updated_at: number | null
  updated_by_name: string | null
  /** The ChatGPT model of the heartbeat's check; `null`: the cheapest one. A workspace agent's check uses Claude Haiku. */
  heartbeat_model?: string | null
}

/** The value of the "default" choice in a picker; the API stores it as `null`. */
export const AGENT_DEFAULT_CHOICE = 'default'

/** The model and thinking choices of a picker. A saved model stays listed while the agent is offline or no longer offers it. */
export function agentModelChoices(settings: AgentModelSettings): { models: { value: string; label: string }[]; levels: { value: string; label: string }[] } {
  const available = settings.available
  const defaultName = available?.models.find((option) => option.id === available.default_model)?.name ?? available?.default_model
  const models = [
    { value: AGENT_DEFAULT_CHOICE, label: defaultName ? `Default (${defaultName})` : 'Default' },
    ...(available?.models ?? []).map((option) => ({ value: option.id, label: option.name })),
  ]
  if (settings.model && !models.some((option) => option.value === settings.model)) models.push({ value: settings.model, label: settings.model })
  const levels = [{ value: AGENT_DEFAULT_CHOICE, label: 'Default' }, ...settings.thinking_levels.map((level) => ({ value: level, label: level }))]
  return { models, levels }
}

export async function readAgentModel(client: Client): Promise<AgentModelSettings> {
  const { data } = await client.get({ url: '/api/v1/admin/agent/model', throwOnError: true })
  return data as AgentModelSettings
}

/** 422 for a model the agent does not offer or an unknown thinking level; 502 `agent_offline` for a model while the agent is offline. */
export async function saveAgentModel(client: Client, choice: { model: string | null; thinking: string | null }): Promise<AgentModelSettings> {
  const { data } = await client.put({ url: '/api/v1/admin/agent/model', body: choice, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as AgentModelSettings
}

/** The heartbeat check's ChatGPT model (`null`: the cheapest); 422 for a model the agent does not offer. */
export async function saveHeartbeatModel(client: Client, model: string | null): Promise<AgentModelSettings> {
  const { data } = await client.put({ url: '/api/v1/admin/agent/heartbeat-model', body: { model }, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as AgentModelSettings
}

/** Workspace settings → AI agent: instructions for every run in the workspace. Every member reads them. */
export interface TeamInstructions {
  instructions: string
  /** Owners and admins. */
  can_edit: boolean
  max_chars: number
  updated_at: number | null
  updated_by_name: string | null
}

/** Characters as the server counts them (code points, not UTF-16 units). */
export const instructionsLength = (text: string) => [...text.replace(/\r\n/g, '\n').trim()].length

/**
 * The start of the team instructions for a short preview: the first `lines` lines that hold text, with the blank lines
 * between them. `cut` tells that more follows. A code fence left open is closed, so the preview does not end as code.
 */
export function instructionsPreview(text: string, lines = 4): { text: string; cut: boolean } {
  const all = text.replace(/\r\n/g, '\n').trim().split('\n')
  const kept: string[] = []
  let filled = 0
  let fence = false
  for (const line of all) {
    if (filled === lines) break
    kept.push(line)
    if (line.trimStart().startsWith('```')) fence = !fence
    if (line.trim()) filled += 1
  }
  const cut = kept.length < all.length
  return { text: `${kept.join('\n')}${cut && fence ? '\n```' : ''}`, cut }
}

/** One line for the closed Team instructions card: their length and the last change. */
export function instructionsSummary(team: Pick<TeamInstructions, 'instructions' | 'updated_at'>): string {
  if (!team.instructions.trim()) return 'None yet'
  const changed = team.updated_at ? ` · changed ${new Date(team.updated_at).toLocaleDateString()}` : ''
  return `${instructionsLength(team.instructions).toLocaleString()} characters${changed}`
}

export async function readTeamInstructions(client: Client, workspaceId: string): Promise<TeamInstructions> {
  const { data } = await client.get({ url: `/api/v1/workspaces/${workspaceId}/agent`, throwOnError: true })
  return data as TeamInstructions
}

export async function saveTeamInstructions(client: Client, workspaceId: string, instructions: string): Promise<TeamInstructions> {
  const { data } = await client.put({ url: `/api/v1/workspaces/${workspaceId}/agent`, body: { instructions }, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as TeamInstructions
}

/** Settings → Agents: a workspace's agent besides the default one. Owners and admins manage them. */
export interface AgentProfile {
  id: string
  /** Its bot user: people mention and DM it like a person. */
  user_id: string
  name: string
  avatar_url: string | null
  instructions: string
  /** Tool names, a subset of the default agent's tools. Orbit refuses the others. */
  tools: string[]
  /** `null`: the installation's model and thinking level. */
  model: string | null
  thinking: string | null
  answer_level: AnswerLevel
  /** Who pays for its model calls; absent on older servers (personal). */
  billing?: AgentBilling
  /** Every channel; else only `channels`. Direct messages always work. */
  all_channels: boolean
  channels: { id: string; name: string; kind: 'public' | 'private' }[]
  /** The connected services it may use (ticked on its card); new ones are off. Orbit refuses the others. */
  integration_ids: string[]
  created_at: number
  updated_at: number
  /** `external`: an outside client (Claude Code, Codex, a server) runs it through MCP; absent on older servers. */
  kind?: 'internal' | 'external'
  /** Only for an external agent. */
  external?: ExternalAgentCard
  /** Who can use it: everyone in the workspace (`false`), or only `user_ids`. Absent on older servers. */
  selected_users_only?: boolean
  /** The people who can use it when `selected_users_only` (owners and admins only; else empty). */
  user_ids?: string[]
  /** Whether the current user may use it (DM, mention, tasks). */
  usable?: boolean
  /** What it does, in one line (owners and admins write it); empty: none. Absent on older servers. */
  summary?: string
  /** Whether it can run for the current user now; absent for an external agent and on older servers. */
  run_status?: AgentRunStatus
}

/** Whether an agent can run for the current user now (`server/internal/agent/run_status.go`). */
export type AgentRunStatus = 'ready' | 'needs_signin' | 'workspace' | 'no_workspace_key' | 'budget_spent'

/** The most characters of an agent's short description. */
export const MAX_AGENT_SUMMARY_CHARS = 140

/** The run status as a badge: its words, whether it stops a run, and whether the person can fix it with Connect. */
export function agentRunStatusView(status: AgentRunStatus | undefined): { label: string; blocked: boolean; connect: boolean } | null {
  switch (status) {
    case 'ready':
      return { label: 'Ready', blocked: false, connect: false }
    case 'needs_signin':
      return { label: 'Needs your ChatGPT sign-in', blocked: true, connect: true }
    case 'workspace':
      return { label: 'Paid by the workspace', blocked: false, connect: false }
    case 'no_workspace_key':
      return { label: 'Workspace model key not set', blocked: true, connect: false }
    case 'budget_spent':
      return { label: 'Budget used up', blocked: true, connect: false }
    default:
      return null
  }
}

/** The member list's "what this agent does": the summary, else the first line of the instructions. */
export function agentSummaryLine(agent: { summary?: string; instructions: string }): string {
  if (agent.summary) return agent.summary
  const first = agent.instructions.split('\n').find((line) => line.trim() !== '')?.trim() ?? ''
  return first.length > MAX_AGENT_SUMMARY_CHARS ? `${first.slice(0, MAX_AGENT_SUMMARY_CHARS - 1)}…` : first
}

/** "Who can use this agent" on an agent's card, internal or external. */
interface AgentAccessInput {
  selected_users_only?: boolean
  /** The people who can use it when `selected_users_only`; the creator by default on create. */
  user_ids?: string[]
}

/** The permissions an external agent can have. `tasks:read` is always on. The last five are its powers, which act for the person who wrote the event. */
const EXTERNAL_AGENT_SCOPES = ['tasks:read', 'tasks:write', 'docs:read', 'docs:write', 'chat:read', 'chat:write', 'drive:read', 'drive:write', 'mail:read', 'mail:send', 'browser', 'routines', 'code'] as const
export type ExternalAgentScope = (typeof EXTERNAL_AGENT_SCOPES)[number]

/** What an external agent's card adds: its limits and, for owners and admins, its credentials. */
interface ExternalAgentCard {
  scopes: ExternalAgentScope[]
  allow_dms: boolean
  projects: { id: string; name: string }[]
  /** Its last MCP call (to the minute), or `null`. */
  last_seen_at: number | null
  /** Live agent tokens: only the prefix is shown. Empty for members. */
  tokens: { id: string; prefix: string; created_at: number; expires_at: number; last_used_at: number | null }[]
  /** OAuth connections made "as agent" on the consent page. Empty for members. */
  connections: { id: string; client_name: string; approved_by: string | null; created_at: number }[]
  /** Where Orbit pushes its inputs (owners and admins only; `null`: no push). Absent on older servers. */
  push_url?: string | null
  /** How pushes are signed (owners and admins only). Absent on older servers. */
  push_format?: AgentPushFormat | null
  /** After the newest push try: `failing` = the last try of an input failed, so it waits for `wait_for_messages`. */
  push_state?: 'ok' | 'retrying' | 'failing' | null
  /** The newest 20 push tries, newest first (owners and admins only). */
  deliveries?: AgentPushDelivery[]
}

/** `orbit`: Slack's `v0` signature with Orbit's secret. `logicpair`: LogicPair's automation trigger (`x-lp-signature`) with the
 * secret LogicPair made; a 2xx only starts the routine, so the message stays for `wait_for_messages`. */
export type AgentPushFormat = 'orbit' | 'logicpair'

/** One push try: `status` is the receiver's HTTP status, `null` when it did not answer (`error` says why). */
export interface AgentPushDelivery {
  event_id: string
  /** 1 to 4: at once, then after 10 s, 60 s and 5 min. */
  attempt: number
  status: number | null
  error: string | null
  duration_ms: number
  created_at: number
}

export interface ExternalAgentInput extends AgentAccessInput {
  name?: string
  channel_ids?: string[]
  project_ids?: string[]
  scopes?: ExternalAgentScope[]
  allow_dms?: boolean
  /** https on a public host; `''` turns push off. */
  push_url?: string
  push_format?: AgentPushFormat
  /** The signing secret the receiver made (LogicPair's), replacing the stored one; `''` leaves it. Needed to turn `logicpair` on. */
  push_secret?: string
}

/** A new agent token: `token` is shown this once. */
export interface IssuedAgentToken {
  id: string
  token: string
  prefix: string
  created_at: number
  expires_at: number
}

/** The default agent's card: its name and avatar are the installation's; the rest is this workspace's. */
export interface DefaultAgent {
  user_id: string
  name: string
  avatar_url: string | null
  instructions: string
  /** `null`: the installation's model and thinking level (the Default model card in Agents → Models & billing). */
  model: string | null
  thinking: string | null
  answer_level: AnswerLevel
  billing?: AgentBilling
  /** The connected services it may use; new ones are on until unticked. */
  integration_ids: string[]
  /** Installation admins change the name and avatar. */
  can_rename: boolean
  /** The Code sandbox switch in this workspace (`sandbox_shell`); absent from an older server. */
  sandbox?: boolean
  summary?: string
  run_status?: AgentRunStatus
}

/** A connector of the workspace, for the count on agent cards (Connectors → Agent access sets them). */
interface AgentIntegrationOption {
  id: string
  name: string
  kind: 'mcp' | 'http'
}

interface AgentToolInfo {
  name: string
  group: string
  /** It writes, posts or changes something. */
  writes: boolean
}

export interface AgentProfiles {
  default_agent: DefaultAgent
  agents: AgentProfile[]
  /** For owners and admins; else empty. */
  integrations: AgentIntegrationOption[]
  /** Owners and admins. */
  can_manage: boolean
  tools: AgentToolInfo[]
  /** For managers, while the agent service answers; else `null`. */
  models: AgentModelSettings['available']
  thinking_levels: string[]
  max_instructions_chars: number
  max_agents: number
  /** This server runs agent sandboxes; absent from an older server. */
  agent_sandbox?: boolean
  /** The workspace key's model, for workspace agents; `null` (or absent on older servers): no key is set. */
  workspace_model?: WorkspaceModelPrice | null
}

export interface AgentProfileInput extends AgentAccessInput {
  name?: string
  instructions?: string
  /** One line, at most `MAX_AGENT_SUMMARY_CHARS`; empty clears it. */
  summary?: string
  tools?: string[]
  model?: string | null
  thinking?: string | null
  answer_level?: AnswerLevel
  billing?: AgentBilling
  all_channels?: boolean
  channel_ids?: string[]
  integration_ids?: string[]
}

/** The default agent's card. `name` needs an installation admin (403 `installation_admin_required`). */
export interface DefaultAgentInput {
  name?: string
  instructions?: string
  summary?: string
  model?: string | null
  thinking?: string | null
  answer_level?: AnswerLevel
  billing?: AgentBilling
  integration_ids?: string[]
  /** The Code sandbox switch; owners and admins. Off stops the default agent's running sandbox commands. */
  sandbox?: boolean
}

/** The help of the default agent's Code sandbox switch (web and mobile). */
export const DEFAULT_SANDBOX_HELP =
  'Lets this agent run code in its own isolated sandbox, one per chat thread and person (1 CPU, 1 GB memory, 4 GB of files, 15 minutes per command), with the limits of 600 CPU minutes and 2 GB of internet traffic per month in this workspace. Every internet host needs a yes in the thread (Allow once): the default agent has no Internet access rules. Off: no new commands and no internet; running commands stop.'

/** The tools of an agent card's "Full app access" switch (server/internal/agent/api_call.go). */
export const FULL_ACCESS_TOOLS = ['orbit_api_search', 'orbit_api']

export const FULL_ACCESS_HELP =
  'Lets this agent do almost anything in Orbit that the person who uses it can do: every documented action, with that person\'s permissions and never more. Reads run at once. Each change asks the person first; deletes and changes to access, settings, money or sending outside Orbit ask every time. Sign-in, tokens and secrets and agents\' own settings stay out of reach. The person\'s mail and account settings only in their direct message with the agent.'

/** The agent has full app access. */
export const hasFullAccess = (tools: readonly string[]) => tools.includes('orbit_api')

/** tools with the full app access tools on or off. */
export function withFullAccess(tools: readonly string[], on: boolean): string[] {
  const rest = tools.filter((tool) => !FULL_ACCESS_TOOLS.includes(tool))
  return on ? [...rest, ...FULL_ACCESS_TOOLS] : rest
}

const agentsUrl = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/agents`

export async function readAgentProfiles(client: Client, workspaceId: string): Promise<AgentProfiles> {
  const { data } = await client.get({ url: agentsUrl(workspaceId), throwOnError: true })
  return data as AgentProfiles
}

/** 409 `agent_name_taken` when an account already has the name. */
export async function createAgentProfile(client: Client, workspaceId: string, input: AgentProfileInput): Promise<AgentProfile> {
  const { data } = await client.post({ url: agentsUrl(workspaceId), body: input, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as AgentProfile
}

export async function updateAgentProfile(client: Client, workspaceId: string, id: string, input: AgentProfileInput): Promise<AgentProfile> {
  const { data } = await client.patch({ url: `${agentsUrl(workspaceId)}/${id}`, body: input, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as AgentProfile
}

/** An external agent: its channels only (never every channel), DMs when allowed. 409 `agent_name_taken`. */
export async function createExternalAgent(client: Client, workspaceId: string, input: ExternalAgentInput): Promise<AgentProfile> {
  const { data } = await client.post({ url: `${agentsUrl(workspaceId)}/external`, body: input, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as AgentProfile
}

export async function updateExternalAgent(client: Client, workspaceId: string, id: string, input: ExternalAgentInput): Promise<AgentProfile> {
  const { data } = await client.patch({ url: `${agentsUrl(workspaceId)}/${id}/external`, body: input, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as AgentProfile
}

/** A new `orb_agent_…` token for the agent, valid for 30, 90 or 365 days. */
export async function createAgentToken(client: Client, workspaceId: string, id: string, expiresInDays: 30 | 90 | 365): Promise<IssuedAgentToken> {
  const { data } = await client.post({ url: `${agentsUrl(workspaceId)}/${id}/tokens`, body: { expires_in_days: expiresInDays }, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as IssuedAgentToken
}

/** The signing secret of the agent's pushes (owners and admins); `rotate` makes a new one, used at once. */
export async function agentPushSecret(client: Client, workspaceId: string, id: string, rotate = false): Promise<string> {
  const url = `${agentsUrl(workspaceId)}/${id}/push-secret`
  const { data } = rotate ? await client.post({ url: `${url}/rotate`, throwOnError: true }) : await client.get({ url, throwOnError: true })
  return (data as { signing_secret: string }).signing_secret
}

/** Revokes an agent token (`tokens`) or disconnects an OAuth connection (`connections`) of the agent. */
export async function revokeAgentCredential(client: Client, workspaceId: string, id: string, kind: 'tokens' | 'connections', credentialId: string): Promise<void> {
  await client.delete({ url: `${agentsUrl(workspaceId)}/${id}/${kind}/${credentialId}`, throwOnError: true })
}

/** The default agent cannot be deleted. 409 `agent_name_taken` when an account already has the name. */
export async function updateDefaultAgent(client: Client, workspaceId: string, input: DefaultAgentInput): Promise<DefaultAgent> {
  const { data } = await client.patch({ url: `${agentsUrl(workspaceId)}/default`, body: input, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as DefaultAgent
}

/**
 * Where a running agent run shows: its chat message (the "Working" message, also in the Ask bar), its comment on a
 * task, its doc comment thread, or a conversation and thread (Esc there stops the runs the person may stop).
 */
export type AgentRunTarget =
  | { message_id: string }
  | { task_comment_id: string }
  | { page_thread_id: string }
  | { conversation_id: string; root_message_id?: string | null }

/**
 * Stops a running agent run (its driver, owners and admins): it ends within seconds, keeps its partial answer and says
 * who stopped it. Answers how many runs stopped: 0 when none goes there any more.
 */
export async function stopAgentRun(client: Client, workspaceId: string, target: AgentRunTarget): Promise<number> {
  const { data } = await client.post({ url: `/api/v1/workspaces/${workspaceId}/agent/runs/stop`, body: target, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return (data as { stopped: number }).stopped
}

/**
 * The emergency stop of an agent (owners and admins): every run of it in the workspace stops, its queued messages are
 * dropped, and the audit log has it. Routines and heartbeats stay on. `id` "default": the default agent.
 */
export async function stopAllAgentRuns(client: Client, workspaceId: string, id: string): Promise<number> {
  const { data } = await client.post({ url: `${agentsUrl(workspaceId)}/${id}/stop-runs`, throwOnError: true })
  return (data as { stopped: number }).stopped
}

/** Its routines pause; its messages and DMs stay readable. */
export async function deleteAgentProfile(client: Client, workspaceId: string, id: string): Promise<void> {
  await client.delete({ url: `${agentsUrl(workspaceId)}/${id}`, throwOnError: true })
}

/** A PNG, JPEG or WebP of at most 512 KiB (`avatarImage` makes a 256 px square); `null` removes it. */
export async function setAgentProfileAvatar(client: Client, workspaceId: string, id: string, image: Blob | null): Promise<void> {
  // `id` "default": the default agent (installation admins only).
  const url = `${agentsUrl(workspaceId)}/${id}/avatar`
  if (image) await client.put({ ...formDataBodySerializer, url, body: { file: image }, headers: { 'Content-Type': null }, throwOnError: true })
  else await client.delete({ url, throwOnError: true })
}

/** How much an agent thinks and writes, set on its card: for every person who uses it. */
export type AnswerLevel = 'short' | 'normal' | 'thorough'

export const ANSWER_LEVELS: readonly { value: AnswerLevel; label: string; help: string }[] = [
  { value: 'short', label: 'Short', help: 'Less thinking, a few lines. Fast.' },
  { value: 'normal', label: 'Normal', help: 'Its model and thinking level as set.' },
  { value: 'thorough', label: 'Thorough', help: 'More thinking, full detail. Slower, and it uses more of each person’s ChatGPT limits.' },
]

/** The line on an agent's card that says who can use it. */
export function agentAccessLabel(agent: Pick<AgentProfile, 'selected_users_only' | 'user_ids'>): string {
  if (!agent.selected_users_only) return 'Everyone can use it'
  const count = agent.user_ids?.length ?? 0
  return count === 0 ? 'Only selected people' : `Only ${count} ${count === 1 ? 'person' : 'people'}`
}

/** "Who can use this agent" while a card is edited. */
export interface AgentAccessDraft {
  selectedOnly: boolean
  userIds: string[]
}

/** The draft of an agent's card: a new agent is for everyone, with its creator ticked for a switch to "Only selected people". */
export function agentAccessDraft(agent: Pick<AgentProfile, 'selected_users_only' | 'user_ids'> | null, me: string | undefined): AgentAccessDraft {
  if (agent) return { selectedOnly: agent.selected_users_only ?? false, userIds: agent.user_ids ?? [] }
  return { selectedOnly: false, userIds: me ? [me] : [] }
}

/** The access fields to save: the list only while "Only selected people" is on (the server keeps it otherwise). */
export function agentAccessInput(selectedOnly: boolean, userIds: string[]): AgentAccessInput {
  return selectedOnly ? { selected_users_only: true, user_ids: userIds } : { selected_users_only: false }
}

/**
 * Who pays for an agent's model calls. `personal`: the person who asks, with their own ChatGPT sign-in. `workspace`:
 * the workspace's model key (Agents → Models & billing), so anyone who may use the agent can use it. Either way the agent
 * acts with the asking person's access, and that person approves its changes.
 */
export type AgentBilling = 'personal' | 'workspace'

export const AGENT_BILLINGS: { value: AgentBilling; label: string; help: string }[] = [
  { value: 'personal', label: 'Personal', help: 'Each person signs in with their own ChatGPT account and pays for their own use.' },
  { value: 'workspace', label: 'Workspace', help: "The workspace's Anthropic API key pays (Agents → Models & billing), so everyone who may use the agent can use it without their own account. Use counts for each person." },
]

/** A model a workspace key can use, with Anthropic's list prices in US dollars per million tokens. */
interface WorkspaceModelPrice {
  id: string
  name: string
  input_usd_per_mtok: number
  output_usd_per_mtok: number
  cache_read_usd_per_mtok: number
  cache_write_usd_per_mtok: number
  /** The model the picker suggests. */
  recommended?: boolean
}

/** One person's use of one agent this month, on the workspace key. */
export interface WorkspaceModelUsage {
  user_id: string
  user_name: string
  agent_user_id: string
  agent_name: string
  model: string
  requests: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  cost_usd: number
}

/** Settings → Agents → Models & billing: the workspace's Anthropic key (owners and admins). The key itself is never sent back. */
export interface WorkspaceModelAccess {
  provider: 'anthropic'
  configured: boolean
  /** The key's last 4 characters. */
  key_last4: string | null
  model: string
  /** The monthly limit in US dollars; `null`: none. */
  budget_usd: number | null
  /** This month (UTC), `YYYY-MM`. */
  month: string
  spent_usd: number
  updated_at: number | null
  updated_by_name: string | null
  models: WorkspaceModelPrice[]
  usage: WorkspaceModelUsage[]
  /** The names of the agents the workspace pays for. */
  agents: string[]
}

export interface WorkspaceModelAccessInput {
  /** A new key; absent keeps the stored one. */
  api_key?: string
  model?: string
  /** `null` removes the budget; absent keeps it. */
  budget_usd?: number | null
}

const modelAccessUrl = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/agent/model-access`

/** 403 for members who are not owners or admins. */
export async function readWorkspaceModelAccess(client: Client, workspaceId: string): Promise<WorkspaceModelAccess> {
  const { data } = await client.get({ url: modelAccessUrl(workspaceId), throwOnError: true })
  return data as WorkspaceModelAccess
}

/** 422 when the key does not look like an Anthropic key, or when no key is stored yet and none is given. */
export async function saveWorkspaceModelAccess(client: Client, workspaceId: string, input: WorkspaceModelAccessInput): Promise<WorkspaceModelAccess> {
  const { data } = await client.put({ url: modelAccessUrl(workspaceId), body: input, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as WorkspaceModelAccess
}

export async function removeWorkspaceModelAccess(client: Client, workspaceId: string): Promise<WorkspaceModelAccess> {
  const { data } = await client.delete({ url: modelAccessUrl(workspaceId), throwOnError: true })
  return data as WorkspaceModelAccess
}

/** Lists Anthropic's models with the key (free): a pasted key, or the stored one when `apiKey` is absent. */
export async function testWorkspaceModelAccess(client: Client, workspaceId: string, apiKey?: string): Promise<{ ok: boolean; detail: string }> {
  const { data } = await client.post({ url: `${modelAccessUrl(workspaceId)}/test`, body: apiKey ? { api_key: apiKey } : {}, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as { ok: boolean; detail: string }
}

/** One line for the closed Workspace model key card: the model and key, then this month's use against the budget. */
export function modelAccessSummary(access: Pick<WorkspaceModelAccess, 'configured' | 'key_last4' | 'model' | 'models' | 'budget_usd' | 'spent_usd'>): string {
  if (!access.configured) return 'No key'
  const money = (usd: number) => usd.toLocaleString(undefined, { style: 'currency', currency: 'USD' })
  const model = access.models.find((option) => option.id === access.model)?.name ?? access.model
  const use = access.budget_usd === null ? `${money(access.spent_usd)} this month` : `${money(access.spent_usd)} of ${money(access.budget_usd)} this month`
  return `${model} · key …${access.key_last4 ?? ''} · ${use}`
}

/** The month's cost per person, all agents together, most first. */
export function usageByPerson(usage: readonly WorkspaceModelUsage[]): { user_id: string; user_name: string; cost_usd: number; requests: number }[] {
  const people = new Map<string, { user_id: string; user_name: string; cost_usd: number; requests: number }>()
  for (const row of usage) {
    const person = people.get(row.user_id) ?? { user_id: row.user_id, user_name: row.user_name, cost_usd: 0, requests: 0 }
    person.cost_usd = Math.round((person.cost_usd + row.cost_usd) * 100) / 100
    person.requests += row.requests
    people.set(row.user_id, person)
  }
  return [...people.values()].sort((a, b) => b.cost_usd - a.cost_usd || a.user_name.localeCompare(b.user_name))
}

/** One agent the Ask bar can use, for the signed-in person. */
export interface AskAgent {
  user_id: string
  name: string
  avatar_url: string | null
  /** The workspace's default agent. */
  default: boolean
  billing: AgentBilling
  /** It can run for this person now; else `reason` says why not (no ChatGPT sign-in, no key, budget used). */
  ready: boolean
  reason: string | null
}

/**
 * The Ask bar's agents: the ones the person may use, the default first. `choice`: the person's own choice in this
 * workspace (`null`: automatic). `agent`: the one the bar uses now (the server picks it: the choice when it can run,
 * else the default agent when it can, else a workspace-paid agent); `null`: none can run, so the bar does not show.
 */
export interface AskAgents {
  agents: AskAgent[]
  choice: string | null
  agent: string | null
}

const askUrl = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/agent/ask`

export async function readAskAgents(client: Client, workspaceId: string): Promise<AskAgents> {
  const { data } = await client.get({ url: askUrl(workspaceId), throwOnError: true })
  return data as AskAgents
}

/** `null`: automatic again. 422 for an agent the person may not use. */
export async function chooseAskAgent(client: Client, workspaceId: string, agentUserId: string | null): Promise<AskAgents> {
  const { data } = await client.put({ url: askUrl(workspaceId), body: { agent_user_id: agentUserId }, headers: { 'Content-Type': 'application/json' }, throwOnError: true })
  return data as AskAgents
}

/** The agent the bar uses now, or `null`. */
export const askAgentOf = (view: AskAgents | undefined): AskAgent | null => view?.agents.find((agent) => agent.user_id === view.agent) ?? null

/** The agents that follow a chat thread: people's replies there reach them without a mention (docs/agent.md). */
export async function readThreadAgentFollowers(client: Client, workspaceId: string, rootId: string): Promise<string[]> {
  const { data } = await client.get({ url: `/api/v1/workspaces/${workspaceId}/agent-thread-follows/${rootId}`, throwOnError: true })
  return (data as { agent_user_ids: string[] }).agent_user_ids
}

/** "Stop agent replies in this thread": every agent stops following it until someone mentions one again. */
export async function stopThreadAgentFollows(client: Client, workspaceId: string, rootId: string): Promise<void> {
  await client.delete({ url: `/api/v1/workspaces/${workspaceId}/agent-thread-follows/${rootId}`, throwOnError: true })
}
