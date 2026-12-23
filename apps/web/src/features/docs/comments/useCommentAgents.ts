import { useMemo } from 'react'
import { useAgentStatus, useAskAgents } from '@/features/agent/api'
import { useIsGuest } from '@/features/workspaces/permissions'
import type { MentionCandidate } from './mentionable'

/**
 * The agents the user may mention in doc comments: the Ask bar's list (the default agent and the custom agents they
 * may use; external agents are not in it). Empty for guests, without the agent, and while it loads.
 */
export function useCommentAgents(workspaceId: string): readonly MentionCandidate[] {
  const guest = useIsGuest()
  const status = useAgentStatus(!guest).data
  const agents = useAskAgents(workspaceId, !guest && status?.enabled === true, status?.enabled === true && status.chatgpt.connected).data
  return useMemo(
    () => (agents?.agents ?? []).map((agent) => ({ id: agent.user_id, name: agent.name, avatarUrl: agent.avatar_url, color: 'var(--primary)', agent: true })),
    [agents],
  )
}
