/**
 * What the team agent did in a run: the `agent_activity` block that the sidecar sends with each edit of its run's
 * message (`apps/agent/src/activity.ts`, checked by the server in `chat/fork_activity.go`). The apps show the answer
 * alone, with one line under it ("6 steps · 42 s") that opens the steps. Not in the OpenAPI contract.
 */

/** One step: a tool call, or the same call `count` times in a row. */
export interface ActivityStep {
  /** The tool's name, for example `search_tasks`. */
  tool: string
  /** What it did in plain words, as the run said it: `Searching tasks for “onboarding”`. */
  label: string
  count?: number
  /** Its arguments, shortened (for debugging). */
  detail?: string
  /** Why it failed. */
  error?: string
}

export interface AgentActivity {
  type: 'agent_activity'
  status: 'working' | 'done' | 'failed'
  /** Unix milliseconds. */
  started_at: number
  ended_at?: number
  steps: ActivityStep[]
  /** Steps over the limit, left out. */
  omitted?: number
  /** The run's driver while it works: they may stop it (and owners and admins). */
  driver_id?: string
}

/** Stop shows on a working run for its driver and for owners and admins (`agents.manage`); Orbit checks it again. */
export function canStopRun(activity: AgentActivity | null, userId: string | undefined, canManage: boolean): boolean {
  if (activity?.status !== 'working') return false
  return canManage || (userId !== undefined && activity.driver_id === userId)
}

/** A task or doc comment that an agent's run still writes: it starts with the working text. */
export const isWorkingComment = (body: string) => body.trimStart().startsWith(WORKING_TEXT)

/**
 * The text the sidecar posts while a run has written nothing yet (`WORKING` in `apps/agent/src/activity.ts`). The
 * apps show the live line instead of it.
 */
export const WORKING_TEXT = '⏳ Working on it…'

/** The message's activity, if it has one. */
export function activityOf(blocks: readonly unknown[] | null | undefined): AgentActivity | null {
  const found = blocks?.find((block) => (block as { type?: unknown } | null)?.type === 'agent_activity')
  return found ? (found as AgentActivity) : null
}

/**
 * Whether a message's blocks let it move into a thread (Orbit's chat/thread_moves.go `movable`): none, or only the
 * activity of an agent's run that ended. Other cards and a working run's answer stay where they are.
 */
export function movableBlocks(blocks: readonly unknown[] | null | undefined): boolean {
  return !blocks || (blocks.length > 0 && blocks.every((block) => isActivityBlock(block) && (block as AgentActivity).status !== 'working'))
}

/** Whether a block is the activity (the apps show it under the text, not as a layout block). */
export const isActivityBlock = (block: unknown) => (block as { type?: unknown } | null)?.type === 'agent_activity'

/** The body as the apps show it: without the "Working on it" placeholder of a working run. */
export function activityBody(body: string, activity: AgentActivity | null): string {
  if (activity?.status !== 'working') return body
  const trimmed = body.trimEnd()
  return trimmed.endsWith(WORKING_TEXT) ? trimmed.slice(0, -WORKING_TEXT.length).trimEnd() : body
}

/** The kind of a step, for its icon. */
export type StepKind = 'search' | 'read' | 'write' | 'message' | 'code' | 'integration' | 'memory'

function stepKind(tool: string): StepKind {
  if (tool.startsWith('memory_')) return 'memory'
  if (tool.includes('search') || tool.startsWith('find_')) return 'search'
  if (/^(use_integration|drive_image_to_shopify)$/.test(tool)) return 'integration'
  if (/^(send_direct_message|post_in_channel|ask_teammate|send_later|send_chat_files|comment_on_task|mail_send)$/.test(tool)) return 'message'
  if (/^(sandbox_shell|media_shell|run_saved_script|codemode|save_script)$/.test(tool)) return 'code'
  if (/^(read_|get_|list_|load_|view_)/.test(tool) || /^drive_(list|info|read)$/.test(tool)) return 'read'
  return 'write'
}

