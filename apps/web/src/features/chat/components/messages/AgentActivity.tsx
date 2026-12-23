import { useId, useState, type ComponentType } from 'react'
import { ChevronRight, Code, Danger, DocumentText, Edit, Global, LampCharge, Message, Search4, Setting2 } from 'reicon-react'
import { type ActivityStep, type AgentActivity as Activity, type StepKind, activitySummary, liveLine, stepView } from '@orbit/api/agentActivity'
import { Spinner } from '@/components/ui/spinner'
import { StopRunButton } from '@/features/agent/StopRunButton'
import { useMayStopRun } from '@/features/agent/stopRun'

const ICONS: Record<StepKind, ComponentType<{ size?: number; className?: string; 'aria-hidden'?: boolean | 'true' }>> = {
  search: Search4,
  read: DocumentText,
  write: Edit,
  message: Message,
  code: Code,
  integration: Global,
  memory: LampCharge,
}

/**
 * What the agent did in its run, under its answer: while it works one live line ("Working · reading a Drive
 * file…", with Stop for its driver and for owners and admins); when it is done one collapsed line ("6 steps · 42 s") that opens the steps. A step's arguments and error
 * text show only when it is opened.
 */
export function AgentActivity({ activity, messageId }: { activity: Activity; messageId: string }) {
  const [open, setOpen] = useState(false)
  const listId = useId()
  // Stop for the run's driver and for owners and admins (a run from before Stop names no driver: admins only).
  const mayStop = useMayStopRun(activity.driver_id ?? '')
  if (activity.status === 'working') {
    return (
      <div data-slot="agent-activity" data-status="working" className="mt-1 flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
        <Spinner className="size-3 shrink-0" />
        <span aria-live="polite" className="truncate">{liveLine(activity)}</span>
        {mayStop ? <StopRunButton target={{ message_id: messageId }} /> : null}
      </div>
    )
  }
  if (activity.steps.length === 0 && !activity.omitted) return null
  const failed = activity.steps.some((step) => step.error)
  return (
    <div data-slot="agent-activity" data-status={activity.status} className="mt-1 max-w-[640px] min-w-0">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={listId}
        onClick={() => setOpen(!open)}
        className="-mx-1 inline-flex max-w-full items-center gap-1 rounded px-1 py-0.5 text-xs text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
      >
        <Setting2 size={12} aria-hidden="true" className="shrink-0" />
        <span className="truncate">{activitySummary(activity)}</span>
        {failed ? <Danger size={12} aria-hidden="true" className="shrink-0 text-destructive" /> : null}
        <ChevronRight size={12} aria-hidden="true" className="shrink-0 transition-transform data-open:rotate-90" data-open={open ? '' : undefined} />
      </button>
      {open ? (
        <ol id={listId} data-slot="agent-activity-steps" className="mt-1 grid gap-px border-l pl-2.5">
          {activity.omitted ? <li className="py-0.5 text-xs text-muted-foreground">{activity.omitted === 1 ? '1 earlier step' : `${activity.omitted} earlier steps`} not listed</li> : null}
          {activity.steps.map((step, index) => (
            <StepRow key={index} step={step} />
          ))}
        </ol>
      ) : null}
    </div>
  )
}

function StepRow({ step }: { step: ActivityStep }) {
  const [open, setOpen] = useState(false)
  const view = stepView(step)
  const Icon = view.failed ? Danger : ICONS[view.kind]
  const hasDetails = Boolean(step.detail || step.error)
  const row = (
    <>
      <Icon size={13} aria-hidden="true" className={view.failed ? 'shrink-0 text-destructive' : 'shrink-0 text-muted-foreground'} />
      <span className={view.failed ? 'shrink-0 text-destructive' : 'shrink-0 text-foreground/85'}>{view.text}</span>
      {view.target ? <span className="min-w-0 truncate text-muted-foreground">· {view.target}</span> : null}
      {view.count > 1 ? <span className="shrink-0 text-muted-foreground tabular-nums">×{view.count}</span> : null}
    </>
  )
  return (
    <li data-slot="agent-activity-step" data-failed={view.failed ? '' : undefined} className="min-w-0 text-xs">
      {hasDetails ? (
        <button
          type="button"
          aria-expanded={open}
          title={open ? 'Hide details' : 'Show details'}
          onClick={() => setOpen(!open)}
          className="-mx-1 flex w-full min-w-0 items-center gap-1.5 rounded px-1 py-0.5 text-left hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
        >
          {row}
        </button>
      ) : (
        <div className="flex min-w-0 items-center gap-1.5 py-0.5">{row}</div>
      )}
      {open ? (
        <div className="my-1 ml-5 grid gap-1 rounded-md bg-muted/60 px-2 py-1.5 font-mono text-[11px] leading-[1.45] break-all">
          <span className="text-muted-foreground">{step.tool}</span>
          {step.detail ? <span className="text-foreground/80">{step.detail}</span> : null}
          {step.error ? <span className="text-destructive">{step.error}</span> : null}
        </div>
      ) : null}
    </li>
  )
}
