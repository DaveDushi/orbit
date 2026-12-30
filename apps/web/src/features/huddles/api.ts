import { type QueryClient, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiClient } from '@/api/client'
import {
  addChatHuddleNotesAudio,
  addChatHuddleNotesSegments,
  getChatHuddleNotes,
  getChatHuddleNotesDraft,
  getHuddleNotesSettings,
  saveChatHuddleNotesDraft,
  saveHuddleNotesSettings,
  startChatHuddleNotes,
  stopChatHuddleNotes,
  declineChatHuddle,
  ringChatHuddle,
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
  restartChatHuddle,
  saveHuddleSettings,
  setChatHuddleState,
  subscribeChatHuddleTracks,
  unpublishChatHuddleTracks,
  unsubscribeChatHuddleTracks,
  getHuddleVoiceSettings,
  getHuddleTipSettings,
  listChatHuddleVoiceTips,
  saveHuddleTipSettings,
  huddleAiSettings,
  saveHuddleAiSettings,
  saveHuddleVoiceSettings,
  setChatHuddleVoiceQuiet,
  startChatHuddleVoice,
  stopChatHuddleVoice,
} from '@orbit/api/generated/sdk.gen'
import type { Huddle, HuddleAiSettingsBody, HuddleNotesSegmentInput, HuddleNotesSettingsBody, HuddleSettingsBody, HuddleVoiceSettingsBody } from '@orbit/api/generated/types.gen'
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
    restart: async (huddleId, body) => required((await restartChatHuddle({ ...at(huddleId), body })).data),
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

/** A ring shows on this device: the person who calls sees "Ringing" instead of "Calling…". */
export async function ringingHuddle(workspaceId: string, huddleId: string): Promise<void> {
  await ringChatHuddle({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, throwOnError: true })
}

/** Add people: asks workspace members into the huddle the person is in. Each gets a ring. */
export async function inviteToHuddle(workspaceId: string, huddleId: string, participantId: string, userIds: string[]): Promise<void> {
  await inviteToChatHuddle({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId, user_ids: userIds }, throwOnError: true })
}

/** Huddle notes (`.ai/huddle-notes.md`): on and off in the huddle, by anyone in it. */
export async function startHuddleNotes(workspaceId: string, huddleId: string, participantId: string): Promise<void> {
  await startChatHuddleNotes({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId }, throwOnError: true })
}

export async function stopHuddleNotes(workspaceId: string, huddleId: string, participantId: string): Promise<void> {
  await stopChatHuddleNotes({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId }, throwOnError: true })
}

/** Text of the person's own microphone (the desktop app's model); none only marks the person as present. */
export async function addHuddleNotesSegments(workspaceId: string, huddleId: string, participantId: string, segments: HuddleNotesSegmentInput[]): Promise<void> {
  await addChatHuddleNotesSegments({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId, segments }, throwOnError: true })
}

/**
 * One audio piece of the person's own microphone, transcribed by the server. The answer's status decides what the
 * queue does (0: no answer).
 */
export async function sendHuddleNotesAudio(workspaceId: string, huddleId: string, participantId: string, piece: { audio: Blob; type: string; startedAt: number; endedAt: number }): Promise<number> {
  try {
    const { response } = await addChatHuddleNotesAudio({
      client: apiClient,
      path: { workspace_id: workspaceId, huddle_id: huddleId },
      query: { participant_id: participantId, started_at: Math.round(piece.startedAt), ended_at: Math.round(piece.endedAt) },
      body: piece.audio,
      headers: { 'Content-Type': piece.type },
    })
    return response?.status ?? 0
  } catch {
    return 0
  }
}

export const huddleNotesKey = (workspaceId: string, notesId: string) => ['huddle-notes', workspaceId, notesId] as const

/** Huddle notes with their transcript; again every 10 s while the agent writes them. */
/** Huddle notes; `version` (their message's `edited_at`) loads them again after the server changed the message. */
export function useHuddleNotes(workspaceId: string, notesId: string | null, version?: number | null) {
  return useQuery({
    queryKey: version ? [...huddleNotesKey(workspaceId, notesId ?? ''), version] : huddleNotesKey(workspaceId, notesId ?? ''),
    queryFn: async () => required((await getChatHuddleNotes({ client: apiClient, path: { workspace_id: workspaceId, notes_id: notesId! }, throwOnError: true })).data),
    enabled: notesId !== null,
    refetchInterval: (query) => (query.state.data?.status === 'writing' || query.state.data?.status === 'live' ? 10_000 : false),
  })
}

