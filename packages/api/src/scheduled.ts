/**
 * Routines, reminders and scheduled messages (`/api/v1/workspaces/{id}/routines` and `/scheduled-messages`). Like the
 * agent's other routes they are not in the OpenAPI contract; see `server/internal/scheduled/`.
 */
import type { Client } from './generated/client/index'

const json = { 'Content-Type': 'application/json' }

/** A recurring job of the agent, done as its creator and posted in a conversation. */
export interface Routine {
  id: string
  workspace_id: string
  agent_user_id: string
  /** The agent's name, as people mention it. */
  agent_name: string
  creator_id: string
  creator_name: string
  /** `null`: the conversation was deleted. */
  conversation_id: string | null
  conversation_name: string | null
  conversation_kind: 'public' | 'private' | 'dm' | null
  name: string
  prompt: string
  /** 5-field cron: minute hour day month weekday. */
  schedule: string
  time_zone: string
  status: 'active' | 'paused'
  /** Why Orbit paused it; `null` when a person did. */
  paused_reason: string | null
  next_run_at: number | null
  last_run_at: number | null
  /** Of the newest scheduled run: `started` while it runs, then `done` or `failed`; `skipped` (see `last_error`). */
  last_run_status: 'started' | 'done' | 'failed' | 'skipped' | null
  last_run_message_id: string | null
  last_error: string | null
  created_at: number
  updated_at: number
  /** The saved script it runs on each run; `null`: only its instruction. */
  script_id: string | null
  script_name: string | null
  /** The script's code hash now. */
  script_hash: string | null
  /** The creator approved the script's current code: its runs may write. While `false`, script runs write nothing. */
  script_approved: boolean
  /** The caller may change it and resume it (only its creator). */
  can_edit: boolean
  /** The caller may pause and delete it (its creator, owners and admins). */
  can_stop: boolean
  /**
   * Its runs are skipped quietly until then (the 1st of next month, UTC): the workspace's model budget, or its agent's
   * monthly tokens, is used. `null` (absent from an older Orbit): it runs.
   */
  limit_paused_until?: number | null
}

/** The routine card's pause by a used monthly limit, such as "Paused until Jan 1 — budget used"; `null`: none. */
export function limitPausedLabel(routine: Pick<Routine, 'status' | 'limit_paused_until'>): string | null {
  if (routine.status !== 'active' || !routine.limit_paused_until) return null
  const day = new Date(routine.limit_paused_until).toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' })
  return `Paused until ${day} — budget used`
}

export interface RoutineChange {
  name?: string
  prompt?: string
  schedule?: string
  time_zone?: string
  conversation_id?: string
  /** Another agent of the workspace runs it. */
  agent_user_id?: string
  status?: 'active' | 'paused'
  /** One of the creator's saved scripts, or `''` for none. Another script needs its own approval. */
  script_id?: string
  /** Approves the routine's script at exactly this code hash (refused when the script changed meanwhile). */
  approve_script_hash?: string
}

/** One tool call of a routine run; `would_do` is a write that a test run did not make. */
interface RoutineRunCall {
  name: string
  args: string
  status: 'ok' | 'error' | 'dry_run'
  would_do?: string
}

/** One of a routine's last 20 runs. */
export interface RoutineRun {
  id: string
  routine_id: string
  /** A test run: in the creator's DM, nothing written. */
  test: boolean
  status: 'started' | 'skipped' | 'done' | 'failed'
  /** `script`: an approved script; `dry`: a test run or a changed script (nothing written). */
  writes: 'normal' | 'script' | 'dry'
  conversation_id: string | null
  message_id: string | null
  script_name: string | null
  script_hash: string | null
  /** The trigger event that started the run, and its topic; null for a scheduled or test run. */
  event_id?: string | null
  event_topic?: string | null
  started_at: number
  finished_at: number | null
  output: string | null
  error: string | null
  tool_calls: RoutineRunCall[]
}

