/**
 * The chat calls the screens make beyond reading the lists (`orbit.ts` has those). A write returns what it made and the
 * live events it caused: the screen applies the events to the cache, as the live socket would, so the change shows at
 * once and in the same way. No React, so a Bun script drives the same functions.
 */
import {
  addChatMembers,
  getChatLinkPreview,
  createChatWebhook,
  deleteChatWebhook,
  getChatWebhookSigningSecret,
  listChatWebhookDeliveries,
  listChatWebhooks,
  rotateChatWebhook,
  rotateChatWebhookSigningSecret,
  setChatWebhookInteractivity,
  setChatWebhookRead,
  updateChatWebhook,
  addChatReaction,
  archiveChatChannel,
  chatDmDeletion,
  deleteChatDm,
  clickChatAction,
  blockChatUser,
  createChatCategory,
  createChatChannel,
  deleteChatCategory,
  deleteChatMessage,
  deleteReportedChatMessage,
  editChatMessage,
  followChatThread,
  forwardChatMessage,
  getChatThread,
  joinChatChannel,
  leaveChatChannel,
  listChatBlocks,
  listChatEmoji,
  listChatFiles,
  listChatMessages,
  listChatPins,
  listChatReports,
  listChatSearch,
  listChatThreads,
  listFollowedChatThreads,
  listSentChatActions,
  listUnreadChatThreads,
  markChatMessageUnread,
  openChatDm,
  pinChatMessage,
  readAllChat,
  readChatConversation,
  readChatThread,
  removeChatMember,
  removeChatReaction,
  renameChatCategory,
  reportChatMessage,
  sendChatMessage,
  unblockChatUser,
  updateChatChannel,
  updateChatState,
  uploadChatFile,
} from '@orbit/api/generated/sdk.gen'
import type { ChatWebhookWithUrl, DeliveryRecord, LinkPreview, WebhookRecord } from '@orbit/api/generated/types.gen'
import type { CardValues, SentAction } from './agent-card'
import type { PageContext } from './ask-donna'
import type {
  BlockedUserRecord,
  ChatChannelUpdateBody,
  ChatEvent,
  ChatFileRecord,
  ChatReportReason,
  ChatReportRecord,
  ChatStateBody,
  CustomEmojiRecord,
  FollowedThreadRecord,
  MessagePage,
  SearchPage,
  ThreadPage,
  ThreadStateRecord,
} from '@orbit/api/generated/types.gen'

import type { CategoryRecord, ConversationRecord, ConversationStateRecord, MessageRecord, OrbitClient } from './orbit'

export type { BlockedUserRecord, ChatEvent, ChatFileRecord, ChatReportReason, ChatReportRecord, CustomEmojiRecord, FollowedThreadRecord, SearchPage, ThreadPage, ThreadStateRecord }

/** What a write made, and the live events it caused. */
export interface ChatWrite<T> {
  result: T
  events: ChatEvent[]
}

const at = (client: OrbitClient, workspaceId: string) => ({ client, path: { workspace_id: workspaceId }, throwOnError: true as const })
const inConversation = (client: OrbitClient, workspaceId: string, conversationId: string) => ({
  client,
  path: { workspace_id: workspaceId, conversation_id: conversationId },
  throwOnError: true as const,
})
const onMessage = (client: OrbitClient, workspaceId: string, messageId: string) => ({ client, path: { workspace_id: workspaceId, message_id: messageId }, throwOnError: true as const })
const onThread = (client: OrbitClient, workspaceId: string, rootId: string) => ({ client, path: { workspace_id: workspaceId, root_id: rootId }, throwOnError: true as const })
const write = <T>(data: { result: T; events: ChatEvent[] }): ChatWrite<T> => ({ result: data.result, events: data.events })
const eventsOnly = (data: { events: ChatEvent[] }): ChatWrite<true> => ({ result: true, events: data.events })

// ---- conversations

export interface NewChannel {
  name: string
  topic: string
  kind: 'public' | 'private'
  categoryId: string | null
  /** Private channels only: the people besides the creator. */
  memberIds: string[]
}

