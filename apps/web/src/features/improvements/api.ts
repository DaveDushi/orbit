import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  approveImprovement,
  declineImprovement,
  listImprovements,
  listMyImprovements,
  readImprovementSenderSettings,
  readImprovementSettings,
  saveImprovementSettings,
  sendImprovement,
  withdrawImprovement,
  type ImprovementContext,
  type NewImprovement,
} from '@orbit/api/improvements'
import { apiClient } from '@/api/client'
import { queryKeys } from '@/api/queryKeys'
import { useIsInstallationAdmin } from '@/features/workspaces/permissions'

export const improvementsKey = ['admin', 'improvements'] as const
export const improvementSettingsKey = [...improvementsKey, 'settings'] as const
/** Whether the signed-in person may send, for everyone. */
export const improvementSenderKey = ['improvements', 'sender-settings'] as const
export const myImprovementsKey = ['improvements', 'mine'] as const

/** The "Suggest a change" switch. Only installation admins ask: members get 403. */
export function useImprovementSettings() {
  const admin = useIsInstallationAdmin()
  return useQuery({
    queryKey: improvementSettingsKey,
    queryFn: () => readImprovementSettings(apiClient),
    enabled: admin,
    staleTime: 60_000,
    // the count of suggestions that wait for approval stays fresh while the app is open
    refetchInterval: 60_000,
  })
}

/** How many members' suggestions wait for this installation admin's approval (0 for everyone else). */
export function usePendingSuggestions(): number {
  const settings = useImprovementSettings().data
  return settings?.enabled ? settings.pending_count : 0
}

/** Whether this person sees "Feedback & fixes": an installation admin, with the switch on. */
export function useImprovementsEnabled(): boolean {
  const admin = useIsInstallationAdmin()
  const enabled = useImprovementSettings().data?.enabled ?? false
  return admin && enabled
}

export function useImprovementSenderSettings() {
  return useQuery({ queryKey: improvementSenderKey, queryFn: () => readImprovementSenderSettings(apiClient), staleTime: 60_000 })
}

/** Whether this person sees "Suggest a change" and "My suggestions": the switch is on, and they are an installation
 *  admin or a member of a workspace. */
export function useCanSuggest(): boolean {
  return useImprovementSenderSettings().data?.enabled ?? false
}

export function useSaveImprovementSettings() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (enabled: boolean) => saveImprovementSettings(apiClient, enabled),
    onSuccess: (settings) => queryClient.setQueryData(improvementSettingsKey, settings),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: improvementSenderKey })
      void queryClient.invalidateQueries({ queryKey: queryKeys.adminAudit })
    },
  })
}

export function useImprovements() {
  return useQuery({ queryKey: [...improvementsKey, 'list'], queryFn: () => listImprovements(apiClient) })
}

export function useMyImprovements() {
  return useQuery({ queryKey: myImprovementsKey, queryFn: () => listMyImprovements(apiClient) })
}

/** What the app knows about where the request comes from. */
export function currentContext(revision: string): ImprovementContext {
  return {
    path: window.location.pathname,
    viewport: `${Math.round(window.innerWidth)}x${Math.round(window.innerHeight)}`,
    revision,
  }
}

/** After a change, both lists read again. */
function useRefreshLists() {
  const queryClient = useQueryClient()
  return () => {
    void queryClient.invalidateQueries({ queryKey: [...improvementsKey, 'list'] })
    void queryClient.invalidateQueries({ queryKey: myImprovementsKey })
    void queryClient.invalidateQueries({ queryKey: improvementSettingsKey })
  }
}

export function useSendImprovement() {
  const refresh = useRefreshLists()
  return useMutation({ mutationFn: (request: NewImprovement) => sendImprovement(apiClient, request), onSettled: refresh })
}

export function useWithdrawImprovement() {
  const refresh = useRefreshLists()
  return useMutation({ mutationFn: (id: string) => withdrawImprovement(apiClient, id), onSettled: refresh })
}

export function useApproveImprovement() {
  const refresh = useRefreshLists()
  return useMutation({ mutationFn: (id: string) => approveImprovement(apiClient, id), onSettled: refresh })
}

export function useDeclineImprovement() {
  const refresh = useRefreshLists()
  return useMutation({ mutationFn: ({ id, note }: { id: string; note: string }) => declineImprovement(apiClient, id, note), onSettled: refresh })
}
