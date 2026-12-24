import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Command, CommandEmpty, CommandInput, CommandItem, CommandList } from '@/components/ui/command'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { extractPreview, wordlessPreview } from '@/lib/messagePreview'
import type { Message } from '../../api/types'
import { decodeMentions } from '../../lib/mentionTokens'
import { threadTargets } from '../../lib/threadMove'
import { messageTime } from '../../lib/time'
import { MessageByline } from '../panes/MessageByline'
import { useChatPeople, type ChatPeople } from './people'
import type { ThreadMover } from './useThreadMover'

function MessageLine({ message, people }: { message: Message; people: ChatPeople }) {
  const text = extractPreview(decodeMentions(message.body, people.members, people.channels))
  return (
    <span className="grid min-w-0 gap-0.5">
      <MessageByline message={message} members={people.members}>
        <span className="shrink-0 text-xs text-muted-foreground">{messageTime(message.createdAt)}</span>
      </MessageByline>
      <span className="line-clamp-2 text-[0.8125rem] wrap-anywhere text-muted-foreground">
        {text || wordlessPreview(message.stickerId != null)}
      </span>
    </span>
  )
}

/** The last value that was not null: what a closing dialog keeps showing. */
function useKept<T>(value: T | null): T | null {
  const [kept, setKept] = useState(value)
  if (value !== null && value !== kept) setKept(value)
  return value ?? kept
}

/** "Move to thread…": the message whose thread gets the moved ones, among the newest of the loaded main list. */
export function MoveToThreadDialog({ mover, messages }: { mover: ThreadMover; messages: readonly Message[] }) {
  const people = useChatPeople()
  const [search, setSearch] = useState('')
  const [pending, setPending] = useState(false)
  // The last messages stay while the dialog closes, so it does not go blank in its fade-out.
  const moving = useKept(mover.picking) ?? []
  const wanted = search.trim().toLowerCase()
  const targets = threadTargets(messages, moving).filter(
    (message) =>
      !wanted ||
      decodeMentions(message.body, people.members, people.channels).toLowerCase().includes(wanted) ||
      (people.byId.get(message.authorId)?.name ?? '').toLowerCase().includes(wanted),
  )
  const close = () => {
    mover.setPicking(null)
    setSearch('')
  }
  return (
    <Dialog open={mover.picking !== null} onOpenChange={(open) => !open && !pending && close()}>
      <DialogContent className="sm:max-w-md" data-slot="move-to-thread-dialog">
        <DialogHeader>
          <DialogTitle>Move to thread</DialogTitle>
          <DialogDescription>
            {moving.length === 1 ? 'The message becomes a reply in the thread of the message you choose.' : `${moving.length} messages become replies in the thread of the message you choose.`}
          </DialogDescription>
        </DialogHeader>
        <Command shouldFilter={false} label="Thread" className="h-auto gap-1 bg-transparent p-0">
          <CommandInput autoFocus placeholder="Search messages…" value={search} onValueChange={setSearch} />
          <CommandList className="h-72 max-h-[50dvh]">
            <CommandEmpty>No messages to move into</CommandEmpty>
            {targets.map((message) => (
              <CommandItem
                key={message.id}
                value={message.id}
                disabled={pending}
                className="items-start"
                onSelect={() => {
                  setPending(true)
                  void mover.move(message, moving).then((moved) => {
                    setPending(false)
                    if (moved) close()
                  })
                }}
              >
                <MessageLine message={message} people={people} />
              </CommandItem>
            ))}
          </CommandList>
        </Command>
      </DialogContent>
    </Dialog>
  )
}

/** "Review": the messages the check found related, all ticked, with "Select all"; one click moves the ticked ones. */
export function RelatedMessagesDialog({ mover }: { mover: ThreadMover }) {
  const people = useChatPeople()
  const review = mover.review
  const shown = useKept(review)
  const [unticked, setUnticked] = useState<ReadonlySet<string>>(() => new Set())
  const [pending, setPending] = useState(false)
  const items = shown?.items ?? []
  const chosen = items.filter((message) => !unticked.has(message.id))
  const close = () => {
    mover.setReview(null)
    setUnticked(new Set())
  }
  return (
    <Dialog open={review !== null} onOpenChange={(open) => !open && !pending && close()}>
      <DialogContent className="sm:max-w-md" data-slot="related-messages-dialog">
        <DialogHeader>
          <DialogTitle>Related messages</DialogTitle>
          <DialogDescription>These messages look like part of the thread. Choose the ones to move into it.</DialogDescription>
        </DialogHeader>
        {items.length > 1 ? (
          <label className="flex cursor-pointer items-center gap-3 border-b px-2 pb-2 text-sm font-medium">
            <Checkbox
              checked={chosen.length === items.length}
              indeterminate={chosen.length > 0 && chosen.length < items.length}
              onCheckedChange={(checked) => setUnticked(checked ? new Set() : new Set(items.map((message) => message.id)))}
            />
            Select all
          </label>
        ) : null}
        <ul className="grid max-h-[50dvh] gap-1 overflow-y-auto">
          {items.map((message) => (
            <li key={message.id}>
              <label className="flex cursor-pointer items-start gap-3 rounded-md p-2 hover:bg-muted/60">
                <Checkbox
                  className="mt-1"
                  checked={!unticked.has(message.id)}
                  onCheckedChange={(checked) =>
                    setUnticked((current) => {
                      const next = new Set(current)
                      if (checked) next.delete(message.id)
                      else next.add(message.id)
                      return next
                    })
                  }
                />
                <MessageLine message={message} people={people} />
              </label>
            </li>
          ))}
        </ul>
        <DialogFooter>
          <DialogClose disabled={pending} render={<Button type="button" variant="outline" />}>
            Cancel
          </DialogClose>
          <Button
            disabled={chosen.length === 0 || pending || !review}
            onClick={() => {
              if (!review) return
              setPending(true)
              void mover.move(review.root, chosen, false).then((moved) => {
                setPending(false)
                if (moved) close()
              })
            }}
          >
            {chosen.length === 1 ? 'Move 1 message' : `Move ${chosen.length} messages`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