export async function createChannel(client: OrbitClient, workspaceId: string, input: NewChannel): Promise<ChatWrite<ConversationRecord>> {
  const body = { name: input.name, topic: input.topic, kind: input.kind, category_id: input.categoryId, member_ids: input.memberIds }
  return write((await createChatChannel({ ...at(client, workspaceId), body })).data)
}

/** Only the fields in `patch` change, so a save does not undo somebody else's change to another field. */
export async function updateChannel(client: OrbitClient, workspaceId: string, conversationId: string, patch: ChatChannelUpdateBody): Promise<ChatWrite<ConversationRecord>> {
  return write((await updateChatChannel({ ...inConversation(client, workspaceId, conversationId), body: patch })).data)
}

export async function archiveChannel(client: OrbitClient, workspaceId: string, conversationId: string): Promise<ChatWrite<ConversationRecord>> {
  return write((await archiveChatChannel(inConversation(client, workspaceId, conversationId))).data)
}

/** What `deleteDm` would remove, for the confirm. */
export async function dmDeletion(client: OrbitClient, workspaceId: string, conversationId: string): Promise<{ messages: number; files: number }> {
  return (await chatDmDeletion(inConversation(client, workspaceId, conversationId))).data
}

/** Deletes a DM whose other people are all deleted or suspended, for everyone and forever (owners and admins). */
export async function deleteDm(client: OrbitClient, workspaceId: string, conversationId: string): Promise<ChatWrite<true>> {
  return eventsOnly((await deleteChatDm(inConversation(client, workspaceId, conversationId))).data)
}

/** A public channel you are not in yet (Browse channels). */
export async function joinChannel(client: OrbitClient, workspaceId: string, conversationId: string): Promise<ChatWrite<ConversationRecord>> {
  return write((await joinChatChannel(inConversation(client, workspaceId, conversationId))).data)
}

export async function leaveChannel(client: OrbitClient, workspaceId: string, conversationId: string): Promise<ChatWrite<true>> {
  return eventsOnly((await leaveChatChannel(inConversation(client, workspaceId, conversationId))).data)
}

export async function addMembers(client: OrbitClient, workspaceId: string, conversationId: string, userIds: string[]): Promise<ChatWrite<ConversationRecord>> {
  return write((await addChatMembers({ ...inConversation(client, workspaceId, conversationId), body: { user_ids: userIds } })).data)
}

export async function removeMember(client: OrbitClient, workspaceId: string, conversationId: string, userId: string): Promise<ChatWrite<ConversationRecord>> {
  return write((await removeChatMember({ client, path: { workspace_id: workspaceId, conversation_id: conversationId, user_id: userId }, throwOnError: true })).data)
}

/** The direct message with exactly these people (the server adds the caller): the existing one or a new one. `[]` is the DM with yourself. */
export async function openDm(client: OrbitClient, workspaceId: string, userIds: string[]): Promise<ChatWrite<ConversationRecord>> {
  return write((await openChatDm({ ...at(client, workspaceId), body: { user_ids: userIds } })).data)
}

export async function setConversationState(client: OrbitClient, workspaceId: string, conversationId: string, body: ChatStateBody): Promise<ChatWrite<ConversationStateRecord>> {
  return write((await updateChatState({ ...inConversation(client, workspaceId, conversationId), body })).data)
}

export async function markRead(client: OrbitClient, workspaceId: string, conversationId: string): Promise<ChatWrite<ConversationStateRecord>> {
  return write((await readChatConversation(inConversation(client, workspaceId, conversationId))).data)
}

export async function markAllRead(client: OrbitClient, workspaceId: string): Promise<ChatWrite<{ states: ConversationStateRecord[]; threads: ThreadStateRecord[] }>> {
  return write((await readAllChat(at(client, workspaceId))).data)
}

// ---- categories

export async function createCategory(client: OrbitClient, workspaceId: string, name: string): Promise<ChatWrite<CategoryRecord>> {
  return write((await createChatCategory({ ...at(client, workspaceId), body: { name } })).data)
}

export async function renameCategory(client: OrbitClient, workspaceId: string, categoryId: string, name: string): Promise<ChatWrite<CategoryRecord>> {
  return write((await renameChatCategory({ client, path: { workspace_id: workspaceId, category_id: categoryId }, body: { name }, throwOnError: true })).data)
}

