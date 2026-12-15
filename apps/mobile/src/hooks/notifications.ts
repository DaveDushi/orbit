/** Marks inbox items read (the web's `useMarkNotificationRead`), for Activity and the Home cards. */
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Alert } from 'react-native'

import { keys } from '../data/keys'
import * as api from '../data/orbit'
import type { NotificationRecord } from '../data/orbit'
import { useOrbit } from '../orbit-context'
import { errorMessage } from '../session-context'

/** The row turns read at once in every list (Activity, Home's cards) and comes back if the server refuses. */
export function useMarkNotificationRead() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  const lists = { queryKey: keys.notifications(workspaceId) }
  return useMutation({
    mutationFn: (id: string) => api.markNotificationRead(client, workspaceId, id),
    onMutate: async (id: string) => {
      await queryClient.cancelQueries(lists)
      const before = queryClient.getQueriesData<NotificationRecord[]>(lists)
      const now = new Date().toISOString()
      queryClient.setQueriesData<NotificationRecord[]>(lists, (list) => (Array.isArray(list) ? list.map((item) => (item.id === id ? { ...item, read_at: now } : item)) : list))
      return { before }
    },
    onError: (error, _id, context) => {
      for (const [key, data] of context?.before ?? []) queryClient.setQueryData(key, data)
      Alert.alert('Could not mark as read', errorMessage(error))
    },
    onSettled: () => queryClient.invalidateQueries(lists),
  })
}
