/**
 * Huddles (`.ai/huddles.md`): the calls to the huddle routes and the list of live huddles. The call engine and the
 * store are shared with the web (`@orbit/api/huddle`, `@orbit/api/huddleStore`). No React.
 */
import { type ReconnectView, reconnectText } from '@orbit/api/huddleReconnect'
import {
  addChatHuddleNotesAudio,
  addChatHuddleNotesSegments,
  getChatHuddleNotes,
  getChatHuddleNotesDraft,
  saveChatHuddleNotesDraft,
  startChatHuddleNotes,
  stopChatHuddleNotes,
  declineChatHuddle,
  ringChatHuddle,
  heartbeatChatHuddle,
  inviteToChatHuddle,
  joinChatHuddleById,
  joinChatHuddle,
  leaveChatHuddle,
  listChatHuddles,
  publishChatHuddleTracks,
  renegotiateChatHuddle,
  restartChatHuddle,
  setChatHuddleState,
  subscribeChatHuddleTracks,
  unpublishChatHuddleTracks,
  unsubscribeChatHuddleTracks,
  setChatHuddleVoiceQuiet,
  startChatHuddleVoice,
  stopChatHuddleVoice,
} from '@orbit/api/generated/sdk.gen'
import type { Huddle, HuddleList, HuddleNotes, HuddleNotesDraft } from '@orbit/api/generated/types.gen'
import type { HuddleApi } from '@orbit/api/huddle'
import { ApiProblem } from '@orbit/api/problem'

import type { OrbitClient } from './orbit'

export type { Huddle, HuddleList, HuddleNotes }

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
    restart: async (huddleId, body) => (await restartChatHuddle({ ...at(huddleId), body })).data,
    unsubscribe: async (huddleId, body) => void (await unsubscribeChatHuddleTracks({ ...at(huddleId), body })),
    setState: async (huddleId, body) => void (await setChatHuddleState({ ...at(huddleId), body })),
    heartbeat: async (huddleId, body) => (await heartbeatChatHuddle({ ...at(huddleId), body })).data.huddle,
    leave: async (huddleId, body) => void (await leaveChatHuddle({ ...at(huddleId), body })),
    gone: (error) => error instanceof ApiProblem && error.status === 404,
    message: (error) => (error instanceof ApiProblem ? error.detail : 'Orbit could not be reached. Check your connection.'),
  }
}

/** What the bar says under the conversation's name. */
export function huddleStatusText(status: 'joining' | 'connected' | 'reconnecting' | 'ended', people: number, listening: boolean, reconnect: ReconnectView | null, name: (userId: string) => string): string {
  if (status === 'joining') return 'Connecting…'
  if (status === 'reconnecting') return 'Reconnecting…'
  if (reconnect) return reconnectText(reconnect, name)
  if (listening) return 'Listening only'
  return people === 1 ? 'Only you' : `${people} people`
}

/**
 * Declines the invitation to a huddle: the ring ends on every device of the person. `voipToken` is this iPhone's
 * PushKit token when the system's call screen declined: the end of the call goes to the person's other phones only.
 */
export async function declineHuddle(client: OrbitClient, workspaceId: string, huddleId: string, voipToken?: string): Promise<void> {
  await declineChatHuddle({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: voipToken ? { voip_token: voipToken } : undefined, throwOnError: true })
}

/** A ring shows on this phone: the person who calls sees "Ringing" instead of "Calling…". */
export async function ringingHuddle(client: OrbitClient, workspaceId: string, huddleId: string): Promise<void> {
  await ringChatHuddle({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, throwOnError: true })
}

/** Add people: asks workspace members into the huddle the person is in. Each gets a ring. */
export async function inviteToHuddle(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string, userIds: string[]): Promise<void> {
  await inviteToChatHuddle({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId, user_ids: userIds }, throwOnError: true })
}

/** Who "Add people" offers: active people of the workspace who are no agents and not in the huddle. */
export function huddleAddable<T extends { user_id: string; email: string; suspended_at?: string | null; agent_unavailable?: boolean }>(members: readonly T[], inHuddle: readonly string[]): T[] {
  return members.filter((member) => !member.suspended_at && !/\.invalid$/i.test(member.email.trim()) && !inHuddle.includes(member.user_id))
}

/** Huddle notes (`.ai/huddle-notes.md`): on and off in the huddle, by anyone in it. */
export async function startHuddleNotes(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string): Promise<void> {
  await startChatHuddleNotes({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId }, throwOnError: true })
}

export async function stopHuddleNotes(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string): Promise<void> {
  await stopChatHuddleNotes({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId }, throwOnError: true })
}

/** Marks the person as present in the notes (they may read them later). */
export async function markNotesPresent(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string): Promise<void> {
  await addChatHuddleNotesSegments({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId, segments: [] }, throwOnError: true })
}

/** One audio piece of the person's own microphone (M4A bytes); the answer's status (0: no answer). */
export async function sendNotesAudio(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string, piece: { audio: Uint8Array; type: string; startedAt: number; endedAt: number }): Promise<number> {
  try {
    const { response } = await addChatHuddleNotesAudio({
      client,
      path: { workspace_id: workspaceId, huddle_id: huddleId },
      query: { participant_id: participantId, started_at: Math.round(piece.startedAt), ended_at: Math.round(piece.endedAt) },
      body: piece.audio as unknown as Blob,
      headers: { 'Content-Type': piece.type },
    })
    return response?.status ?? 0
  } catch {
    return 0
  }
}

export async function getHuddleNotes(client: OrbitClient, workspaceId: string, notesId: string): Promise<HuddleNotes> {
  return (await getChatHuddleNotes({ client, path: { workspace_id: workspaceId, notes_id: notesId }, throwOnError: true })).data
}

export async function getNotesDraft(client: OrbitClient, workspaceId: string, notesId: string): Promise<HuddleNotesDraft> {
  return (await getChatHuddleNotesDraft({ client, path: { workspace_id: workspaceId, notes_id: notesId }, throwOnError: true })).data
}

export async function saveNotesDraft(client: OrbitClient, workspaceId: string, notesId: string, body: string): Promise<void> {
  await saveChatHuddleNotesDraft({ client, path: { workspace_id: workspaceId, notes_id: notesId }, body: { body }, throwOnError: true })
}

/** The agent that listens in a huddle (`.ai/huddle-voice.md`): on, off and quiet, by anyone in the huddle. */
export async function startHuddleVoice(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string): Promise<void> {
  await startChatHuddleVoice({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId }, throwOnError: true })
}

export async function stopHuddleVoice(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string): Promise<void> {
  await stopChatHuddleVoice({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId }, throwOnError: true })
}

export async function setHuddleVoiceQuiet(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string, quiet: boolean): Promise<void> {
  await setChatHuddleVoiceQuiet({ client, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId, quiet }, throwOnError: true })
}