/** A script an agent saved for a person; a routine can run it. */
export interface Script {
  id: string
  workspace_id: string
  owner_id: string
  owner_name: string
  name: string
  description: string
  code: string
  /** SHA-256 of the code: a routine's write approval is bound to it. */
  code_hash: string
  created_at: number
  updated_at: number
  /** The routines that run it, and whether their creator approved this exact code. */
  routines: { id: string; name: string; approved: boolean }[]
  /** Only its owner changes it. */
  can_edit: boolean
  /** Its owner, owners and admins delete it. */
  can_delete: boolean
}

export interface ScriptChange {
  name?: string
  description?: string
  code?: string
}

const routinesUrl = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/routines`

export async function listRoutines(client: Client, workspaceId: string): Promise<Routine[]> {
  const { data } = await client.get({ url: routinesUrl(workspaceId), throwOnError: true })
  return (data as { routines: Routine[] }).routines
}

export async function updateRoutine(client: Client, workspaceId: string, id: string, change: RoutineChange): Promise<Routine> {
  const { data } = await client.patch({ url: `${routinesUrl(workspaceId)}/${id}`, body: change, headers: json, throwOnError: true })
  return data as Routine
}

export async function deleteRoutine(client: Client, workspaceId: string, id: string): Promise<void> {
  await client.delete({ url: `${routinesUrl(workspaceId)}/${id}`, throwOnError: true })
}

/** Runs the routine now as a test run (its creator only): the result comes in their DM with the agent. */
export async function testRoutine(client: Client, workspaceId: string, id: string): Promise<RoutineRun> {
  const { data } = await client.post({ url: `${routinesUrl(workspaceId)}/${id}/test`, throwOnError: true })
  return data as RoutineRun
}

/** How a trigger checks a delivery; `orbit-mail`: no URL, each new mail in one Orbit Mail mailbox starts a run. */
export type TriggerVerify = 'shopify' | 'hmac-sha256' | 'token-only' | 'orbit-mail'

type TriggerEventStatus = 'queued' | 'claimed' | 'started' | 'filtered' | 'ignored' | 'skipped' | 'failed'

/** One delivery to a trigger, without its payload. */
interface TriggerEvent {
  id: string
  status: TriggerEventStatus
  topic: string | null
  detail: string | null
  run_id: string | null
  payload_bytes: number
  received_at: number
}

/** An event trigger of a routine: a webhook URL (shown once) that starts a run. Never has the token or secret. */
export interface RoutineTrigger {
  id: string
  routine_id: string
  name: string
  verify: TriggerVerify
  signature_header: string | null
  integration_id: string | null
  integration_name: string | null
  /** A mail trigger's mailbox. */
  mailbox_id: string | null
  mailbox_name: string | null
  has_secret: boolean
  topics: string[]
  /** A mail trigger's "Only mail from" list: exact sender addresses, lower case; empty: every sender. */
  from_addresses: string[]
  enabled: boolean
  created_at: number
  updated_at: number
  last_event_at: number | null
  events: TriggerEvent[]
  can_edit: boolean
  can_stop: boolean
}

export interface NewTrigger {
  name: string
  verify: TriggerVerify
  signature_header?: string
  secret?: string
  integration_id?: string
  /** orbit-mail: a mailbox the routine's creator reads. */
  mailbox_id?: string
  topics?: string[]
  /** orbit-mail: only mail from these exact addresses starts a run (its From domain must pass DMARC, DKIM or SPF). */
  from_addresses?: string[]
}

/** A change of a trigger; absent fields stay. `from_addresses`: a mail trigger's whole new list, [] for every sender. */
export interface TriggerChange {
  name?: string
  enabled?: boolean
  topics?: string[]
  from_addresses?: string[]
}

/** A new or rotated trigger: its URL, and a secret Orbit made, are shown only in this answer. A mail trigger: `url` is ''. */
export interface TriggerSecrets {
  trigger: RoutineTrigger
  url: string
  secret: string | null
}

const triggersUrl = (workspaceId: string, routineId: string) => `${routinesUrl(workspaceId)}/${routineId}/triggers`

export async function listTriggers(client: Client, workspaceId: string, routineId: string): Promise<{ triggers: RoutineTrigger[]; signature_headers: string[] }> {
  const { data } = await client.get({ url: triggersUrl(workspaceId, routineId), throwOnError: true })
  return data as { triggers: RoutineTrigger[]; signature_headers: string[] }
}

export async function createTrigger(client: Client, workspaceId: string, routineId: string, input: NewTrigger): Promise<TriggerSecrets> {
  const { data } = await client.post({ url: triggersUrl(workspaceId, routineId), body: input, headers: json, throwOnError: true })
  return data as TriggerSecrets
}

export async function updateTrigger(client: Client, workspaceId: string, routineId: string, id: string, change: TriggerChange): Promise<RoutineTrigger> {
  const { data } = await client.patch({ url: `${triggersUrl(workspaceId, routineId)}/${id}`, body: change, headers: json, throwOnError: true })
  return data as RoutineTrigger
}

export async function rotateTrigger(client: Client, workspaceId: string, routineId: string, id: string, newSecret = false): Promise<TriggerSecrets> {
  const { data } = await client.post({ url: `${triggersUrl(workspaceId, routineId)}/${id}/rotate`, body: { new_secret: newSecret }, headers: json, throwOnError: true })
  return data as TriggerSecrets
}

export async function deleteTrigger(client: Client, workspaceId: string, routineId: string, id: string): Promise<void> {
  await client.delete({ url: `${triggersUrl(workspaceId, routineId)}/${id}`, throwOnError: true })
}

/** A topic filter as typed: one topic per line or comma, without blanks and repeats. */
export function topicsFromText(text: string): string[] {
  const seen = new Set<string>()
  return text
    .split(/[\n,]/)
    .map((topic) => topic.trim())
    .filter((topic) => topic && !seen.has(topic) && (seen.add(topic), true))
}

/** The most sender addresses of one mail trigger (the server's limit). */
export const MAX_FROM_ADDRESSES = 20

/** An "Only mail from" list as typed: one address per line, comma or space, lower case, without blanks and repeats. */
export function fromAddressesFromText(text: string): string[] {
  const seen = new Set<string>()
  return text
    .split(/[\s,;]+/)
    .map((address) => address.trim().toLowerCase())
    .filter((address) => address && !seen.has(address) && (seen.add(address), true))
}

/** What is wrong with an "Only mail from" list, or null. The server checks each address fully. */
export function fromAddressesProblem(addresses: string[]): string | null {
  const wrong = addresses.find((address) => !/^[^\s@<>"*]+@[^\s@<>"*]+\.[^\s@<>"*]+$/.test(address))
  if (wrong) return `“${wrong}” is not a mail address: give exact addresses such as orders@example.com, without names or wildcards.`
  if (addresses.length > MAX_FROM_ADDRESSES) return `Give at most ${MAX_FROM_ADDRESSES} sender addresses.`
  return null
}

/** How a trigger checks deliveries, in a few words. */
export function triggerVerifyLabel(trigger: Pick<RoutineTrigger, 'verify' | 'integration_name' | 'signature_header' | 'mailbox_name'>): string {
  if (trigger.verify === 'orbit-mail') return `New mail in ${trigger.mailbox_name ?? 'a deleted mailbox'}`
  if (trigger.verify === 'shopify') return trigger.integration_name ? `Shopify signature (${trigger.integration_name} app secret)` : 'Shopify signature'
  if (trigger.verify === 'hmac-sha256') return `HMAC-SHA256 in ${trigger.signature_header ?? 'a header'}`
  return 'URL token only'
}

/** An event's status for people: what happened to the delivery. */
export function triggerEventLabel(status: TriggerEventStatus): string {
  switch (status) {
    case 'queued':
    case 'claimed':
      return 'Starting'
    case 'started':
      return 'Ran'
    case 'filtered':
      return 'Other topic'
    case 'ignored':
      return 'Ignored'
    case 'skipped':
      return 'Not run'
    case 'failed':
      return 'Failed'
  }
}

/** The new trigger's fields are complete: a name, and for Shopify an integration or a secret. */
export function triggerFormProblem(input: NewTrigger): string | null {
  if (!input.name.trim()) return 'Give the trigger a name.'
  if (input.verify === 'shopify' && !input.integration_id && !input.secret?.trim()) return 'Pick the Shopify integration or paste the app’s secret.'
  if (input.verify === 'orbit-mail' && !input.mailbox_id) return 'Pick the mailbox.'
  if (input.from_addresses?.length) return fromAddressesProblem(input.from_addresses)
  if (input.secret !== undefined && input.secret.trim() !== '' && input.secret.trim().length < 16) return 'The secret must have at least 16 characters.'
  return null
}

export async function listRoutineRuns(client: Client, workspaceId: string, id: string): Promise<RoutineRun[]> {
  const { data } = await client.get({ url: `${routinesUrl(workspaceId)}/${id}/runs`, throwOnError: true })
  return (data as { runs: RoutineRun[] }).runs
}

const scriptsUrl = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/scripts`

