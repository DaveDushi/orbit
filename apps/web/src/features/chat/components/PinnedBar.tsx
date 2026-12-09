import { useState } from 'react'
import { PinTack, Xmark } from 'reicon-react'
import { nextPinId, parseClosedPins, pinAfterChange, pinnedBarKey, pinnedBarVisible, shownPinId } from '@orbit/api/pinnedBar'
import { EmojiText } from '@/components/common/Emoji'
import { Tip } from '@/components/common/Tip'
import { Button } from '@/components/ui/button'
import { extractPreview, wordlessPreview } from '@/lib/messagePreview'
import { useChatContext } from '../api/chatContext'
import { usePins } from '../api/queries'
import type { Message } from '../api/types'
import { decodeMentions } from '../lib/mentionTokens'
import { useChatNavigation, useOpenPane } from '../useChatNavigation'
import { authorName, useChatPeople } from './messages/people'
import { useJumpToMessage } from './panes/useJumpToMessage'

const NO_PINS: Message[] = []

function readClosed(key: string | null): string[] | null {
  if (!key) return null
  try {
    return parseClosedPins(globalThis.localStorage?.getItem(key))
  } catch {
    return null
  }
}

/**
 * The thin bar under a conversation's header while it has pins (`@orbit/api/pinnedBar`): the pin it shows (a click
 * jumps to it and shows the next one), "N pinned" (opens the Pinned messages pane) and a close button. It reads the
 * pins cache that the live events keep current, so it asks the server once per conversation.
 */
export function PinnedBar({ conversationId }: { conversationId: string }) {
  const { workspaceId, currentUserId } = useChatContext()
  const people = useChatPeople()
  const pins = usePins(conversationId).data ?? NO_PINS
  const { togglePane } = useChatNavigation()
  const pinsOpen = useOpenPane() === 'pins'
  const jump = useJumpToMessage()
  const key = currentUserId ? pinnedBarKey(workspaceId, currentUserId, conversationId) : null
  const [closed, setClosed] = useState(() => readClosed(key))
  const [currentId, setCurrentId] = useState<string | null>(null)
  const ids = pins.map((pin) => pin.id)
  // A new pin is shown at once (and brings a closed bar back).
  const [seen, setSeen] = useState(ids)
  if (ids.join() !== seen.join()) {
    setSeen(ids)
    setCurrentId(pinAfterChange(seen, ids, currentId))
  }

  if (!pinnedBarVisible(ids, closed)) return null
  const shownId = shownPinId(ids, currentId)
  const pin = pins.find((item) => item.id === shownId)
  if (!pin) return null
  const preview = extractPreview(decodeMentions(pin.body, people.members, people.channels)) || wordlessPreview(pin.stickerId != null)
  const author = authorName(people, pin.authorId, pin.bot?.name)

  const close = () => {
    setClosed(ids)
    try {
      if (key) globalThis.localStorage?.setItem(key, JSON.stringify(ids))
    } catch {
      // Not being able to remember it only shows the bar again next time.
    }
  }

  return (
    <div data-slot="pinned-bar" className="flex h-9 shrink-0 items-center gap-1 border-b border-border px-4 text-[0.8125rem] max-[899px]:px-3">
      <PinTack size={16} aria-hidden="true" className="shrink-0 text-muted-foreground" />
      <button
        type="button"
        className="flex h-7 min-w-0 flex-1 items-center gap-1.5 rounded-sm px-1 text-left outline-none hover-fine:hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50"
        aria-label={`Pinned message from ${author}: ${preview}. Jump to it`}
        onClick={() => {
          jump(pin)
          setCurrentId(nextPinId(ids, shownId))
        }}
      >
        <span className="shrink-0 font-medium text-foreground">{author}</span>
        <span className="truncate text-muted-foreground">
          <EmojiText text={preview} />
        </span>
      </button>
      <Button variant="ghost" size="xs" className="shrink-0 text-muted-foreground" aria-pressed={pinsOpen} onClick={() => togglePane('pins')}>
        {pins.length} pinned
      </Button>
      <Tip label="Hide until a new pin" side="bottom">
        <Button variant="ghost" size="icon-xs" className="shrink-0 text-muted-foreground" aria-label="Hide the pinned bar" onClick={close}>
          <Xmark size={14} />
        </Button>
      </Tip>
    </div>
  )
}
