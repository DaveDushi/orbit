import { useState } from 'react'
import { toast } from 'sonner'
import { useChatContext } from '../../api/chatContext'
import { useMoveToThread, useUndoThreadMove } from '../../api/mutations'
import { useConversations } from '../../api/queries'
import { ChatError, type Message } from '../../api/types'
import { movedLabel } from '../../lib/threadMove'
import { useChatPeople } from './people'

/** How long the Undo of a move and the Review of its suggestions stay. */
const UNDO_MS = 10_000
const REVIEW_MS = 30_000

/**
 * Move into thread (.ai/move-to-thread.md) for one conversation's main list: the move with its Undo toast, then the
 * related-messages check, whose "Review" opens a dialog with checkboxes. Nothing moves without a click.
 */
export function useThreadMover(conversationId: string | undefined, onMoved?: () => void) {
  const { client, currentUserId } = useChatContext()
  const people = useChatPeople()
  const conversation = useConversations().data?.find((item) => item.id === conversationId)
  const role = currentUserId ? people.byId.get(currentUserId)?.role : undefined
  // The server's rule: the channel's creator and the workspace's owners and admins, never in a DM.
  const manager = conversation !== undefined && conversation.kind !== 'dm' && (role === 'Owner' || role === 'Admin' || conversation.createdBy === currentUserId)
  const { mutateAsync: moveToThread } = useMoveToThread()
  const { mutate: undoMove } = useUndoThreadMove()
  const [picking, setPicking] = useState<Message[] | null>(null)
  const [review, setReview] = useState<{ root: Message; items: Message[] } | null>(null)

  async function move(target: Message, moving: Message[], suggest = true) {
    if (!conversationId || moving.length === 0) return false
    const messageIds = moving.map((message) => message.id)
    let root: Message
    try {
      root = await moveToThread({ conversationId, rootId: target.threadRootId ?? target.id, messageIds })
    } catch (error) {
      toast.error((error instanceof ChatError && error.message) || 'Could not move the messages. Try again.')
      return false
    }
    onMoved?.()
    toast.success(movedLabel(messageIds.length), {
      duration: UNDO_MS,
      action: {
        label: 'Undo',
        onClick: () => undoMove({ conversationId, messageIds }, { onError: () => toast.error('Could not undo the move. Try again.') }),
      },
    })
    if (suggest && client) {
      client.suggestForThread(root.id).then(
        ({ items }) => {
          if (items.length === 0) return
          toast(items.length === 1 ? '1 more message looks related' : `${items.length} more messages look related`, {
            duration: REVIEW_MS,
            action: { label: 'Review', onClick: () => setReview({ root, items }) },
          })
        },
        () => undefined,
      )
    }
    return true
  }

  return { manager, move, picking, setPicking, review, setReview }
}

export type ThreadMover = ReturnType<typeof useThreadMover>
