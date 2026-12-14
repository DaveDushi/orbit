import type { ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { ArrowLeft } from 'reicon-react'
import { Button } from '@/components/ui/button'
import { PaneTitle } from '@/components/common/Pane'

// Shared pieces of the Docs import panes (upstream's ImportParts; the CSV import uses them).

export function ImportHeader({ title, detail, actions }: { title: string; detail?: string | null; actions?: ReactNode }) {
  const navigate = useNavigate()
  return (
    <div className="flex h-12 shrink-0 items-center gap-2 border-b border-border px-3">
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        className="hidden text-muted-foreground/70 max-[899px]:inline-flex"
        aria-label="Back to docs"
        onClick={() => navigate('/docs')}
      >
        <ArrowLeft className="size-4" />
      </Button>
      <PaneTitle render={<h1 />}>{title}</PaneTitle>
      {detail ? <span className="truncate text-[0.8125rem] text-muted-foreground">{detail}</span> : null}
      <span className="flex-1" />
      {actions}
    </div>
  )
}

export function ImportBody({ children }: { children: ReactNode }) {
  return (
    <div className="ask-bar-room min-h-0 flex-1 overflow-y-auto">
      <div className="mx-auto flex w-full max-w-2xl flex-col gap-6 p-6 max-[899px]:p-4">{children}</div>
    </div>
  )
}
