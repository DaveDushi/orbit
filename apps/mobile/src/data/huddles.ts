/**
 * Huddles (`.ai/huddles.md`): the calls to the huddle routes and the list of live huddles. The call engine and the
 * store are shared with the web (`@orbit/api/huddle`, `@orbit/api/huddleStore`). No React.
 */
import {
  declineChatHuddle,
  heartbeatChatHuddle,
  inviteToChatHuddle,
  joinChatHuddleById,
  joinChatHuddle,
  leaveChatHuddle,
  listChatHuddles,
  publishChatHuddleTracks,
  renegotiateChatHuddle,
  setChatHuddleState,
  subscribeChatHuddleTracks,
  unpublishChatHuddleTracks,
  unsubscribeChatHuddleTracks,
} from '@orbit/api/generated/sdk.gen'
import type { Huddle, HuddleList } from '@orbit/api/generated/types.gen'
import type { HuddleApi } from '@orbit/api/huddle'
import { ApiProblem } from '@orbit/api/problem'

import type { OrbitClient } from './orbit'

export type { Huddle, HuddleList }

export const huddlesKey = (workspaceId: string) => ['chat-huddles', workspaceId] as const

export async function listHuddles(client: OrbitClient, workspaceId: string): Promise<HuddleList> {
  return (await listChatHuddles({ client, path: { workspace_id: workspaceId }, throwOnError: true })).data
}

/** The huddle routes of a workspace, for the call engine. */
export function huddleApi(client: OrbitClient, workspaceId: string): HuddleApi {
  const at = (huddleId: string) => ({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, throwOnError: true as const })
  return {
    join: async (conversationId, huddleId) =>
      huddleId
        ? (await joinChatHuddleById(at(huddleId))).data
        : (await joinChatHuddle({ client, path: { workspace_id: workspaceId, conversation_id: conversationId }, throwOnError: true })).data,
    publish: async (huddleId, body) => (await publishChatHuddleTracks({ ...at(huddleId), body })).data,
    unpublish: async (huddleId, body) => void (await unpublishChatHuddleTracks({ ...at(huddleId), body })),
    subscribe: async (huddleId, body) => (await subscribeChatHuddleTracks({ ...at(huddleId), body })).data,
    renegotiate: async (huddleId, body) => void (await renegotiateChatHuddle({ ...at(huddleId), body })),
    unsubscribe: async (huddleId, body) => void (await unsubscribeChatHuddleTracks({ ...at(huddleId), body })),
    setState: async (huddleId, body) => void (await setChatHuddleState({ ...at(huddleId), body })),
    heartbeat: async (huddleId, body) => (await heartbeatChatHuddle({ ...at(huddleId), body })).data.huddle,
    leave: async (huddleId, body) => void (await leaveChatHuddle({ ...at(huddleId), body })),
    gone: (error) => error instanceof ApiProblem && error.status === 404,
    message: (error) => (error instanceof ApiProblem ? error.detail : 'Orbit could not be reached. Check your connection.'),
  }
}

/** What the bar says under the conversation's name. */
export function huddleStatusText(status: 'joining' | 'connected' | 'reconnecting' | 'ended', people: number, listening: boolean): string {
  if (status === 'joining') return 'Connecting…'
  if (status === 'reconnecting') return 'Reconnecting…'
  if (listening) return 'Listening only'
  return people === 1 ? 'Only you' : `${people} people`
}

/** Declines the invitation to a huddle: the ring ends on every device of the person. */
export async function declineHuddle(client: OrbitClient, workspaceId: string, huddleId: string): Promise<void> {
  await declineChatHuddle({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, throwOnError: true })
}

/** Add people: asks workspace members into the huddle the person is in. Each gets a ring. */
export async function inviteToHuddle(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string, userIds: string[]): Promise<void> {
  await inviteToChatHuddle({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId, user_ids: userIds }, throwOnError: true })
}

/** Who "Add people" offers: active people of the workspace who are no agents and not in the huddle. */
export function huddleAddable<T extends { user_id: string; email: string; suspended_at?: string | null; agent_unavailable?: boolean }>(members: readonly T[], inHuddle: readonly string[]): T[] {
  return members.filter((member) => !member.suspended_at && !/\.invalid$/i.test(member.email.trim()) && !inHuddle.includes(member.user_id))
}
