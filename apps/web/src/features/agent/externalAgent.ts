import type { AgentPushDelivery, ExternalAgentScope } from '@orbit/api/agent'

/** The permissions on an external agent's card, by area. `tasks:read` is always on. */
export const SCOPE_ROWS: { label: string; read: ExternalAgentScope; write: ExternalAgentScope; hint: string }[] = [
  { label: 'Chat', read: 'chat:read', write: 'chat:write', hint: 'Write: answer and show that it is working, in its channels and DMs only.' },
  { label: 'Tasks', read: 'tasks:read', write: 'tasks:write', hint: 'In its projects only. It never deletes a task.' },
  { label: 'Docs', read: 'docs:read', write: 'docs:write', hint: "Global teamspaces and its projects' teamspaces. Never private docs." },
  { label: 'Drive', read: 'drive:read', write: 'drive:write', hint: "The workspace's Drive; chat files of its channels only. It never moves items to the trash." },
  { label: 'Mail', read: 'mail:read', write: 'mail:send', hint: 'The mail of the person who writes to it, only in their DM with the agent. Write: drafts and sending, each after their approval card (or their Always allow).' },
]

/** The powers that are one tick each: they act for the person who wrote the message, with approval cards. */
export const POWER_ROWS: { label: string; scope: ExternalAgentScope; hint: string }[] = [
  { label: 'Browser', scope: 'browser', hint: "The Orbit browser of the person who writes to it (desktop app or cloud browser). That person allows each run and each new site. It never reads or types passwords or payment details." },
  { label: 'Routines', scope: 'routines', hint: 'People can give it routines and event triggers. When one runs, Orbit sends the agent an event (push or wait_for_messages), and it answers in the routine’s thread.' },
  { label: 'Code', scope: 'code', hint: "Code tasks in a project's code workspace (its own VM): a coding agent changes the code and Orbit opens a pull request on a new branch, after the person's approval card. It also reads the project's repository. It never pushes to the default branch or merges." },
]
/** "Last seen": its last MCP call. */
export function lastSeenLabel(millis: number | null | undefined): string {
  if (!millis) return 'Never connected'
  const minutes = Math.round((Date.now() - millis) / 60_000)
  if (minutes < 2) return 'Seen just now'
  if (minutes < 60) return `Seen ${minutes} min ago`
  return `Seen ${new Date(millis).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })}`
}

/** The permissions of an external agent's card, in one short line. */
export function scopesLabel(scopes: ExternalAgentScope[]): string {
  const areas = [
    ...SCOPE_ROWS.flatMap((row) => (scopes.includes(row.write) ? [`${row.label} write`] : scopes.includes(row.read) && row.read !== 'tasks:read' ? [`${row.label} read`] : [])),
    ...POWER_ROWS.flatMap((row) => (scopes.includes(row.scope) ? [row.label] : [])),
  ]
  return areas.length ? areas.join(', ') : 'Task reads only'
}

export const PUSH_STATE_LABELS = { ok: 'Push working', retrying: 'Push retrying', failing: 'Push failing' } as const

/** One push try in a few words: the HTTP status, or why there was none. */
export function deliveryLabel(delivery: AgentPushDelivery): string {
  if (delivery.status !== null) return delivery.status >= 200 && delivery.status < 300 ? `Delivered (${delivery.status})` : `HTTP ${delivery.status}`
  const reasons: Record<string, string> = { timeout: 'No answer in 3 s', unreachable: 'Unreachable', blocked_address: 'Blocked address', invalid_url: 'Invalid URL' }
  return reasons[delivery.error ?? ''] ?? 'Failed'
}
