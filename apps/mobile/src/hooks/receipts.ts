import { readReceipts, readReceiptsSetting, saveReadReceiptsSetting } from '@orbit/api/readReceipts'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import { keys } from '../data/keys'
import { useOrbit } from '../orbit-context'

/**
 * Read receipts of a DM or group DM (`enabled` false elsewhere), as on the web: read when the conversation opens; the
 * live socket's `receipts` signals keep it current (`live.ts`).
 */
export function useReceipts(conversationId: string, enabled: boolean) {
  const { client, workspaceId } = useOrbit()
  return useQuery({
    queryKey: keys.chatReceipts(workspaceId, conversationId),
    queryFn: () => readReceipts(client, workspaceId, conversationId),
    enabled,
    staleTime: 0,
  })
}

export function useReadReceiptsSetting() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.readReceipts(workspaceId), queryFn: () => readReceiptsSetting(client, workspaceId) })
}

/** Saves "Send read receipts"; open DMs read their receipts again (Seen shows only while it is on). */
export function useSaveReadReceiptsSetting() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (enabled: boolean) => saveReadReceiptsSetting(client, workspaceId, enabled),
    onSuccess: (enabled) => {
      queryClient.setQueryData(keys.readReceipts(workspaceId), enabled)
      void queryClient.invalidateQueries({ queryKey: ['chat-receipts', workspaceId] })
    },
  })
}
