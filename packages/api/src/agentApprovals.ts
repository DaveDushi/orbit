/**
 * How often the team agent asks its driver for a "yes" (`agent::approval_policy` on the server): the person's mode in
 * the workspace, their "Never ask" per agent, their "Always allow" rules (also of risky actions), the built-in list of
 * risky actions, and the card under each question. Not in the OpenAPI contract, as the agent's other routes.
 */
import type { Client } from './generated/client/index'

export type ApprovalMode = 'ask_all' | 'risky_only'

/** One "Always allow" rule of one driver. */
export interface ApprovalRule {
  id: string
  /** What it allows, for example "Cloudflare: POST /client/v4/zones/{id}/purge_cache". Ids in a path are `*`. */
  label: string
  /** Why its action is risky (the rule is marked); `null` when it is not. Older rules: absent. */
  risky?: string | null
  user_id: string
  user_name: string | null
  created_at: number
}

export interface ApprovalSettings {
  mode: ApprovalMode
  modes: ApprovalMode[]
  /** The risky actions: each asks in both modes, unless the person chose Always allow (risky) or Never ask. */
  risky: string[]
  /** The agents the person may use (the default agent first), with their "Never ask". */
  agents?: NeverAskAgent[]
  /** The caller's own rules. */
  rules: ApprovalRule[]
  /** Owners and admins: every other member's rules; `null` for others. */
  others: ApprovalRule[] | null
}

/** An agent and the person's "Never ask" for it: every action of that agent for that person runs unasked. */
export interface NeverAskAgent {
  /** `default` or the custom agent's bot user id. */
  id: string
  name: string
  never_ask: boolean
}

/** What the Never ask switch warns about. */
export const NEVER_ASK_WARNING =
  'Never ask: this agent does everything for you without a question, also risky actions (deletes, emails and posts to people outside Orbit, money, access, bulk changes). Each action is in the audit log. The hard limits stay: no passwords or payment fields in the browser, no changes to its own card or approvals, no sign-in, tokens or secrets.'

