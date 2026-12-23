import { useContext, useState } from 'react'
import { toast } from 'sonner'
import type { AgentRunTarget } from '@orbit/api/agent'
import { ApiProblem } from '@orbit/api/problem'
import { Button } from '@/components/ui/button'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { useStopAgentRun } from './api'

/**
 * Stop on a running agent run: the run ends within seconds, keeps what it wrote so far and says who stopped it. The
 * button says "Stopping…" until the run's message changes (and this button goes with it).
 */
export function StopRunButton({ target, label = 'Stop' }: { target: AgentRunTarget; label?: string }) {
  const workspaceId = useContext(WorkspaceContext)?.workspace.id ?? ''
  const stop = useStopAgentRun(workspaceId)
  const [stopping, setStopping] = useState(false)
  if (!workspaceId) return null
  return (
    <Button
      type="button"
      size="xs"
      variant="outline"
      data-slot="agent-stop"
      disabled={stopping}
      aria-label={stopping ? 'Stopping the agent' : 'Stop the agent'}
      title="Stop this run (Esc)"
      className="h-5 shrink-0 gap-1 px-1.5 text-[11px]"
      onClick={(event) => {
        event.stopPropagation()
        setStopping(true)
        stop.mutate(target, {
          onSuccess: (stopped) => {
            if (stopped === 0) {
              setStopping(false)
              toast.info('The run has already ended.')
            }
          },
          onError: (error) => {
            setStopping(false)
            toast.error(error instanceof ApiProblem ? error.detail : 'The run could not be stopped.')
          },
        })
      }}
    >
      <span aria-hidden="true" className="size-2 rounded-[1px] bg-current" />
      {stopping ? 'Stopping…' : label}
    </Button>
  )
}
