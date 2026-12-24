import { movableBlocks } from '@orbit/api/agentActivity'
import type { Message } from '../api/types'

/** Starts a huddle's "Huddle notes" message, which shows as a card (`@orbit/api/huddleNotes`). */
const HUDDLE_NOTES = '📝 **Huddle notes**'

/**
 * Move into thread (.ai/move-to-thread.md): whether a message can be a thread's root for a move. The server has the
 * same rules: a normal message (a person's, or an agent's answer once its run ended) that is not deleted, not a card
 * and not a huddle's notes.
 */
export function canBeThreadTarget(message: Message): boolean {
  return message.kind === 'message' && !message.deleted && !message.sendState && movableBlocks(message.blocks) && !message.body.startsWith(HUDDLE_NOTES)
}

/** Whether a message can move into a thread: a target that is in the main list and has no replies of its own. */
export function canMoveMessage(message: Message): boolean {
  return canBeThreadTarget(message) && message.threadRootId === null && message.replyCount === 0
}

/**
 * Whether these messages may move under `target` (the server checks it again): any member who can post may move any
 * message, but not into its own thread.
 */
export function mayMoveTo(moving: readonly Message[], target: Message): boolean {
  return canBeThreadTarget(target) && !moving.some((message) => message.id === target.id || (target.threadRootId ?? target.id) === message.id)
}

/** The messages a move takes: the selection when the message is in it, else the message alone. Oldest first. */
export function movingMessages(message: Message, selected: readonly Message[]): Message[] {
  const group = selected.some((item) => item.id === message.id) ? selected : [message]
  return group.filter(canMoveMessage).sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
}

/** The targets a picker offers for a move: the newest messages first, at most `limit`. */
export function threadTargets(messages: readonly Message[], moving: readonly Message[], limit = 50): Message[] {
  return messages
    .filter((message) => (message.threadRootId === null || message.alsoInChannel) && mayMoveTo(moving, message))
    .reverse()
    .slice(0, limit)
}

/** "Moved 2 messages to thread". */
export function movedLabel(count: number): string {
  return count === 1 ? 'Moved 1 message to thread' : `Moved ${count} messages to thread`
}
