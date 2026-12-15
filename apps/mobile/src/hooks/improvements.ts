/** "Suggest a change" (`@orbit/api/improvements`): the Admin switch, sending, My suggestions, and the admin's list with approval. */
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  approveImprovement,
  declineImprovement,
  type ImprovementRequest,
  listImprovements,
  listMyImprovements,
  type NewImprovement,
  readImprovementSenderSettings,
  readImprovementSettings,
  saveImprovementSettings,
  sendImprovement,
  withdrawImprovement,
} from '@orbit/api/improvements'

import { useOrbit } from '../orbit-context'

const improvementsKey = ['admin', 'improvements'] as const
const settingsKey = [...improvementsKey, 'settings'] as const
const listKey = [...improvementsKey, 'list'] as const
const senderKey = ['improvements', 'sender-settings'] as const
const mineKey = ['improvements', 'mine'] as const

/** Members get 403, so only installation admins ask. */
export function useImprovementSettings() {
  const { client, user } = useOrbit()
  // the count of suggestions that wait for approval stays fresh while the app is open
  return useQuery({ queryKey: settingsKey, queryFn: () => readImprovementSettings(client), enabled: user.installation_admin, staleTime: 60_000, refetchInterval: 60_000 })
}

/** How many members' suggestions wait for this installation admin's approval (0 for everyone else). */
export function usePendingSuggestions(): number {
  const settings = useImprovementSettings().data
  return settings?.enabled ? settings.pending_count : 0
}

/** An installation admin, with the switch on: they see Feedback & fixes. */
export function useImprovementsEnabled(): boolean {
  const admin = useOrbit().user.installation_admin
  return admin && (useImprovementSettings().data?.enabled ?? false)
}

/** Whether the signed-in person may send, for everyone. */
export function useImprovementSenderSettings() {
  const { client } = useOrbit()
  return useQuery({ queryKey: senderKey, queryFn: () => readImprovementSenderSettings(client), staleTime: 60_000 })
}

/** The switch is on, and this person is an installation admin or a member of a workspace: they see Suggest a change and My suggestions. */
export function useCanSuggest(): boolean {
  return useImprovementSenderSettings().data?.enabled ?? false
}

export function useSaveImprovementSettings() {
  const { client } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (enabled: boolean) => saveImprovementSettings(client, enabled),
    onSuccess: (settings) => queryClient.setQueryData(settingsKey, settings),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: senderKey }),
  })
}

export function useImprovements(enabled: boolean) {
  const { client } = useOrbit()
  return useQuery({ queryKey: listKey, queryFn: () => listImprovements(client), enabled })
}

export function useMyImprovements() {
  const { client } = useOrbit()
  return useQuery({ queryKey: mineKey, queryFn: () => listMyImprovements(client) })
}

/** After a change, both lists read again. */
function useRefreshLists() {
  const queryClient = useQueryClient()
  return () => {
    void queryClient.invalidateQueries({ queryKey: listKey })
    void queryClient.invalidateQueries({ queryKey: mineKey })
    void queryClient.invalidateQueries({ queryKey: settingsKey })
  }
}

export function useSendImprovement() {
  const { client } = useOrbit()
  const refresh = useRefreshLists()
  return useMutation({ mutationFn: (request: NewImprovement) => sendImprovement(client, request), onSettled: refresh })
}

/** Shows as declined at once; the server's answer replaces it, a refusal puts the request back. */
export function useWithdrawImprovement() {
  const { client } = useOrbit()
  const queryClient = useQueryClient()
  const refresh = useRefreshLists()
  return useMutation({
    mutationFn: (id: string) => withdrawImprovement(client, id),
    onMutate: async (id: string) => {
      const lists = [listKey, mineKey]
      await Promise.all(lists.map((queryKey) => queryClient.cancelQueries({ queryKey })))
      const before = lists.map((queryKey) => [queryKey, queryClient.getQueryData<ImprovementRequest[]>(queryKey)] as const)
      for (const [queryKey, items] of before) {
        if (items) queryClient.setQueryData(queryKey, items.map((item) => (item.id === id ? { ...item, status: 'declined' as const, note: 'Withdrawn' } : item)))
      }
      return { before }
    },
    onError: (_error, _id, context) => {
      for (const [queryKey, items] of context?.before ?? []) if (items) queryClient.setQueryData(queryKey, items)
    },
    onSettled: refresh,
  })
}

export function useApproveImprovement() {
  const { client } = useOrbit()
  const refresh = useRefreshLists()
  return useMutation({ mutationFn: (id: string) => approveImprovement(client, id), onSettled: refresh })
}

export function useDeclineImprovement() {
  const { client } = useOrbit()
  const refresh = useRefreshLists()
  return useMutation({ mutationFn: ({ id, note }: { id: string; note: string }) => declineImprovement(client, id, note), onSettled: refresh })
}
