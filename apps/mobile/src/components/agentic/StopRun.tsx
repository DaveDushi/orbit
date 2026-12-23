import { useState } from 'react'
import { Alert } from 'react-native'
import type { AgentRunTarget } from '@orbit/api/agent'

import { useStopAgentRun } from '../../hooks/agent'
import { useOrbit } from '../../orbit-context'
import { errorMessage } from '../../session-context'
import { Button } from '../../ui'

/**
 * Whether the viewer may stop a run (the web's `useMayStopRun`): its driver, or an owner or admin (`agents.manage`).
 * `driverId` undefined: the run does not name its driver (a task or doc comment), so every member sees Stop and Orbit
 * decides.
 */
export function useMayStopRun(driverId: string | undefined): boolean {
  const { user, workspace } = useOrbit()
  if (workspace.role === 'guest') return false
  return workspace.permissions.includes('agents.manage') || driverId === undefined || driverId === user.id
}

/**
 * Stop on a running agent run (the web's `StopRunButton`): the run ends within seconds, keeps what it wrote so far and
 * says who stopped it. It says "Stopping…" until the run's message changes (and the button goes with it).
 */
export function StopRunButton({ target }: { target: AgentRunTarget }) {
  const stop = useStopAgentRun()
  const [stopping, setStopping] = useState(false)
  return (
    <Button
      label={stopping ? 'Stopping…' : 'Stop'}
      size="xs"
      variant="outline"
      disabled={stopping}
      onPress={() => {
        setStopping(true)
        stop.mutate(target, {
          onSuccess: (stopped) => {
            if (stopped > 0) return
            setStopping(false)
            Alert.alert('Already ended', 'The run has already ended.')
          },
          onError: (error) => {
            setStopping(false)
            Alert.alert('Could not stop the run', errorMessage(error))
          },
        })
      }}
    />
  )
}