/** Its channels stay and move to "Channels". */
export async function deleteCategory(client: OrbitClient, workspaceId: string, categoryId: string): Promise<ChatWrite<true>> {
  return eventsOnly((await deleteChatCategory({ client, path: { workspace_id: workspaceId, category_id: categoryId }, throwOnError: true })).data)
}

// ---- messages

export interface OutgoingMessage {
  body: string
  nonce: string
  threadRootId?: string | null
  replyToId?: string | null
  fileIds?: string[]
  /** A thread reply that also shows in the conversation. */
  alsoInChannel?: boolean
  /** Sent from Ask Donna: the page the person is on, for the agent (never shown in chat). */
  pageContext?: PageContext | null
  /** A custom sticker of the workspace; the body may then be empty. */
  stickerId?: string | null
}

export async function send(client: OrbitClient, workspaceId: string, conversationId: string, message: OutgoingMessage): Promise<ChatWrite<MessageRecord>> {
  const body = {
    body: message.body,
    nonce: message.nonce,
    thread_root_id: message.threadRootId ?? null,
    reply_to_id: message.replyToId ?? null,
    file_ids: message.fileIds ?? [],
    also_in_channel: message.alsoInChannel ?? false,
    ...(message.stickerId ? { sticker_id: message.stickerId } : {}),
    ...(message.pageContext ? { page_context: message.pageContext } : {}),
  }
  return write((await sendChatMessage({ ...inConversation(client, workspaceId, conversationId), body })).data)
}

/** Where a page of messages starts: around one message (a search result), or before or after a loaded page. */
export type MessageCursor = { around: string } | { before: string } | { after: string }

/** Items are oldest first. */
export async function messagePage(client: OrbitClient, workspaceId: string, conversationId: string, cursor: MessageCursor): Promise<MessagePage> {
  return (await listChatMessages({ ...inConversation(client, workspaceId, conversationId), query: { ...cursor, limit: 50 } })).data
}

export async function editMessage(client: OrbitClient, workspaceId: string, messageId: string, body: string): Promise<ChatWrite<MessageRecord>> {
  return write((await editChatMessage({ ...onMessage(client, workspaceId, messageId), body: { body } })).data)
}

export async function deleteMessage(client: OrbitClient, workspaceId: string, messageId: string): Promise<ChatWrite<true>> {
  return eventsOnly((await deleteChatMessage(onMessage(client, workspaceId, messageId))).data)
}

export async function setPinned(client: OrbitClient, workspaceId: string, messageId: string, pinned: boolean): Promise<ChatWrite<MessageRecord>> {
  return write((await pinChatMessage({ ...onMessage(client, workspaceId, messageId), body: { pinned } })).data)
}

/** A copy of the message in another conversation; the same `nonce` again returns the first copy. */
export async function forward(client: OrbitClient, workspaceId: string, messageId: string, conversationId: string, nonce: string): Promise<ChatWrite<MessageRecord>> {
  return write((await forwardChatMessage({ ...onMessage(client, workspaceId, messageId), body: { conversation_id: conversationId, nonce } })).data)
}

/** Moves the read cursor to just before the message. */
export async function markUnread(client: OrbitClient, workspaceId: string, messageId: string): Promise<ChatWrite<ConversationStateRecord>> {
  return write((await markChatMessageUnread(onMessage(client, workspaceId, messageId))).data)
}

/** `emoji` is the character, or `:name:` for a custom emoji. */
export async function react(client: OrbitClient, workspaceId: string, messageId: string, emoji: string, on: boolean): Promise<ChatWrite<MessageRecord>> {
  const options = { client, path: { workspace_id: workspaceId, message_id: messageId, emoji }, throwOnError: true as const }
  return write((on ? await addChatReaction(options) : await removeChatReaction(options)).data)
}

export async function pins(client: OrbitClient, workspaceId: string, conversationId: string): Promise<MessageRecord[]> {
  return (await listChatPins(inConversation(client, workspaceId, conversationId))).data
}

