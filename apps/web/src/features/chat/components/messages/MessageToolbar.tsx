import { Forward, Message as MessageIcon, MoreH, Reply, SmileCircle } from 'reicon-react'
import { Emoji } from '@/components/common/Emoji'
import { Tip } from '@/components/common/Tip'
import { Button } from '@/components/ui/button'
import type { Message } from '../../api/types'
import { useMessageList } from './messageListContext'

/**
 * The hover toolbar: three quick reactions, the emoji picker, reply, reply in thread, forward, and `…`. It sits at the right edge of
 * the row, as in Discord, so it is in the same place for every message and does not cover the text. It shows on hover
 * (fine pointers), while the row or something in it has keyboard focus, and while its menu or picker is open; never
 * on a phone, where a long press opens the action sheet. No animation.
 */
export function MessageToolbar({ message }: { message: Message }) {
  const { inThread, quickEmojis, react, reply, openThread, forward, openMenu, openPicker, threadMove } = useMessageList()
  return (
    <div
      role="toolbar"
      aria-label="Message actions"
      data-slot="message-toolbar"
      className="absolute -top-5 right-4 z-10 hidden items-center gap-0.5 rounded-lg border border-border bg-background p-0.5 shadow-sm group-focus-visible/message:flex group-has-[:focus-visible]/message:flex group-data-menu-open/message:flex group-data-dragging/message:flex hover-fine:group-hover/message:flex max-[899px]:hidden!"
    >
      {threadMove?.canDrag(message) ? (
        <Tip label="Drag onto a message to move into its thread">
          {/* A drag source that stays in the DOM for the whole drag: the row keeps the toolbar while it is dragged. */}
          <span
            draggable
            role="img"
            aria-label="Drag to move into a thread"
            data-slot="thread-drag-handle"
            className="flex size-7 cursor-grab items-center justify-center rounded-md text-muted-foreground hover:bg-muted active:cursor-grabbing"
            onDragStart={(event) => threadMove.startDrag(message, event.currentTarget.closest('[data-message-row]'), event.dataTransfer)}
            onDragEnd={threadMove.endDrag}
          >
            <svg viewBox="0 0 10 16" aria-hidden="true" className="h-4 w-2.5 fill-current">
              {[2, 8, 14].flatMap((y) => [<circle key={`a${y}`} cx="2.5" cy={y} r="1.5" />, <circle key={`b${y}`} cx="7.5" cy={y} r="1.5" />])}
            </svg>
          </span>
        </Tip>
      ) : null}
      {quickEmojis.map((emoji) => (
        <Button key={emoji} variant="ghost" size="icon" className="text-base" aria-label={`React with ${emoji}`} onClick={() => react(message, emoji)}>
          <Emoji value={emoji} />
        </Button>
      ))}
      <Tip label="Add reaction">
        <Button
          variant="ghost"
          size="icon"
          aria-label="Add reaction"
          aria-haspopup="dialog"
          onClick={(event) => openPicker(message, event.currentTarget, 'end')}
        >
          <SmileCircle className="size-5" />
        </Button>
      </Tip>
      {reply ? (
        <Tip label="Reply">
          <Button variant="ghost" size="icon" aria-label="Reply" onClick={() => reply(message)}>
            <Reply className="size-5" />
          </Button>
        </Tip>
      ) : null}
      {inThread ? null : (
        <Tip label="Reply in Thread">
          <Button variant="ghost" size="icon" aria-label="Reply in Thread" onClick={() => openThread(message)}>
            <MessageIcon className="size-5" />
          </Button>
        </Tip>
      )}
      <Tip label="Forward">
        <Button variant="ghost" size="icon" aria-label="Forward" aria-haspopup="dialog" onClick={() => forward(message)}>
          <Forward className="size-5" />
        </Button>
      </Tip>
      <Tip label="More actions">
        <Button
          variant="ghost"
          size="icon"
          aria-label="More actions"
          aria-haspopup="menu"
          onClick={(event) => openMenu(message, event.currentTarget, 'end')}
        >
          <MoreH className="size-5" />
        </Button>
      </Tip>
    </div>
  )
}