export async function listScripts(client: Client, workspaceId: string): Promise<Script[]> {
  const { data } = await client.get({ url: scriptsUrl(workspaceId), throwOnError: true })
  return (data as { scripts: Script[] }).scripts
}

export async function updateScript(client: Client, workspaceId: string, id: string, change: ScriptChange): Promise<Script> {
  const { data } = await client.patch({ url: `${scriptsUrl(workspaceId)}/${id}`, body: change, headers: json, throwOnError: true })
  return data as Script
}

export async function deleteScript(client: Client, workspaceId: string, id: string): Promise<void> {
  await client.delete({ url: `${scriptsUrl(workspaceId)}/${id}`, throwOnError: true })
}

/** A message posted as its author later (`message`), or a reminder from the agent in the author's DM with it. */
export interface ScheduledMessage {
  id: string
  workspace_id: string
  kind: 'message' | 'reminder'
  conversation_id: string | null
  conversation_name: string | null
  conversation_kind: 'public' | 'private' | 'dm' | null
  body: string
  send_at: number
  /** A sent message has no row any more; `failed` keeps its `error`. */
  status: 'scheduled' | 'failed'
  error: string | null
  created_at: number
  updated_at: number
}

const scheduledUrl = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/scheduled-messages`

export async function listScheduled(client: Client, workspaceId: string): Promise<ScheduledMessage[]> {
  const { data } = await client.get({ url: scheduledUrl(workspaceId), throwOnError: true })
  return (data as { scheduled: ScheduledMessage[] }).scheduled
}

/** `sendAt` is an ISO time with an offset. */
export async function scheduleMessage(client: Client, workspaceId: string, conversationId: string, body: string, sendAt: string): Promise<ScheduledMessage> {
  const { data } = await client.post({
    url: scheduledUrl(workspaceId),
    body: { kind: 'message', conversation_id: conversationId, body, send_at: sendAt },
    headers: json,
    throwOnError: true,
  })
  return data as ScheduledMessage
}

export async function updateScheduled(client: Client, workspaceId: string, id: string, change: { body?: string; send_at?: string }): Promise<ScheduledMessage> {
  const { data } = await client.patch({ url: `${scheduledUrl(workspaceId)}/${id}`, body: change, headers: json, throwOnError: true })
  return data as ScheduledMessage
}

export async function deleteScheduled(client: Client, workspaceId: string, id: string): Promise<void> {
  await client.delete({ url: `${scheduledUrl(workspaceId)}/${id}`, throwOnError: true })
}

/** A follow-up that an agent set for itself in one of the person's runs (Settings → Agents → Routines → Set by the agent). */
interface AgentFollowup {
  id: string
  agent_user_id: string
  agent_name: string
  title: string
  /** Why the agent set it and what it checks then. */
  note: string
  /** 5-field cron of a recurring follow-up; `null`: once. */
  schedule: string | null
  time_zone: string
  status: 'active' | 'done' | 'cancelled'
  /** Where it wakes up, in words ("the DM with Donna", "a thread in #sales"). */
  place: string
  conversation_id: string
  root_message_id: string | null
  next_run_at: number | null
  last_run_at: number | null
  last_error: string | null
  runs: number
  created_at: number
}

/** An agent's heartbeat for the person (the defaults while none is saved): it wakes up on its own in their working hours. */
export interface AgentHeartbeat {
  agent_user_id: string
  agent_name: string
  enabled: boolean
  every_hours: number
  start_hour: number
  end_hour: number
  /** The person's work days (0 = Sunday … 6 = Saturday), the same for all their heartbeats. */
  work_days: number[]
  work_days_text: string
  time_zone: string
  beats_per_day: number
  next_beat_at: number | null
  last_beat_at: number | null
  /** Of the last beat: `started`, `quiet` (said nothing), `messaged` or `failed`. */
  last_outcome: 'started' | 'quiet' | 'messaged' | 'failed' | null
  last_error: string | null
  /** `user`: the person's own choice, which wins; `default`: on while they use the agent (the default rule). */
  source: 'user' | 'default'
  /** The workspace's switch (owners and admins): on by default for people who use the agent. */
  default_on: boolean
  can_set_default: boolean
  /** This agent gives the person's personal check-ins now (their personal PA, or the Team PA as its fallback). */
  personal: boolean
  /** This agent is the workspace's Team PA. */
  team_pa: boolean
  /** "Include my mail" (on by default): the beat checks the person's own mailboxes. Only their personal PA reads them. */
  include_mail: boolean
}

export type HeartbeatChange = Partial<Pick<AgentHeartbeat, 'enabled' | 'every_hours' | 'start_hour' | 'end_hour' | 'time_zone' | 'work_days' | 'include_mail'>>

const followupsUrl = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/agent-followups`
const heartbeatsUrl = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/agent-heartbeats`

export async function listFollowups(client: Client, workspaceId: string): Promise<AgentFollowup[]> {
  const { data } = await client.get({ url: followupsUrl(workspaceId), throwOnError: true })
  return (data as { followups: AgentFollowup[] }).followups
}

export async function cancelFollowup(client: Client, workspaceId: string, id: string): Promise<void> {
  await client.delete({ url: `${followupsUrl(workspaceId)}/${id}`, throwOnError: true })
}

export async function listHeartbeats(client: Client, workspaceId: string): Promise<AgentHeartbeat[]> {
  const { data } = await client.get({ url: heartbeatsUrl(workspaceId), throwOnError: true })
  return (data as { heartbeats: AgentHeartbeat[] }).heartbeats
}

export async function setHeartbeat(client: Client, workspaceId: string, agentUserId: string, change: HeartbeatChange): Promise<AgentHeartbeat> {
  const { data } = await client.put({ url: `${heartbeatsUrl(workspaceId)}/${agentUserId}`, body: change, headers: json, throwOnError: true })
  return data as AgentHeartbeat
}

/** Owners and admins: the agent's heartbeat on by default for people who use it in the workspace, or not. */
export async function setHeartbeatDefault(client: Client, workspaceId: string, agentUserId: string, enabled: boolean): Promise<void> {
  await client.put({ url: `/api/v1/workspaces/${workspaceId}/agent-heartbeat-defaults/${agentUserId}`, body: { enabled }, headers: json, throwOnError: true })
}

/** The beats of a heartbeat setting, in words: "Sun–Thu at 9:00, 12:00 and 15:00". */
export function heartbeatTimes(beat: Pick<AgentHeartbeat, 'every_hours' | 'start_hour' | 'end_hour' | 'work_days_text'>): string {
  const hours: string[] = []
  for (let hour = beat.start_hour; hour <= beat.end_hour; hour += Math.max(1, beat.every_hours)) hours.push(`${hour}:00`)
  const list = hours.length > 1 ? `${hours.slice(0, -1).join(', ')} and ${hours[hours.length - 1]}` : hours[0]
  const days = beat.work_days_text === 'every day' ? 'Every day' : beat.work_days_text
  return `${days} at ${list}`
}

/** The person's work days for the heartbeat (Agents → Routines → Heartbeat): their choice, else their time zone's. */
interface WorkDays {
  days: number[]
  default_days: number[]
  is_default: boolean
  time_zone: string
  text: string
}

/** The short day names, 0 = Sunday. */
export const DAY_NAMES = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'] as const

export async function readWorkDays(client: Client, workspaceId: string): Promise<WorkDays> {
  const { data } = await client.get({ url: `/api/v1/workspaces/${workspaceId}/agent-work-days`, throwOnError: true })
  return data as WorkDays
}

/** `null`: back to the default of the person's time zone. 422 for no day or a day outside 0–6. */
export async function saveWorkDays(client: Client, workspaceId: string, days: number[] | null): Promise<WorkDays> {
  const { data } = await client.put({ url: `/api/v1/workspaces/${workspaceId}/agent-work-days`, body: { days }, headers: json, throwOnError: true })
  return data as WorkDays
}

/** days with day added or removed (never empty), sorted. */
export function toggleDay(days: readonly number[], day: number): number[] {
  const next = days.includes(day) ? days.filter((value) => value !== day) : [...days, day]
  return next.length ? next.sort((a, b) => a - b) : [...days]
}

/** The workspace's Team PA (Settings → Agents → Team PA): an internal agent for team items, posting in a team channel. */
export interface TeamPA {
  /** `null`: no Team PA (the default agent is everyone's personal PA). */
  agent_user_id: string | null
  agent_name: string | null
  /** `null`: the workspace's default channel. */
  conversation_id: string | null
  conversation_name: string | null
  /** 1: 9:00; 2: 9:00 and 14:00, on weekdays, in the time zone of the owner or admin who set it. */
  beats_per_day: number
  /** The owner or admin who set it: the team beat runs with their permissions. */
  driver_name: string | null
  next_beat_at: number | null
  last_beat_at: number | null
  last_outcome: 'started' | 'quiet' | 'messaged' | 'failed' | null
  last_error: string | null
  can_edit: boolean
  /** For owners and admins: the agents that can be the Team PA, and their channels. */
  candidates: { user_id: string; name: string }[]
  channels: { id: string; name: string; is_default: boolean }[]
}

export interface TeamPAChange {
  agent_user_id: string | null
  conversation_id: string | null
  beats_per_day: number
}

export async function readTeamPA(client: Client, workspaceId: string): Promise<TeamPA> {
  const { data } = await client.get({ url: `/api/v1/workspaces/${workspaceId}/agent-team-pa`, throwOnError: true })
  return data as TeamPA
}

export async function saveTeamPA(client: Client, workspaceId: string, change: TeamPAChange): Promise<TeamPA> {
  const { data } = await client.put({ url: `/api/v1/workspaces/${workspaceId}/agent-team-pa`, body: change, headers: json, throwOnError: true })
  return data as TeamPA
}

/** Why an agent's heartbeat is on or off for the person, in words (Agents → Routines → Heartbeat). */
export function heartbeatWhy(beat: Pick<AgentHeartbeat, 'source' | 'enabled' | 'default_on' | 'personal' | 'team_pa'>): string {
  if (beat.source === 'user') return 'Your choice.'
  if (beat.enabled) return beat.team_pa ? 'On by default: the Team PA gives you your personal check-ins, because your personal PA cannot run for you.' : 'On by default: your personal PA.'
  if (!beat.default_on) return 'Off by default in this workspace.'
  if (beat.team_pa) return 'Off: as the Team PA it checks in on the team in its channel, not on you.'
  return beat.personal ? 'Off by default: you have not given an agent work in the last 14 days.' : 'Off: another agent is your personal PA.'
}