/** Messages with files, newest first. */
export async function fileMessages(client: OrbitClient, workspaceId: string, conversationId: string): Promise<MessageRecord[]> {
  return (await listChatFiles(inConversation(client, workspaceId, conversationId))).data
}

/** The thread roots of one conversation. */
export async function conversationThreads(client: OrbitClient, workspaceId: string, conversationId: string): Promise<MessageRecord[]> {
  return (await listChatThreads(inConversation(client, workspaceId, conversationId))).data
}

export interface SearchQuery {
  query: string
  conversationId?: string
  authorId?: string
  hasFile?: boolean
  /** Messages that mention the reader (also `@channel` and `@here` where they are a member). */
  mentionsMe?: boolean
  /** Messages with an `http(s)://` link. */
  hasLink?: boolean
  /** Thread replies only. */
  threadsOnly?: boolean
  /** Newest first unless `oldest`. */
  sort?: 'newest' | 'oldest'
  cursor?: string
  /** Most relevant first (one page, no cursor) instead of newest first. */
  relevant?: boolean
}

/** Search waits for a query or a filter, like the web. */
export const isSearchable = (input: Omit<SearchQuery, 'cursor'>) => input.query.trim() !== '' || Boolean(input.authorId || input.hasFile || input.mentionsMe || input.hasLink || input.threadsOnly)

export async function search(client: OrbitClient, workspaceId: string, input: SearchQuery): Promise<SearchPage> {
  const query = {
    query: input.query || undefined,
    conversation_id: input.conversationId,
    author_id: input.authorId,
    has_file: input.hasFile,
    mentions_me: input.mentionsMe,
    has_link: input.hasLink,
    threads_only: input.threadsOnly,
    sort: input.sort === 'oldest' ? input.sort : undefined,
    cursor: input.cursor,
    relevant: input.relevant,
  }
  return (await listChatSearch({ ...at(client, workspaceId), query })).data
}

// ---- reports and blocks

/** Reports a message to the workspace owners and admins. Reporting the same message again changes nothing. */
export async function reportMessage(client: OrbitClient, workspaceId: string, messageId: string, reason: ChatReportReason, note: string): Promise<ChatReportRecord> {
  return (await reportChatMessage({ ...onMessage(client, workspaceId, messageId), body: { reason, note } })).data
}

/** The workspace's reports, newest first. Only for members with `chat.manage`. */
export async function reports(client: OrbitClient, workspaceId: string): Promise<ChatReportRecord[]> {
  return (await listChatReports(at(client, workspaceId))).data
}

export async function deleteReportedMessage(client: OrbitClient, workspaceId: string, reportId: string): Promise<ChatWrite<true>> {
  return eventsOnly((await deleteReportedChatMessage({ client, path: { workspace_id: workspaceId, report_id: reportId }, throwOnError: true })).data)
}

/** The people you blocked, in every workspace. */
export async function blocks(client: OrbitClient): Promise<BlockedUserRecord[]> {
  return (await listChatBlocks({ client, throwOnError: true })).data
}

export async function setBlocked(client: OrbitClient, userId: string, blocked: boolean): Promise<void> {
  const request = { client, path: { user_id: userId }, throwOnError: true as const }
  await (blocked ? blockChatUser(request) : unblockChatUser(request))
}

// ---- threads

export async function followedThreads(client: OrbitClient, workspaceId: string): Promise<FollowedThreadRecord[]> {
  return (await listFollowedChatThreads(at(client, workspaceId))).data
}

/** Threads with unread replies, followed or not, in joined conversations that are not muted. Newest reply first. */
export async function unreadThreads(client: OrbitClient, workspaceId: string): Promise<FollowedThreadRecord[]> {
  return (await listUnreadChatThreads(at(client, workspaceId))).data
}

/** Without `before`: the newest replies. Items are oldest first. */
export async function thread(client: OrbitClient, workspaceId: string, rootId: string, before?: string): Promise<ThreadPage> {
  return (await getChatThread({ ...onThread(client, workspaceId, rootId), query: { before, limit: 50 } })).data
}

export async function followThread(client: OrbitClient, workspaceId: string, rootId: string, following: boolean): Promise<ChatWrite<ThreadStateRecord>> {
  return write((await followChatThread({ ...onThread(client, workspaceId, rootId), body: { following } })).data)
}

