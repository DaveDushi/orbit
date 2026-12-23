// Kept free of BlockNote imports: DocEditor (main chunk) uses it, the editor chunk loads lazily.
export interface MentionCandidate {
  id: string
  name: string
  /** Secondary text in the picker (e.g. the email handle). */
  handle?: string
  /** Avatar color (workspace members carry one). */
  color?: string
  avatarUrl?: string | null
  /** An agent: mentioning it in a comment asks it (an agent run for the commenter, in the thread). */
  agent?: boolean
  /** Not offered in pickers (suspended, or an agent the current user may not use). */
  suspended?: boolean
  unavailable?: boolean
}

/**
 * Who a comment on this page may mention: every other person for a teamspace page, nobody for a private page (only
 * its owner can see it, and mentioning yourself notifies no one), and on every page the agents the user may use (the
 * Ask bar's list: `agents`), marked as agents. The server applies the same rules.
 */
export function mentionableMembers<T extends MentionCandidate>(
  members: readonly T[],
  page: { teamspace_id: string | null },
  selfId: string | null,
  agents: readonly MentionCandidate[] = [],
): MentionCandidate[] {
  const people = page.teamspace_id === null ? [] : members.filter((member) => member.id !== selfId && !member.agent && !member.suspended && !member.unavailable)
  return [...people, ...agents.map((agent) => ({ ...agent, agent: true }))]
}