const path = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/agent/approvals`
const json = { 'Content-Type': 'application/json' }

export async function readApprovalSettings(client: Client, workspaceId: string): Promise<ApprovalSettings> {
  const { data } = await client.get({ url: path(workspaceId), throwOnError: true })
  return data as ApprovalSettings
}

export async function saveApprovalMode(client: Client, workspaceId: string, mode: ApprovalMode): Promise<ApprovalSettings> {
  const { data } = await client.put({ url: path(workspaceId), body: { mode }, headers: json, throwOnError: true })
  return data as ApprovalSettings
}

/** Turns "Never ask" on or off for one agent the person may use. */
export async function saveNeverAsk(client: Client, workspaceId: string, agent: string, on: boolean): Promise<ApprovalSettings> {
  const { data } = await client.put({ url: `${path(workspaceId)}/never-ask`, body: { agent, on }, headers: json, throwOnError: true })
  return data as ApprovalSettings
}

/** What a button on a question answers: Allow (once), Always allow, Deny. */
export type ApprovalButton = 'allow' | 'always' | 'deny'

/**
 * A button on a question: the server sends the reply ("yes", or "no" for Deny) in the question's thread and writes the
 * answer on the question, in one step. 409 `agent_approval_answered` when it has an answer already (from another
 * device, or typed), 410 `agent_approval_expired`, 409 `agent_approval_no_rule` for Always allow on an older question
 * that stored no rule.
 */
export async function answerApproval(client: Client, workspaceId: string, approvalId: string, answer: ApprovalButton, recipients?: string[]): Promise<void> {
  // recipients: Always allow on an email's question, for these of its recipients (all it offers when absent).
  const body = recipients?.length ? { answer, recipients } : { answer }
  await client.post({ url: `${path(workspaceId)}/${approvalId}/answer`, body, headers: json, throwOnError: true })
}

/** The rule an email's Always allow saves per recipient (`agent.RecipientRuleLabel`). */
const MAIL_RULE = 'Send email to '

/**
 * The recipients an email's question offers Always allow for (its label "Send email to a@x, b@y"); [] for another
 * question. A later email goes without a question only when every recipient (To, Cc and Bcc) has its rule.
 */
export function alwaysRecipients(alwaysLabel: string | null): string[] {
  if (!alwaysLabel?.startsWith(MAIL_RULE)) return []
  return alwaysLabel.slice(MAIL_RULE.length).split(', ').filter(Boolean)
}

/** The Always allow button of an email's question for the chosen recipients. */
export function alwaysRecipientsButton(chosen: readonly string[], offered: number): string {
  if (chosen.length === 1) return `Always allow for ${chosen[0]}`
  return chosen.length === offered && offered === 2 ? 'Always allow both' : `Always allow these ${chosen.length}`
}

/** "Always allow" on a question: the server makes the rule it stored with that question. */
export async function alwaysAllow(client: Client, workspaceId: string, approvalId: string): Promise<ApprovalSettings> {
  const { data } = await client.post({ url: `${path(workspaceId)}/rules`, body: { approval_id: approvalId }, headers: json, throwOnError: true })
  return data as ApprovalSettings
}

export async function removeApprovalRule(client: Client, workspaceId: string, ruleId: string): Promise<ApprovalSettings> {
  const { data } = await client.delete({ url: `${path(workspaceId)}/rules/${ruleId}`, throwOnError: true })
  return data as ApprovalSettings
}

export const MODE_LABELS: Record<ApprovalMode, string> = {
  ask_all: 'Ask for everything',
  risky_only: 'Ask only for risky actions',
}

export const MODE_HELP: Record<ApprovalMode, string> = {
  ask_all:
    'The agent asks you before each write to a connected service, each Drive or Trash change, and each routine or message it schedules for later, unless you chose Always allow for it. Tasks and pages it creates or edits never ask.',
  risky_only:
    'Only risky actions ask (the list below), unless you chose Always allow for them. Other writes, also to connected services, run without a question and are recorded in the audit log.',
}

/** How long a question waits for its answer (`APPROVAL_LIFETIME_MS` on the server). */
export const APPROVAL_LIFETIME_MS = 30 * 60 * 1_000

/** The replies that answer a question: the server reads only the driver's "yes" in the thread. */
export const APPROVAL_REPLIES = { allow: 'yes', deny: 'no' } as const

/** A question of the agent, from its message: `approve:<id>`, with `:always` when it offers Always allow. */
export interface ApprovalQuestion {
  approvalId: string
  offersAlways: boolean
  /** The person who may answer: the mention that starts the question. */
  driverId: string | null
}

export function approvalQuestion(nonce: string | null | undefined, body: string): ApprovalQuestion | null {
  if (!nonce?.startsWith('approve:')) return null
  const rest = nonce.slice('approve:'.length)
  const offersAlways = rest.endsWith(':always')
  const approvalId = offersAlways ? rest.slice(0, -':always'.length) : rest
  if (!approvalId) return null
  const driverId = /^<@([^>]+)>/.exec(body.trim())?.[1] ?? null
  return { approvalId, offersAlways, driverId }
}

/** Whether `viewerId` may still answer the question with the card's buttons (the driver, before it expires). */
export function mayAnswer(question: ApprovalQuestion, viewerId: string | null, askedAt: number, now: number): boolean {
  return viewerId !== null && question.driverId === viewerId && now < askedAt + APPROVAL_LIFETIME_MS
}

/**
 * A question's body as the card shows it (`approvalQuestion` in `apps/agent/src/integrations.ts`): the question
 * without its reply instructions, which the card's buttons replace; the rule Always allow saves, and why the action is
 * risky; without the answer an answered question starts with. A body in another form stays whole.
 */
export function approvalText(answered: string): { text: string; alwaysLabel: string | null; risky: string | null } {
  const body = answeredText(answered)
  const tail = /\n+Reply \*\*yes\*\* in this thread within 30 minutes to allow it once\.[^\n]*(?:\n[\s\S]*)?$/.exec(body)
  if (!tail) return { text: body, alwaysLabel: null, risky: null }
  const alwaysLabel = /To stop asking for “(.+?)”, use \*\*Always allow(?: \(risky\))?\*\*/.exec(tail[0])?.[1] ?? null
  // older questions: "…): it asks every time."
  const risky = /This is a risky action \((.+?)\)(?:: it asks every time)?\./.exec(tail[0])?.[1] ?? null
  return { text: body.slice(0, tail.index), alwaysLabel, risky }
}

/** The line under a risky question's buttons: the risk, as information. */
export function riskyNote(risky: string): string {
  return `Risky: ${risky}.`
}

/** The Always allow button: a risky action's says so. */
export function alwaysButton(risky: string | null): string {
  return risky ? 'Always allow (risky)' : 'Always allow'
}

/**
 * The answer on a question (`agent_approval`, `chat/fork_approval.go`): the server writes it when the driver answers,
 * by a button or a typed "yes" or "no", so every device shows it. Not in the OpenAPI contract.
 */
export interface ApprovalAnswer {
  type: 'agent_approval'
  approval_id: string
  answer: 'allowed' | 'always' | 'denied'
  by_id: string | null
  by_name: string | null
  /** Unix milliseconds. */
  at: number
}

/** Whether a block is a question's answer (the apps show it on the card, not as a layout block). */
export const isApprovalBlock = (block: unknown) => (block as { type?: unknown } | null)?.type === 'agent_approval'

/** The answer on a question's message, if it has one. */
export function approvalAnswerOf(blocks: readonly unknown[] | null | undefined): ApprovalAnswer | null {
  const found = blocks?.find(isApprovalBlock)
  return found ? (found as ApprovalAnswer) : null
}

const ANSWER_LABELS: Record<ApprovalAnswer['answer'], string> = { allowed: 'Allowed once', always: 'Always allowed', denied: 'Denied' }

/**
 * An answered question's body as the card shows it: the server puts the answer first (`answeredBody` in
 * `agent/approval_answers.go`, so apps without this card show it too); the card shows it under the question instead.
 */
export function answeredText(body: string): string {
  return body.replace(/^(?:✅|🚫) \*\*(?:Allowed once|Always allowed|Denied)\*\* by [^\n]*\n+/, '')
}

/**
 * What a question's card shows now: the answer (on every device, for everyone), the buttons (its driver, while it is
 * open), that it closed without an answer here, or nothing (someone else, while it is open).
 */
export type ApprovalCardState =
  | { kind: 'answered'; answer: ApprovalAnswer['answer']; text: string; at: number }
  | { kind: 'open' }
  | { kind: 'closed'; text: string }
  | null

export function approvalCardState(question: ApprovalQuestion, answer: ApprovalAnswer | null, viewerId: string | null, askedAt: number, now: number): ApprovalCardState {
  if (answer) {
    const by = answer.by_id !== null && answer.by_id === viewerId ? 'you' : answer.by_name
    return { kind: 'answered', answer: answer.answer, text: `${ANSWER_LABELS[answer.answer]}${by ? ` by ${by}` : ''}`, at: answer.at }
  }
  if (now >= askedAt + APPROVAL_LIFETIME_MS) return { kind: 'closed', text: 'Closed. The agent asks again if it still needs it.' }
  return mayAnswer(question, viewerId, askedAt, now) ? { kind: 'open' } : null
}
