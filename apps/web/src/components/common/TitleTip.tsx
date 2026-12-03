import { createElement, type ReactNode } from 'react'
import { cn } from 'cn'
import { HelpTip } from '@/components/common/HelpTip'

/**
 * A title with help text: a solid underline (as in Coolify) and the text in a popover on hover, focus or tap (a tooltip
 * never opens on a touch screen). Screen readers get the text as well.
 */
export function TitleTip({ title, text, as = 'h3', className }: { title: string; text: ReactNode; as?: 'h1' | 'h2' | 'h3' | 'h4'; className?: string }) {
  return (
    <>
      <HelpTip text={text} side="bottom">
        {/* the trigger would be a button; it stays a heading, so the page outline and the real buttons do not change */}
        {createElement(as, { tabIndex: 0, role: 'heading', 'aria-level': Number(as.slice(1)), className: cn('w-fit cursor-pointer underline underline-offset-4', className) }, title)}
      </HelpTip>
      <p className="sr-only">{text}</p>
    </>
  )
}
