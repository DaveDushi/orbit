import { type QueryClient, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiClient } from '@/api/client'
import {
  declineChatHuddle,
  heartbeatChatHuddle,
  inviteToChatHuddle,
  joinChatHuddleById,
  huddleSettings,
  joinChatHuddle,
  leaveChatHuddle,
  listChatHuddles,
  publishChatHuddleTracks,
  removeHuddleSettings,
  renegotiateChatHuddle,
  saveHuddleSettings,
  setChatHuddleState,
  subscribeChatHuddleTracks,
  unpublishChatHuddleTracks,
  unsubscribeChatHuddleTracks,
} from '@orbit/api/generated/sdk.gen'
import type { Huddle, HuddleSettingsBody } from '@orbit/api/generated/types.gen'
import type { HuddleApi } from '@orbit/api/huddle'
import { ApiProblem } from '@orbit/api/problem'

/**
 * Huddles (`.ai/huddles.md`): the live huddles of the workspace, kept current by the live socket's `huddle` topic.
 * Outside the `['chat', id]` prefix: a huddle is never kept on the device.
 */
export const huddlesKey = (workspaceId: string) => ['chat-huddles', workspaceId] as const
const settingsKey = ['admin', 'huddles'] as const

function required<T>(data: T | undefined): T {
  if (data === undefined) throw new Error('Orbit sent no answer')
  return data
}

/** The live huddles of the conversations the user can read, and whether huddles are set up. */
export function useHuddles(workspaceId: string, enabled = true) {
  return useQuery({
    queryKey: huddlesKey(workspaceId),
    queryFn: async () => required((await listChatHuddles({ client: apiClient, path: { workspace_id: workspaceId }, throwOnError: true })).data),
    enabled,
    staleTime: Infinity,
  })
}

/** The live huddle of one conversation, if any. */
export function useConversationHuddle(workspaceId: string, conversationId: string): Huddle | undefined {
  return useHuddles(workspaceId).data?.items.find((huddle) => huddle.conversation_id === conversationId)
}

/** The socket missed events: read the list again. */
export function resyncHuddles(queryClient: QueryClient, workspaceId: string) {
  void queryClient.invalidateQueries({ queryKey: huddlesKey(workspaceId) })
}

/** The huddle routes of a workspace, for the call engine. */
export function huddleApi(workspaceId: string): HuddleApi {
  const at = (huddleId: string) => ({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, throwOnError: true as const })
  return {
    join: async (conversationId, huddleId) =>
      required(
        huddleId
          ? (await joinChatHuddleById(at(huddleId))).data
          : (await joinChatHuddle({ client: apiClient, path: { workspace_id: workspaceId, conversation_id: conversationId }, throwOnError: true })).data,
      ),
    publish: async (huddleId, body) => required((await publishChatHuddleTracks({ ...at(huddleId), body })).data),
    unpublish: async (huddleId, body) => void (await unpublishChatHuddleTracks({ ...at(huddleId), body })),
    subscribe: async (huddleId, body) => required((await subscribeChatHuddleTracks({ ...at(huddleId), body })).data),
    renegotiate: async (huddleId, body) => void (await renegotiateChatHuddle({ ...at(huddleId), body })),
    unsubscribe: async (huddleId, body) => void (await unsubscribeChatHuddleTracks({ ...at(huddleId), body })),
    setState: async (huddleId, body) => void (await setChatHuddleState({ ...at(huddleId), body })),
    heartbeat: async (huddleId, body) => required((await heartbeatChatHuddle({ ...at(huddleId), body })).data).huddle,
    leave: async (huddleId, body) => void (await leaveChatHuddle({ ...at(huddleId), body })),
    gone: (error) => error instanceof ApiProblem && error.status === 404,
    message: (error) => (error instanceof ApiProblem ? error.detail : 'Orbit could not be reached. Check your connection.'),
  }
}

/** Admin → Huddles: the Cloudflare Realtime app and the month's estimate. */
export function useHuddleSettings() {
  return useQuery({
    queryKey: settingsKey,
    queryFn: async () => required((await huddleSettings({ client: apiClient, throwOnError: true })).data),
  })
}

export function useSaveHuddleSettings() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (body: HuddleSettingsBody) => required((await saveHuddleSettings({ client: apiClient, throwOnError: true, body })).data),
    onSuccess: (view) => {
      queryClient.setQueryData(settingsKey, view)
      void queryClient.invalidateQueries({ queryKey: ['chat-huddles'] })
    },
  })
}

export function useRemoveHuddleSettings() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async () => {
      await removeHuddleSettings({ client: apiClient, throwOnError: true })
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: settingsKey })
      void queryClient.invalidateQueries({ queryKey: ['chat-huddles'] })
    },
  })
}

/** Declines the invitation to a huddle: the ring ends on every device of the person. */
export async function declineHuddle(workspaceId: string, huddleId: string): Promise<void> {
  await declineChatHuddle({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, throwOnError: true })
}

/** Add people: asks workspace members into the huddle the person is in. Each gets a ring. */
export async function inviteToHuddle(workspaceId: string, huddleId: string, participantId: string, userIds: string[]): Promise<void> {
  await inviteToChatHuddle({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId, user_ids: userIds }, throwOnError: true })
}