/** The past form of a label's first word ("Searching" → "Searched"); other words stay. */
const PAST: Record<string, string> = {
  Adding: 'Added',
  Asking: 'Asked',
  Cancelling: 'Cancelled',
  Changing: 'Changed',
  Commenting: 'Commented',
  Copying: 'Copied',
  Creating: 'Created',
  Deleting: 'Deleted',
  Finding: 'Found',
  Following: 'Followed',
  Handing: 'Handed',
  Linking: 'Linked',
  Loading: 'Loaded',
  Looking: 'Looked',
  Making: 'Made',
  Messaging: 'Messaged',
  Moving: 'Moved',
  Pinning: 'Pinned',
  Posting: 'Posted',
  Reading: 'Read',
  Remembering: 'Remembered',
  Removing: 'Removed',
  Renaming: 'Renamed',
  Repairing: 'Repaired',
  Replacing: 'Replaced',
  Running: 'Ran',
  Saving: 'Saved',
  Scheduling: 'Scheduled',
  Searching: 'Searched',
  Sending: 'Sent',
  Setting: 'Set',
  Starting: 'Started',
  Summarizing: 'Summarized',
  Switching: 'Switched',
  Unfollowing: 'Unfollowed',
  Unlinking: 'Unlinked',
  Unpinning: 'Unpinned',
  Updating: 'Updated',
  Using: 'Used',
}

interface StepView {
  /** What it did: "Searched tasks" (a working run's last step: "Searching tasks"). */
  text: string
  /** What it did it on, from the label's closing quote: "onboarding". */
  target: string | null
  kind: StepKind
  count: number
  failed: boolean
}

/** A step as a row shows it. `done`: the step finished, so it reads in the past. */
export function stepView(step: ActivityStep, done = true): StepView {
  // A quoted name at the end is the target: `Searching tasks for “onboarding”`, `Creating page “Plan”`.
  const quoted = /\s+(?:(?:for|of|to|in|on)\s+)?“([^”]*)”$/.exec(step.label)
  const text = quoted ? step.label.slice(0, quoted.index) : step.label
  const [first, ...rest] = text.split(' ')
  const past = done ? (PAST[first] ?? first) : first
  return {
    text: [past, ...rest].join(' '),
    target: quoted ? quoted[1] : null,
    kind: stepKind(step.tool),
    count: Math.max(1, step.count ?? 1),
    failed: Boolean(step.error),
  }
}

/** "42 s", "3 min 5 s", "1 h 4 min". */
export function formatDuration(ms: number): string {
  const seconds = Math.max(0, Math.round(ms / 1000))
  if (seconds < 60) return `${seconds} s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return seconds % 60 ? `${minutes} min ${seconds % 60} s` : `${minutes} min`
  return minutes % 60 ? `${Math.floor(minutes / 60)} h ${minutes % 60} min` : `${Math.floor(minutes / 60)} h`
}

/** How many calls the run made, with the ones left out. */
const stepCount = (activity: AgentActivity) => activity.steps.reduce((sum, step) => sum + Math.max(1, step.count ?? 1), 0) + (activity.omitted ?? 0)

/** The collapsed line of a finished run: "6 steps · 1 failed · 42 s". */
export function activitySummary(activity: AgentActivity): string {
  const count = stepCount(activity)
  const failed = activity.steps.filter((step) => step.error).length
  const parts = [count === 1 ? '1 step' : `${count} steps`]
  if (failed) parts.push(`${failed} failed`)
  if (activity.ended_at !== undefined) parts.push(formatDuration(activity.ended_at - activity.started_at))
  return parts.join(' · ')
}

/** The live line of a working run: "Working · reading a Drive file…". */
export function liveLine(activity: AgentActivity): string {
  const last = activity.steps.at(-1)
  if (!last) return 'Working…'
  const { text } = stepView(last, false)
  return `Working · ${text.charAt(0).toLowerCase()}${text.slice(1)}…`
}
