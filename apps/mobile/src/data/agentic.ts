/**
 * The Agents settings' rules without React, so Bun tests check them: which tabs and web links a person sees, and how
 * the agent and routine forms become the API's bodies (the web's `AgentsPage` and `RoutinesPage`).
 */
import { AGENT_DEFAULT_CHOICE as DEFAULT, ANSWER_LEVELS, FULL_ACCESS_TOOLS, agentAccessDraft, agentAccessInput, type AgentBilling, type AgentProfile, type AgentProfileInput, type AgentProfiles, type AnswerLevel, type DefaultAgentInput, type ExternalAgentInput } from '@orbit/api/agent'
import type { AgentSkill } from '@orbit/api/agentSkills'
import { ApiProblem } from '@orbit/api/problem'
import type { Routine, RoutineChange, Script } from '@orbit/api/scheduled'
import type { ConversationRecord } from '@orbit/api/generated/types.gen'

import { multipart, type UploadFile } from './account-api'
import type { OrbitClient } from './orbit'
import { hourOf } from './format'

export type AgenticTab = 'agents' | 'routines' | 'skills' | 'models' | 'safety' | 'memory'

/**
 * The web's `AGENTIC_TABS` (Settings → Agents): every tab needs the team agent. `agent` is the server's `enabled`,
 * `null` while it loads or after an error: only a known "off" hides the tabs (the screen then opens API & MCP), so a
 * slow or failed answer never hides them silently. Each tab keeps its own access check (Skills shows members a note,
 * as on the web).
 */
export function agenticTabs(agent: boolean | null): { value: AgenticTab; label: string }[] {
  if (agent === false) return []
  return [
    { value: 'agents', label: 'Agents' },
    { value: 'routines', label: 'Routines' },
    { value: 'skills', label: 'Skills' },
    { value: 'models', label: 'Models' },
    { value: 'safety', label: 'Safety' },
    { value: 'memory', label: 'Memory' },
  ]
}

/** Old tabs (links from before 2026-12-24): You's first card was the ChatGPT sign-in, Workspace's the model key. */
const MOVED_TABS: Readonly<Record<string, AgenticTab>> = { you: 'agents', workspace: 'models', admin: 'models' }

/** The tab a link asks for (`?tab=routines`, or an old tab's new place), when this person has it; else Agents. */
export function pickedTab(tabs: readonly { value: AgenticTab }[], wanted: string | undefined): AgenticTab {
  const tab = wanted ? (MOVED_TABS[wanted] ?? wanted) : undefined
  return tabs.find((item) => item.value === tab)?.value ?? 'agents'
}

/** The tool that calls connectors: on exactly when the agent may use one, so it is not in the tool list. */
export const INTEGRATION_TOOL = 'use_integration'

/** The tools by group, in the server's order, without the services tool and full app access (its own switch). */
export function toolGroups(tools: AgentProfiles['tools']): [string, AgentProfiles['tools']][] {
  const groups = new Map<string, AgentProfiles['tools']>()
  for (const tool of tools) {
    if (tool.name !== INTEGRATION_TOOL && !FULL_ACCESS_TOOLS.includes(tool.name)) groups.set(tool.group, [...(groups.get(tool.group) ?? []), tool])
  }
  return [...groups.entries()]
}

export const answerLevelLabel = (level: AnswerLevel) => ANSWER_LEVELS.find((option) => option.value === level)?.label ?? 'Normal'

export function channelsLabel(agent: Pick<AgentProfile, 'all_channels' | 'channels'>): string {
  if (agent.all_channels) return 'Every channel and direct messages'
  if (agent.channels.length === 0) return 'Direct messages only'
  return `${agent.channels.map((channel) => `#${channel.name}`).join(', ')} and direct messages`
}

/** How many of the workspace's connectors the agent may use (owners and admins see them; Connectors → Agent access sets them). */
export function servicesLabel(profiles: Pick<AgentProfiles, 'can_manage' | 'integrations'>, ids: readonly string[]): string {
  if (!profiles.can_manage || profiles.integrations.length === 0) return 'No connectors'
  const on = profiles.integrations.filter((integration) => ids.includes(integration.id)).length
  if (on === profiles.integrations.length) return 'All connectors'
  return on === 0 ? 'No connectors' : `${on} of ${profiles.integrations.length} connectors`
}

/** What the agent sheet edits. `model` and `thinking` hold `DEFAULT` for the installation's choice. */
export interface AgentForm {
  name: string
  instructions: string
  /** The short description (one line) that members see. */
  summary: string
  tools: string[]
  /** The connectors it may use (read only here: Connectors → Agent access sets them). */
  services: string[]
  model: string
  thinking: string
  answerLevel: AnswerLevel
  /** Who pays for its model calls (the web's "Who pays"). */
  billing: AgentBilling
  allChannels: boolean
  channelIds: string[]
  /** An external agent's "Allow direct messages". */
  allowDms: boolean
  /** "Who can use this agent": only `userIds`, else everyone in the workspace. */
  selectedOnly: boolean
  userIds: string[]
}

