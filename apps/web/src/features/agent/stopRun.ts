import { useContext } from 'react'
import { useCurrentUser } from '@/features/auth/api'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'

/**
 * Whether the viewer may stop a run: its driver, or an owner or admin (`agents.manage`). `driverId` undefined: the run
 * does not name its driver (a task or doc comment), so every member sees Stop and Orbit decides.
 */
export function useMayStopRun(driverId: string | undefined): boolean {
  const workspace = useContext(WorkspaceContext)?.workspace
  const me = useCurrentUser().data?.id
  if (!workspace || workspace.role === 'guest') return false
  return workspace.permissions.includes('agents.manage') || driverId === undefined || driverId === me
}
