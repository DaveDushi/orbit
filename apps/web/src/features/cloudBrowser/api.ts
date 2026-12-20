import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  type CloudAction,
  type CloudPreference,
  type CloudSettings,
  answerCloudQuestion,
  clearCloudBrowserData,
  cloudControl,
  readCloudAdmin,
  readCloudBrowser,
  saveCloudAdmin,
  saveCloudPreference,
  stopCloudBrowser,
} from '@orbit/api/cloudBrowser'
import { apiClient } from '@/api/client'

export const cloudBrowserKey = ['cloud-browser'] as const
const adminKey = ['admin', 'cloud-browser'] as const

/** The person's cloud browser: whether they may use it, their choice for agents, the browser now. */
export function useCloudBrowser(enabled = true) {
  return useQuery({ queryKey: cloudBrowserKey, queryFn: () => readCloudBrowser(apiClient), enabled, staleTime: 30_000 })
}

export function useCloudPreference() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (preference: CloudPreference) => saveCloudPreference(apiClient, preference),
    onSuccess: () => client.invalidateQueries({ queryKey: cloudBrowserKey }),
  })
}

export function useStopCloudBrowser() {
  const client = useQueryClient()
  return useMutation({ mutationFn: () => stopCloudBrowser(apiClient), onSuccess: () => client.invalidateQueries({ queryKey: cloudBrowserKey }) })
}

export function useClearCloudBrowser() {
  const client = useQueryClient()
  return useMutation({ mutationFn: () => clearCloudBrowserData(apiClient), onSuccess: () => client.invalidateQueries({ queryKey: cloudBrowserKey }) })
}

export function useCloudControl() {
  return useMutation({ mutationFn: (action: CloudAction) => cloudControl(apiClient, action) })
}

export function useAnswerCloudQuestion() {
  return useMutation({ mutationFn: ({ id, answer }: { id: string; answer: string }) => answerCloudQuestion(apiClient, id, answer) })
}

export function useCloudAdmin() {
  return useQuery({ queryKey: adminKey, queryFn: () => readCloudAdmin(apiClient) })
}

export function useSaveCloudAdmin() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (settings: CloudSettings) => saveCloudAdmin(apiClient, settings),
    onSuccess: (view) => {
      client.setQueryData(adminKey, view)
      return client.invalidateQueries({ queryKey: cloudBrowserKey })
    },
  })
}
