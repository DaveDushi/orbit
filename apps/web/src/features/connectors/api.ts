import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  addCatalogEntry,
  deleteOAuthApp,
  disconnect,
  readOAuthApps,
  saveOAuthApp,
  readConnectorCatalog,
  readConnectors,
  setConnectorAgents,
  startConnect,
  type ConnectMode,
} from '@orbit/api/connectors'
import { apiClient } from '@/api/client'

/** Connectors share the admins' agent-integrations data: a change in one refreshes both. */
const key = (workspaceId: string) => ['connectors', workspaceId] as const
const catalogKey = ['connectors-catalog'] as const

export function useConnectors(workspaceId: string, enabled = true) {
  return useQuery({ queryKey: key(workspaceId), queryFn: () => readConnectors(apiClient, workspaceId), enabled: enabled && Boolean(workspaceId) })
}

/** The catalog is fixed per server version. */
export function useConnectorCatalog(workspaceId: string, enabled = true) {
  return useQuery({ queryKey: catalogKey, queryFn: () => readConnectorCatalog(apiClient, workspaceId), enabled: enabled && Boolean(workspaceId), staleTime: Infinity })
}

function useRefresh(workspaceId: string) {
  const queryClient = useQueryClient()
  return () => {
    void queryClient.invalidateQueries({ queryKey: key(workspaceId) })
    void queryClient.invalidateQueries({ queryKey: ['agent-integrations', workspaceId] })
  }
}

export function useAddCatalogEntry(workspaceId: string) {
  const refresh = useRefresh(workspaceId)
  return useMutation({
    mutationFn: ({ catalogId, connectMode }: { catalogId: string; connectMode?: ConnectMode }) => addCatalogEntry(apiClient, workspaceId, catalogId, connectMode),
    onSettled: refresh,
  })
}

export function useStartConnect(workspaceId: string) {
  return useMutation({ mutationFn: ({ id, scope }: { id: string; scope: 'personal' | 'team' }) => startConnect(apiClient, workspaceId, id, scope) })
}

export function useDisconnect(workspaceId: string) {
  const refresh = useRefresh(workspaceId)
  return useMutation({ mutationFn: ({ id, scope }: { id: string; scope: 'personal' | 'team' }) => disconnect(apiClient, workspaceId, id, scope), onSettled: refresh })
}

export function useSetConnectorAgents(workspaceId: string) {
  const refresh = useRefresh(workspaceId)
  return useMutation({ mutationFn: ({ id, agentIds }: { id: string; agentIds: string[] }) => setConnectorAgents(apiClient, workspaceId, id, agentIds), onSettled: refresh })
}

const appsKey = (workspaceId: string) => ['connectors-oauth-apps', workspaceId] as const

/** The OAuth apps the workspace registered by hand (Google). */
export function useOAuthApps(workspaceId: string, enabled = true) {
  return useQuery({ queryKey: appsKey(workspaceId), queryFn: () => readOAuthApps(apiClient, workspaceId), enabled: enabled && Boolean(workspaceId) })
}

export function useSaveOAuthApp(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ appId, clientId, clientSecret }: { appId: string; clientId: string; clientSecret: string }) => saveOAuthApp(apiClient, workspaceId, appId, clientId, clientSecret),
    onSettled: () => queryClient.invalidateQueries({ queryKey: appsKey(workspaceId) }),
  })
}

export function useDeleteOAuthApp(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (appId: string) => deleteOAuthApp(apiClient, workspaceId, appId),
    onSettled: () => queryClient.invalidateQueries({ queryKey: appsKey(workspaceId) }),
  })
}
