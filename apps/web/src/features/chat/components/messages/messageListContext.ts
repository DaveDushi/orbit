import { createContext, useContext } from 'react'
import type { Receipts } from '@orbit/api/readReceipts'
import type { Message } from '../../api/types'
import type { ChatPeople } from './people'
import type { MenuAnchor } from './useMessageActions'

/** What every row of one message list shares; `MessageList` provides it. */
export interface MessageListContextValue {
  currentUserId: string | null
  /** The list shows a thread: no "Reply in Thread" and no reply summary rows. */
  inThread: boolean
  phone: boolean
  people: ChatPeople
  /** The three reactions of the hover toolbar. */
  quickEmojis: string[]
  react: (message: Message, emoji: string) => void
  openThread: (message: Message) => void
  /** Makes the message the composer's reply target. Absent where the user cannot write. */
  reply?: (message: Message) => void
  /** Jumps to the message that a reply quotes. */
  openQuoted: (message: Message) => void
  /** Jumps to the message that a forward is a copy of. */
  openOrigin: (message: Message) => void
  /** Opens the forward dialog for the message. */
  forward: (message: Message) => void
  openMenu: (message: Message, anchor: MenuAnchor, align: 'start' | 'end') => void
  /** The full emoji picker, to add a reaction. */
  openPicker: (message: Message, anchor: MenuAnchor, align: 'start' | 'end') => void
  /** The mobile action sheet (long press). */
  openSheet: (message: Message) => void
  saveEdit: (message: Message, text: string) => void
  endEdit: () => void
  retry: (message: Message) => void
  discard: (message: Message) => void
  /** Read receipts of a DM or group DM; absent elsewhere (channels, threads). */
  receipts?: Receipts
  /** The one message that shows the receipt: the user's latest own message. */
  receiptMessageId: string | null
  /** Move into thread by drag and drop, and the shift-click selection it moves. Absent in a thread and on a phone. */
  threadMove?: ThreadMoveRows
}

/** What a row needs for Move into thread (.ai/move-to-thread.md). */
export interface ThreadMoveRows {
  /** The row shows the drag handle and takes a shift-click. */
  canDrag: (message: Message) => boolean
  selected: (messageId: string) => boolean
  toggleSelected: (message: Message) => void
  /** The ids being dragged; `null` when no drag runs. */
  dragging: readonly string[] | null
  /** The row under the drag that takes the drop. */
  dropTargetId: string | null
  startDrag: (message: Message, row: HTMLElement | null, dataTransfer: DataTransfer) => void
  endDrag: () => void
  /** True when the row takes the drop (the caller then allows it). */
  dragOver: (message: Message) => boolean
  dragLeave: (message: Message) => void
  drop: (message: Message) => void
}

export const MessageListContext = createContext<MessageListContextValue | null>(null)

export function useMessageList(): MessageListContextValue {
  const value = useContext(MessageListContext)
  if (!value) throw new Error('A message row must be inside MessageList')
  return value
}