/** `me`: a new agent's list starts with its creator (used once "Only selected people" is on). */
export function agentFormOf(agent: AgentProfile | null, defaultAgent?: AgentProfiles['default_agent'], me?: string): AgentForm {
  const source = agent ?? defaultAgent ?? null
  return {
    name: source?.name ?? '',
    instructions: source?.instructions ?? '',
    summary: source?.summary ?? '',
    tools: (agent?.tools ?? []).filter((tool) => tool !== INTEGRATION_TOOL),
    services: source?.integration_ids ?? [],
    model: source?.model ?? DEFAULT,
    thinking: source?.thinking ?? DEFAULT,
    answerLevel: source?.answer_level ?? 'normal',
    billing: source?.billing ?? 'personal',
    allChannels: agent?.all_channels ?? false,
    channelIds: agent?.channels.map((channel) => channel.id) ?? [],
    allowDms: agent?.external?.allow_dms ?? true,
    ...agentAccessDraft(agent, me),
  }
}

const shared = (form: AgentForm) => ({
  instructions: form.instructions,
  summary: form.summary.trim(),
  model: form.model === DEFAULT ? null : form.model,
  thinking: form.thinking === DEFAULT ? null : form.thinking,
  answer_level: form.answerLevel,
  billing: form.billing,
})

/**
 * A custom agent's body: the services tool is on exactly when it may use a connector. Connectors → Agent access sets
 * which ones, so the body leaves `integration_ids` out and the server keeps them.
 */
export function customAgentInput(form: AgentForm): AgentProfileInput {
  return {
    ...shared(form),
    name: form.name.trim(),
    tools: form.services.length ? [...form.tools, INTEGRATION_TOOL] : form.tools,
    all_channels: form.allChannels,
    channel_ids: form.channelIds,
    ...agentAccessInput(form.selectedOnly, form.userIds),
  }
}

/**
 * The save call of a custom agent's sheet. An external agent has its own route and fields (the custom route answers
 * 422 for it), so it sends only what this sheet shows for it: name, channels, direct messages and who can use it.
 */
export function agentSave(agent: AgentProfile | null, form: AgentForm): { external: false; input: AgentProfileInput } | { external: true; input: ExternalAgentInput } {
  if (agent?.kind === 'external') return { external: true, input: { name: form.name.trim(), channel_ids: form.channelIds, allow_dms: form.allowDms, ...agentAccessInput(form.selectedOnly, form.userIds) } }
  return { external: false, input: customAgentInput(form) }
}

/** The default agent's body: the name only when it changed, since a rename needs an installation admin. */
export function defaultAgentInput(form: AgentForm, savedName: string): DefaultAgentInput {
  const name = form.name.trim()
  return { ...shared(form), ...(name !== savedName ? { name } : {}) }
}

/** The web's rule for the name field: 2 to 40 characters. */
export const agentNameValid = (name: string) => name.trim().length >= 2 && name.trim().length <= 40

/** The channels an agent can be given: open channels and private ones the person is in, not archived, no DMs. */
export function agentChannelChoices(conversations: readonly ConversationRecord[], userId: string): ConversationRecord[] {
  return conversations.filter((conversation) => conversation.kind !== 'dm' && !conversation.archived && (conversation.kind === 'public' || conversation.member_ids.includes(userId)))
}

/** Where a routine may post: conversations the person is in, not archived; a DM only when the agent is in it. */
export function routineTargets(conversations: readonly ConversationRecord[], userId: string, agentUserId: string): ConversationRecord[] {
  return conversations.filter((conversation) => conversation.member_ids.includes(userId) && !conversation.archived && (conversation.kind !== 'dm' || conversation.member_ids.includes(agentUserId)))
}

/** The script choice "none". */
export const NO_SCRIPT = 'none'

export interface RoutineForm {
  name: string
  agentId: string
  prompt: string
  schedule: string
  timeZone: string
  target: string
  scriptId: string
}

export function routineFormOf(routine: Routine): RoutineForm {
  return {
    name: routine.name,
    agentId: routine.agent_user_id,
    prompt: routine.prompt,
    schedule: routine.schedule,
    timeZone: routine.time_zone,
    target: routine.conversation_id ?? '',
    scriptId: routine.script_id ?? NO_SCRIPT,
  }
}

export const routineFormValid = (form: RoutineForm) => form.name.trim() !== '' && form.prompt.trim() !== '' && form.schedule.trim() !== ''

