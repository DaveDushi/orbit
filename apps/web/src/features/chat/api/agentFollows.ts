import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { readThreadAgentFollowers, stopThreadAgentFollows } from '@orbit/api/agent'
import { apiClient } from '@/api/client'
import { useWorkspace } from '@/features/workspaces/workspaceContext'

// The agents that follow a thread (people's replies reach them without a mention) and "Stop agent replies in this
// thread" (docs/agent.md, "Threads the agent follows").

const followersKey = (workspaceId: string, rootId: string) => ['workspace', workspaceId, 'agent-thread-follows', rootId] as const

/** `replyCount` reads the list again after each new reply (a mention or an agent's reply starts following). */
export function useThreadAgentFollowers(rootId: string, replyCount: number) {
  const workspaceId = useWorkspace().workspace.id
  return useQuery({
    queryKey: [...followersKey(workspaceId, rootId), replyCount],
    queryFn: () => readThreadAgentFollowers(apiClient, workspaceId, rootId),
  })
}

export function useStopThreadAgents(rootId: string) {
  const workspaceId = useWorkspace().workspace.id
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => stopThreadAgentFollows(apiClient, workspaceId, rootId),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: followersKey(workspaceId, rootId) }),
  })
}