export async function markThreadRead(client: OrbitClient, workspaceId: string, rootId: string): Promise<ChatWrite<ThreadStateRecord>> {
  return write((await readChatThread(onThread(client, workspaceId, rootId))).data)
}

// ---- files and emoji

/**
 * A file to upload: an expo-file-system `File` in the app (`src/upload-part.ts`), a `Blob` in a browser or Bun.
 * `width` and `height` let the server lay out an image before it loads.
 */
export interface Upload {
  part: Blob
  width?: number
  height?: number
  /** A voice note of this length, with its waveform (`encodeWaveform`). */
  voice?: { durationMs: number; waveform: string }
}

/** The file waits on the server for the message that names it in `fileIds`. */
export async function uploadFile(client: OrbitClient, workspaceId: string, upload: Upload): Promise<ChatFileRecord> {
  const { data } = await uploadChatFile({
    ...at(client, workspaceId),
    query: upload.voice
      ? { voice_duration_ms: Math.max(1, Math.round(upload.voice.durationMs)), ...(upload.voice.waveform ? { voice_waveform: upload.voice.waveform } : {}) }
      : upload.width && upload.height
        ? { width: upload.width, height: upload.height }
        : undefined,
    body: { file: upload.part },
    // the generated serializer turns anything but a Blob into JSON; the app's `File` only implements Blob
    bodySerializer: (body) => {
      const form = new FormData()
      form.append('file', (body as { file: Blob }).file)
      return form
    },
  })
  return data
}

/**
 * A tap on a "reply" button or a form send on a card of the team agent: it reaches the agent without a chat message;
 * the agent answers in the thread. What the button does comes from the stored card on the server.
 */
export async function sendCardAction(client: OrbitClient, workspaceId: string, messageId: string, blockId: string, elementId: string, values?: CardValues): Promise<void> {
  await clickChatAction({ ...at(client, workspaceId), path: { workspace_id: workspaceId, message_id: messageId }, body: { block_id: blockId, action_id: elementId, values } })
}

/** The reader's taps and form sends on a card of the team agent, so it shows them as sent. */
export async function sentCardActions(client: OrbitClient, workspaceId: string, messageId: string): Promise<SentAction[]> {
  const { data } = await listSentChatActions({ ...at(client, workspaceId), path: { workspace_id: workspaceId, message_id: messageId } })
  return data.map((action) => ({ blockId: action.block_id, elementId: action.element_id, values: (action.values as CardValues | null | undefined) ?? null }))
}

export async function customEmoji(client: OrbitClient, workspaceId: string): Promise<CustomEmojiRecord[]> {
  return (await listChatEmoji(at(client, workspaceId))).data
}

/**
 * The emojibase files the web picker loads, from the Orbit server's own copy. The path carries the version the web
 * build bundles; when it moves, the load fails and the picker falls back to its built-in set.
 */
export const EMOJIBASE_PATH = '/assets/emojibase-17.0.0/en'

export interface EmojibaseData {
  emojis: { emoji: string; hexcode: string; label: string; group?: number; order?: number; version: number; tags?: string[] }[]
  groups: { key: string; message: string; order: number }[]
  shortcodes: Record<string, string | string[]>
}

export async function emojibase(server: string): Promise<EmojibaseData> {
  const get = async <T>(path: string): Promise<T> => {
    const response = await fetch(`${server}${EMOJIBASE_PATH}/${path}`)
    if (!response.ok) throw new Error(`Could not load ${path} (${response.status}).`)
    return (await response.json()) as T
  }
  const [emojis, messages, shortcodes] = await Promise.all([
    get<EmojibaseData['emojis']>('data.json'),
    get<{ groups: EmojibaseData['groups'] }>('messages.json'),
    get<EmojibaseData['shortcodes']>('shortcodes/github.json'),
  ])
  return { emojis, groups: messages.groups, shortcodes }
}