/**
 * The routine's change, as the web's Edit routine sends it: the target and agent only when they changed, and a newly
 * picked script with its code hash, since picking it with its code in view is the creator's yes to that version.
 */
export function routineChange(routine: Routine, form: RoutineForm, scripts: readonly Script[]): RoutineChange {
  const newScript = form.scriptId !== (routine.script_id ?? NO_SCRIPT)
  const script = scripts.find((item) => item.id === form.scriptId)
  return {
    name: form.name,
    prompt: form.prompt,
    schedule: form.schedule,
    time_zone: form.timeZone,
    ...(form.target && form.target !== routine.conversation_id ? { conversation_id: form.target } : {}),
    ...(form.agentId !== routine.agent_user_id ? { agent_user_id: form.agentId } : {}),
    ...(newScript ? { script_id: form.scriptId === NO_SCRIPT ? '' : form.scriptId, ...(script ? { approve_script_hash: script.code_hash } : {}) } : {}),
  }
}

/** Where a routine posts, in words. */
export function routineTarget(routine: Pick<Routine, 'conversation_kind' | 'conversation_name'>): string {
  if (routine.conversation_kind === 'dm') return 'Direct message'
  return routine.conversation_name ? `#${routine.conversation_name}` : 'Deleted conversation'
}

/** The actions on a routine's row, from the server's `can_edit` and `can_stop`. */
export function routineActions(routine: Pick<Routine, 'status' | 'can_edit' | 'can_stop'>) {
  return {
    pause: routine.status === 'active' && routine.can_stop,
    resume: routine.status !== 'active' && routine.can_edit,
    edit: routine.can_edit,
    test: routine.can_edit,
    remove: routine.can_stop,
  }
}

/** "Today 17:00", "Tomorrow 09:00", or "Mon, Nov 16, 09:00" (local), as the web's `whenLabel`. */
export function whenLabel(at: number | Date, now: Date = new Date()): string {
  const date = new Date(at)
  const time = date.toLocaleTimeString(undefined, { hour: hourOf(), minute: '2-digit' })
  const day = new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
  const days = Math.round((day - today) / 86_400_000)
  if (days === 0) return `Today ${time}`
  if (days === 1) return `Tomorrow ${time}`
  return `${date.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' })}, ${time}`
}

/** The server's reason for a refusal, or `fallback`. */
export function problemDetail(error: unknown, fallback: string): string {
  return error instanceof ApiProblem && error.detail ? error.detail : fallback
}

/**
 * An agent's avatar (`id` "default": the default agent), with the app's multipart part: a picked file only implements
 * `Blob`, so the shared form serializer would send it as JSON. `null` removes it.
 */
export async function setAgentAvatar(client: OrbitClient, workspaceId: string, id: string, file: UploadFile | null): Promise<void> {
  const url = `/api/v1/workspaces/${workspaceId}/agents/${id}/avatar`
  if (file) await client.put({ url, body: { file }, bodySerializer: multipart(file), headers: { 'Content-Type': null }, throwOnError: true })
  else await client.delete({ url, throwOnError: true })
}

/** The routine's time zone choices: the zones this engine knows, with the saved one kept when it is not among them. */
export function timeZoneChoices(saved: string): string[] {
  let zones: string[] = []
  try {
    zones = (Intl as { supportedValuesOf?: (key: string) => string[] }).supportedValuesOf?.('timeZone') ?? []
  } catch {
    zones = []
  }
  return zones.includes(saved) ? zones : [saved, ...zones]
}

// ---- skills

export type SkillMode = 'install' | 'upload' | 'write'

export interface SkillDraft {
  source: string
  file: UploadFile | null
  name: string
  description: string
  body: string
}

/** The web's Add skill: an address to install from, a .zip, or a written SKILL.md with all three fields. */
export function skillDraftReady(mode: SkillMode, draft: SkillDraft): boolean {
  if (mode === 'install') return draft.source.trim() !== ''
  if (mode === 'upload') return draft.file !== null
  return draft.name.trim() !== '' && draft.description.trim() !== '' && draft.body.trim() !== ''
}

/** The agents a skill is on for after one box changes (`default` is the default agent). */
export const skillAgents = (agents: readonly string[], key: string, on: boolean) => (on ? [...agents.filter((item) => item !== key), key] : agents.filter((item) => item !== key))

/** A .zip with SKILL.md, sent with the app's multipart part (the shared `uploadAgentSkill` needs a real Blob). */
export async function uploadSkillZip(client: OrbitClient, workspaceId: string, file: UploadFile): Promise<AgentSkill> {
  const { data } = await client.post({ url: `/api/v1/workspaces/${workspaceId}/agent-skills/upload`, body: { file }, bodySerializer: multipart(file), headers: { 'Content-Type': null }, throwOnError: true })
  return data as AgentSkill
}