/** The person's own rough notes. */
export function useHuddleNotesDraft(workspaceId: string, notesId: string) {
  return useQuery({
    queryKey: [...huddleNotesKey(workspaceId, notesId), 'draft'],
    queryFn: async () => required((await getChatHuddleNotesDraft({ client: apiClient, path: { workspace_id: workspaceId, notes_id: notesId }, throwOnError: true })).data),
    staleTime: Infinity,
  })
}

export async function saveHuddleNotesDraft(workspaceId: string, notesId: string, body: string): Promise<void> {
  await saveChatHuddleNotesDraft({ client: apiClient, path: { workspace_id: workspaceId, notes_id: notesId }, body: { body }, throwOnError: true })
}

const notesSettingsKey = (workspaceId: string) => ['huddle-notes-settings', workspaceId] as const

export function useHuddleNotesSettings(workspaceId: string) {
  return useQuery({
    queryKey: notesSettingsKey(workspaceId),
    queryFn: async () => required((await getHuddleNotesSettings({ client: apiClient, path: { workspace_id: workspaceId }, throwOnError: true })).data),
  })
}

export function useSaveHuddleNotesSettings(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (body: HuddleNotesSettingsBody) => required((await saveHuddleNotesSettings({ client: apiClient, path: { workspace_id: workspaceId }, body, throwOnError: true })).data),
    onSuccess: (view) => queryClient.setQueryData(notesSettingsKey(workspaceId), view),
  })
}

/** The agent that listens in a huddle (`.ai/huddle-voice.md`): on, off and quiet, by anyone in the huddle. */
export async function startHuddleVoice(workspaceId: string, huddleId: string, participantId: string): Promise<void> {
  await startChatHuddleVoice({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId }, throwOnError: true })
}

export async function stopHuddleVoice(workspaceId: string, huddleId: string, participantId: string): Promise<void> {
  await stopChatHuddleVoice({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId }, throwOnError: true })
}

export async function setHuddleVoiceQuiet(workspaceId: string, huddleId: string, participantId: string, quiet: boolean): Promise<void> {
  await setChatHuddleVoiceQuiet({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, body: { participant_id: participantId, quiet }, throwOnError: true })
}

const voiceSettingsKey = (workspaceId: string) => ['huddle-voice-settings', workspaceId] as const

export function useHuddleVoiceSettings(workspaceId: string) {
  return useQuery({
    queryKey: voiceSettingsKey(workspaceId),
    queryFn: async () => required((await getHuddleVoiceSettings({ client: apiClient, path: { workspace_id: workspaceId }, throwOnError: true })).data),
  })
}

export function useSaveHuddleVoiceSettings(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (body: HuddleVoiceSettingsBody) => required((await saveHuddleVoiceSettings({ client: apiClient, path: { workspace_id: workspaceId }, body, throwOnError: true })).data),
    onSuccess: (view) => queryClient.setQueryData(voiceSettingsKey(workspaceId), view),
  })
}

const aiSettingsKey = ['admin-huddle-ai'] as const

/** Admin → Huddles: the installation's Workers AI account (the token is write-only). */
export function useHuddleAiSettings() {
  return useQuery({
    queryKey: aiSettingsKey,
    queryFn: async () => required((await huddleAiSettings({ client: apiClient, throwOnError: true })).data),
  })
}

export function useSaveHuddleAiSettings() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (body: HuddleAiSettingsBody) => required((await saveHuddleAiSettings({ client: apiClient, throwOnError: true, body })).data),
    onSuccess: (view) => queryClient.setQueryData(aiSettingsKey, view),
  })
}

const tipSettingsKey = (workspaceId: string) => ['huddle-tip-settings', workspaceId] as const

/** The person's own private tips switch (`.ai/huddle-voice.md`, "Donna tips"). */
export function useHuddleTipSettings(workspaceId: string) {
  return useQuery({
    queryKey: tipSettingsKey(workspaceId),
    queryFn: async () => required((await getHuddleTipSettings({ client: apiClient, path: { workspace_id: workspaceId }, throwOnError: true })).data),
  })
}

export function useSaveHuddleTipSettings(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (enabled: boolean) => required((await saveHuddleTipSettings({ client: apiClient, path: { workspace_id: workspaceId }, body: { enabled }, throwOnError: true })).data),
    onSuccess: (view) => queryClient.setQueryData(tipSettingsKey(workspaceId), view),
  })
}

/** The person's own tips of a huddle (only theirs: the server knows no other person's). */
export async function listHuddleTips(workspaceId: string, huddleId: string) {
  return required((await listChatHuddleVoiceTips({ client: apiClient, path: { workspace_id: workspaceId, huddle_id: huddleId }, throwOnError: true })).data).items
}