/** The address of a server path (a file's or custom emoji's `url`), for an image that sends the bearer token. */
export const serverUrl = (server: string, path: string) => (/^https?:\/\//i.test(path) ? path : `${server.replace(/\/+$/, '')}${path}`)

/** The headers of a request to `url`: the session's token goes to the Orbit server only, never to another host. */
export function serverHeaders(server: string, url: string, token: string): Record<string, string> {
  const origin = (address: string) => {
    try {
      return new URL(address).origin
    } catch {
      return null
    }
  }
  const own = origin(server)
  return own !== null && origin(url) === own ? { Authorization: `Bearer ${token}` } : {}
}

// ---- incoming webhooks (the web's Edit channel → Integrations): channel creator, workspace owners and admins

export type { ChatWebhookWithUrl, DeliveryRecord as WebhookDelivery, WebhookRecord }

const hook = (client: OrbitClient, workspaceId: string, conversationId: string, webhookId: string) => ({
  client,
  path: { workspace_id: workspaceId, conversation_id: conversationId, webhook_id: webhookId },
  throwOnError: true as const,
})

export async function webhooks(client: OrbitClient, workspaceId: string, conversationId: string): Promise<WebhookRecord[]> {
  return (await listChatWebhooks({ client, path: { workspace_id: workspaceId, conversation_id: conversationId }, throwOnError: true })).data
}

/** A new webhook and its secret URL, which the server shows only this once. */
export async function createWebhook(client: OrbitClient, workspaceId: string, conversationId: string, name: string, iconUrl: string | null): Promise<ChatWebhookWithUrl> {
  return (await createChatWebhook({ client, path: { workspace_id: workspaceId, conversation_id: conversationId }, body: { name, icon_url: iconUrl }, throwOnError: true })).data
}

/** What a webhook write changes. `rotate` makes a new URL (the old one stops); the answer then has the new URL. */
export type WebhookWrite =
  | { kind: 'update'; name: string; iconUrl: string | null }
  | { kind: 'rotate' }
  | { kind: 'read'; canRead: boolean }
  | { kind: 'interactivity'; requestUrl: string | null; events: boolean }
  | { kind: 'delete' }

export async function writeWebhook(client: OrbitClient, workspaceId: string, conversationId: string, webhookId: string, write: WebhookWrite): Promise<ChatWebhookWithUrl | null> {
  const ids = hook(client, workspaceId, conversationId, webhookId)
  switch (write.kind) {
    case 'update':
      await updateChatWebhook({ ...ids, body: { name: write.name, icon_url: write.iconUrl } })
      return null
    case 'rotate':
      return (await rotateChatWebhook(ids)).data
    case 'read':
      await setChatWebhookRead({ ...ids, body: { can_read: write.canRead } })
      return null
    case 'interactivity':
      await setChatWebhookInteractivity({ ...ids, body: { request_url: write.requestUrl, events: write.requestUrl !== null && write.events } })
      return null
    case 'delete':
      await deleteChatWebhook(ids)
      return null
  }
}

/** The secret that signs clicks to the request URL; `rotate` makes a new one first. */
export async function webhookSigningSecret(client: OrbitClient, workspaceId: string, conversationId: string, webhookId: string, rotate: boolean): Promise<string> {
  const ids = hook(client, workspaceId, conversationId, webhookId)
  return (await (rotate ? rotateChatWebhookSigningSecret(ids) : getChatWebhookSigningSecret(ids))).data.signing_secret
}

export async function webhookDeliveries(client: OrbitClient, workspaceId: string, conversationId: string, webhookId: string): Promise<DeliveryRecord[]> {
  return (await listChatWebhookDeliveries(hook(client, workspaceId, conversationId, webhookId))).data
}

/** The web's "Try it": a curl command that posts a message to the webhook URL. */
export const curlExample = (url: string) => `curl -X POST -H 'Content-Type: application/json' \\\n  -d '{"text": "Deploy **finished** :rocket:"}' \\\n  '${url}'`

export type { LinkPreview }

/** The preview card of another site's URL (the server reads the page); `null` when it has none. */
export async function linkPreview(client: OrbitClient, workspaceId: string, url: string): Promise<LinkPreview | null> {
  return (await getChatLinkPreview({ client, path: { workspace_id: workspaceId }, query: { url }, throwOnError: true })).data.preview ?? null
}
