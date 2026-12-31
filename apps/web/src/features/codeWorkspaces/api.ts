import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  type CodeSettings,
  readCodeAdmin,
  readProjectCodeWorkspace,
  saveCodeAdmin,
  saveProjectCodeWorkspace,
  testCodeAdmin,
} from '@orbit/api/codeWorkspaces'
import { apiClient } from '@/api/client'

const adminKey = ['admin', 'code-workspaces'] as const
const projectKey = (workspaceId: string, projectId: string) => ['workspace', workspaceId, 'projects', projectId, 'code-workspace'] as const

/** A project's code workspace; it refreshes while a VM or a task changes. */
export function useProjectCodeWorkspace(workspaceId: string, projectId: string) {
  return useQuery({
    queryKey: projectKey(workspaceId, projectId),
    queryFn: () => readProjectCodeWorkspace(apiClient, workspaceId, projectId),
    refetchInterval: (query) => {
      const data = query.state.data
      const busy = data?.vm_status === 'creating' || data?.vm_status === 'deleting' ||
        (data?.last_task && !['done', 'failed', 'cancelled'].includes(data.last_task.status))
      return busy ? 10_000 : false
    },
  })
}

export function useSaveProjectCodeWorkspace(workspaceId: string, projectId: string) {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (change: { enabled: boolean; setup_script?: string }) => saveProjectCodeWorkspace(apiClient, workspaceId, projectId, change),
    onSuccess: (view) => client.setQueryData(projectKey(workspaceId, projectId), view),
  })
}

export function useCodeAdmin() {
  return useQuery({ queryKey: adminKey, queryFn: () => readCodeAdmin(apiClient) })
}

export function useSaveCodeAdmin() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (settings: CodeSettings & { api_key?: string }) => saveCodeAdmin(apiClient, settings),
    onSuccess: (view) => client.setQueryData(adminKey, view),
  })
}

export function useTestCodeAdmin() {
  return useMutation({ mutationFn: () => testCodeAdmin(apiClient) })
}
