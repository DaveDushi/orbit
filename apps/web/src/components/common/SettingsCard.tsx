import { useId } from 'react'
import { cn } from 'cn'
import { ChevronRight } from 'reicon-react'
import { TitleTip } from '@/components/common/TitleTip'
import { useSectionOpen } from '@/lib/sectionOpen'

/**
 * Coolify `x-application.settings-section`: header strip (title, actions) + body panel below a hairline. Like Coolify,
 * the description shows on hover, focus or tap of the underlined title. With `collapse` the header opens and closes
 * the body (remembered on this device per `collapse.id`); a closed card shows `collapse.summary` and no actions.
 */
export function SettingsCard({
  title,
  description,
  actions,
  flush,
  collapse,
  className,
  children,
}: {
  title: string
  description?: React.ReactNode
  actions?: React.ReactNode
  flush?: boolean
  collapse?: { id: string; defaultOpen?: boolean; summary?: React.ReactNode }
  className?: string
  children: React.ReactNode
}) {
  const [open, setOpen] = useSectionOpen(collapse?.id, collapse?.defaultOpen ?? true)
  const bodyId = useId()
  return (
    <section
      className={cn(
        'm-0 flex w-full min-w-0 flex-col rounded-lg bg-card shadow-[0_0_0_1px_var(--border)]',
        className,
      )}
    >
      <header
        className={cn(
          'flex min-h-12 flex-wrap items-center justify-between gap-2 rounded-t-lg py-2 pr-2 pl-4 text-sm leading-5 font-medium text-muted-foreground',
          collapse && 'cursor-pointer pl-2 select-none',
          collapse && !open && 'rounded-b-lg',
        )}
        // a mouse convenience: the chevron is the control; the title's help, links and actions keep their own click
        onClick={collapse ? (event) => { if (!(event.target as HTMLElement).closest('button, a, input, select, textarea, [tabindex]')) setOpen(!open) } : undefined}
      >
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5 py-0.5">
          {collapse ? (
            <button
              type="button"
              aria-expanded={open}
              aria-controls={bodyId}
              aria-label={`${open ? 'Hide' : 'Show'} ${title}`}
              className="-mr-1 flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:outline-none"
              onClick={() => setOpen(!open)}
            >
              <ChevronRight className={cn('size-4 transition-transform', open && 'rotate-90')} />
            </button>
          ) : null}
          {description ? (
            <TitleTip title={title} text={description} className="text-sm leading-5 font-medium text-foreground" />
          ) : (
            <h3 className="text-sm leading-5 font-medium text-foreground">{title}</h3>
          )}
          {collapse?.summary && !open ? <span className="max-w-full min-w-0 truncate text-[0.8125rem] font-normal text-muted-foreground">{collapse.summary}</span> : null}
        </div>
        {actions && open ? <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 text-foreground">{actions}</div> : null}
      </header>
      {open ? (
        <div
          id={bodyId}
          className={cn(
            'relative min-w-0 rounded-b-lg border-t bg-background',
            flush ? 'overflow-hidden p-0' : 'p-4',
          )}
        >
          {children}
        </div>
      ) : null}
    </section>
  )
}
