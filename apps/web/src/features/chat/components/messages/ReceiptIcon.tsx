import { receiptText, type ReceiptView } from '@orbit/api/readReceipts'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { messageTime } from '../../lib/time'
import { useMessageList } from './messageListContext'

/** The Teams-like marks: a hollow circle (sending), a circle with a check (sent; filled: delivered), an eye (seen). */
function Mark({ status }: { status: ReceiptView['status'] }) {
  const common = { width: 14, height: 14, viewBox: '0 0 16 16', 'aria-hidden': true } as const
  if (status === 'seen') {
    return (
      <svg {...common} className="text-primary">
        <path fill="currentColor" d="M8 3C4.4 3 1.6 5.3.5 8c1.1 2.7 3.9 5 7.5 5s6.4-2.3 7.5-5C14.4 5.3 11.6 3 8 3Zm0 8.2A3.2 3.2 0 1 1 8 4.8a3.2 3.2 0 0 1 0 6.4Z" />
        <circle cx="8" cy="8" r="1.7" fill="currentColor" />
      </svg>
    )
  }
  if (status === 'sending') {
    return (
      <svg {...common} className="text-muted-foreground">
        <circle cx="8" cy="8" r="6.25" fill="none" stroke="currentColor" strokeWidth="1.5" />
      </svg>
    )
  }
  const filled = status === 'delivered'
  return (
    <svg {...common} className="text-muted-foreground">
      <circle cx="8" cy="8" r="6.25" fill={filled ? 'currentColor' : 'none'} stroke="currentColor" strokeWidth="1.5" />
      <path d="m5.2 8.2 1.9 1.9 3.7-4" fill="none" stroke={filled ? 'var(--background)' : 'currentColor'} strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  )
}

/**
 * The read receipt of one of the user's own messages, at the end of its row. `always`: the last message of a run of
 * the user's messages (as in Teams); the others show it on hover or focus.
 */
export function ReceiptIcon({ view, always }: { view: ReceiptView; always: boolean }) {
  const { people } = useMessageList()
  const text = receiptText(view, (userId) => people.byId.get(userId)?.name ?? 'Someone', messageTime)
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            data-slot="message-receipt"
            data-status={view.status}
            tabIndex={-1}
            aria-label={text}
            className={`absolute right-0.5 bottom-1 flex size-3.5 items-center justify-center max-[899px]:right-0 ${always ? '' : 'opacity-0 group-focus-visible/message:opacity-100 hover-fine:group-hover/message:opacity-100'}`}
          />
        }
      >
        <Mark status={view.status} />
      </TooltipTrigger>
      <TooltipContent>{text}</TooltipContent>
    </Tooltip>
  )
}
