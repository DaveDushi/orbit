import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import {
  connectAgentIntegration,
  createAgentIntegration,
  deleteAgentIntegration,
  disconnectAgentIntegration,
  readAgentIntegrations,
  testAgentIntegration,
  updateAgentIntegration,
  type AgentIntegrationInput,
} from '@orbit/api/agentIntegrations'
import { apiClient } from '@/api/client'

const key = (workspaceId: string) => ['agent-integrations', workspaceId] as const

/** Settings → Connectors shows the same integrations: a change refreshes both. */
function refresh(queryClient: QueryClient, workspaceId: string) {
  void queryClient.invalidateQueries({ queryKey: key(workspaceId) })
  void queryClient.invalidateQueries({ queryKey: ['connectors', workspaceId] })
}

export function useAgentIntegrations(workspaceId: string, enabled: boolean) {
  return useQuery({ queryKey: key(workspaceId), queryFn: () => readAgentIntegrations(apiClient, workspaceId), enabled })
}

export function useCreateAgentIntegration(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: AgentIntegrationInput) => createAgentIntegration(apiClient, workspaceId, input),
    onSettled: () => refresh(queryClient, workspaceId),
  })
}

export function useUpdateAgentIntegration(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: AgentIntegrationInput }) => updateAgentIntegration(apiClient, workspaceId, id, input),
    onSettled: () => refresh(queryClient, workspaceId),
  })
}

export function useDeleteAgentIntegration(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => deleteAgentIntegration(apiClient, workspaceId, id),
    onSettled: () => refresh(queryClient, workspaceId),
  })
}

export function useTestAgentIntegration(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => testAgentIntegration(apiClient, workspaceId, id),
    onSettled: () => refresh(queryClient, workspaceId),
  })
}

/** Starts an MCP server's sign-in. The caller opens `authorize_url`. */
export function useConnectAgentIntegration(workspaceId: string) {
  return useMutation({ mutationFn: (id: string) => connectAgentIntegration(apiClient, workspaceId, id) })
}

export function useDisconnectAgentIntegration(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => disconnectAgentIntegration(apiClient, workspaceId, id),
    onSettled: () => refresh(queryClient, workspaceId),
  })
}
