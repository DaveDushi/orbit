/**
 * Move into thread (.ai/move-to-thread.md), the iPhone's part: the web's rules (`apps/web/src/features/chat/lib/threadMove.ts`)
 * and the calls. The long-press sheet's "Move to thread…" opens a list of messages to move into; after a move a cheap
 * model's suggestions open a sheet with checkboxes. Drag and drop is web and desktop only. The server checks the rules.
 */
import { moveChatMessagesToThread, suggestChatThreadMessages, undoChatThreadMove } from '@orbit/api/generated/sdk.gen'

import type { ChatWrite } from './chat-api'
import type { MessageRecord, OrbitClient } from './orbit'

/** Starts a huddle's "Huddle notes" message, which shows as a card. */
const HUDDLE_NOTES = '📝 **Huddle notes**'

/** A message that can be a thread's root for a move: a normal message, not deleted, not a card or huddle notes. */
export function canBeThreadTarget(message: MessageRecord): boolean {
  return message.kind === 'message' && !message.deleted && !message.blocks && !message.body.startsWith(HUDDLE_NOTES)
}

/** A message that can move into a thread: a target in the main list without replies of its own. */
export function canMoveMessage(message: MessageRecord): boolean {
  return canBeThreadTarget(message) && message.thread_root_id === null && message.reply_count === 0
}

const authoredBy = (message: MessageRecord, userId: string) => !message.bot && message.author_id === userId

/** The author of each moved message, the author of the target, or a manager of the channel (`manager`). */
export function mayMoveTo(moving: readonly MessageRecord[], target: MessageRecord, userId: string, manager: boolean): boolean {
  if (moving.some((message) => message.id === target.id || (target.thread_root_id ?? target.id) === message.id)) return false
  return manager || authoredBy(target, userId) || moving.every((message) => authoredBy(message, userId))
}

/** The messages a picker offers to move into: newest first, at most `limit`. */
export function threadTargets(loaded: readonly MessageRecord[], moving: readonly MessageRecord[], userId: string, manager: boolean, limit = 50): MessageRecord[] {
  return loaded
    .filter((message) => canBeThreadTarget(message) && (message.thread_root_id === null || message.also_in_channel) && mayMoveTo(moving, message, userId, manager))
    .sort((a, b) => (a.id < b.id ? 1 : a.id > b.id ? -1 : 0))
    .slice(0, limit)
}

export const movedLabel = (count: number) => (count === 1 ? 'Moved 1 message to thread' : `Moved ${count} messages to thread`)

const inConversation = (client: OrbitClient, workspaceId: string, conversationId: string) => ({ client, path: { workspace_id: workspaceId, conversation_id: conversationId }, throwOnError: true as const })

/** Moves messages of the main list into the thread of `rootId` (a reply there means its root); the result is the root. */
export async function moveToThread(client: OrbitClient, workspaceId: string, conversationId: string, rootId: string, messageIds: string[]): Promise<ChatWrite<MessageRecord>> {
  const { data } = await moveChatMessagesToThread({ ...inConversation(client, workspaceId, conversationId), body: { root_id: rootId, message_ids: messageIds } })
  return { result: data.result, events: data.events }
}

/** Moves messages that were moved into one thread back to the main list. */
export async function undoThreadMove(client: OrbitClient, workspaceId: string, conversationId: string, messageIds: string[]): Promise<ChatWrite<true>> {
  const { data } = await undoChatThreadMove({ ...inConversation(client, workspaceId, conversationId), body: { message_ids: messageIds } })
  return { result: true, events: data.events }
}

/** The next messages after the root that a cheap model thinks belong to its thread. Moves nothing. */
export async function suggestForThread(client: OrbitClient, workspaceId: string, rootId: string): Promise<MessageRecord[]> {
  const { data } = await suggestChatThreadMessages({ client, path: { workspace_id: workspaceId, root_id: rootId }, throwOnError: true })
  return data.items
}
