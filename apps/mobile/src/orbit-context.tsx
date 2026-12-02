import { useQuery, useQueryClient } from '@tanstack/react-query'
import { createContext, type ReactNode, use, useEffect, useMemo, useRef, useState } from 'react'

import { isGuestRole } from './data/guest'
import { keys } from './data/keys'
import { isWorkspaceQuery } from './data/persist'
import { type OrbitClient, type User, type WorkspaceRecord, workspaces as listWorkspaces } from './data/orbit'
import { loadWorkspaceId, saveWorkspaceId, type StoredSession } from './session'
import { useSession } from './session-context'
import { ErrorView, LoadingView } from './ui'

export interface Orbit {
  client: OrbitClient
  session: StoredSession
  user: User
  workspace: WorkspaceRecord
  workspaceId: string
  workspaces: WorkspaceRecord[]
  selectWorkspace: (id: string) => void
  signOut: () => Promise<void>
  setUser: (user: User) => void
}

const OrbitContext = createContext<Orbit | null>(null)

/**
 * The signed-in session and its current workspace: the one the user chose last, else the first. Renders its children
 * only once both are known, so every screen below can rely on `useOrbit()`.
 */
export function OrbitProvider({ children, noWorkspace }: { children: ReactNode; /** Shown while the user has no workspace. */ noWorkspace: ReactNode }) {
  const { state, signOut, setUser } = useSession()
  if (state.status !== 'signed_in') throw new Error('OrbitProvider needs a signed-in session')
  const { client, session, user } = state
  const list = useQuery({ queryKey: keys.workspaces, queryFn: () => listWorkspaces(client) })
  /** `undefined` while the stored choice loads. */
  const [chosen, setChosen] = useState<string | null | undefined>(undefined)

  useEffect(() => {
    void loadWorkspaceId().then(setChosen, () => setChosen(null))
  }, [])

  // The workspace that was left: its data goes from memory and from the disk cache.
  const queryClient = useQueryClient()
  const shown = useRef<string | null>(null)
  const live = useMemo(() => list.data?.filter((workspace) => !workspace.deleted_at) ?? [], [list.data])
  const workspaceId = chosen === undefined ? null : ((live.find((item) => item.id === chosen) ?? live[0])?.id ?? null)
  useEffect(() => {
    const left = shown.current
    shown.current = workspaceId
    if (left && workspaceId && left !== workspaceId) queryClient.removeQueries({ predicate: (query) => isWorkspaceQuery(query.queryKey, left) })
  }, [queryClient, workspaceId])

  const workspace = live.find((item) => item.id === workspaceId)
  // one value until the session or the workspace changes: a new object would render every `useOrbit()` again
  const value = useMemo(() => {
    if (!workspace) return null
    const selectWorkspace = (id: string) => {
      setChosen(id)
      void saveWorkspaceId(id)
    }
    return { client, session, user, workspace, workspaceId: workspace.id, workspaces: live, selectWorkspace, signOut, setUser }
  }, [client, session, user, workspace, live, signOut, setUser])

  if (!list.data) {
    if (list.isError) return <ErrorView error={list.error} onRetry={() => void list.refetch()} />
    return <LoadingView />
  }
  if (chosen === undefined) return <LoadingView />

  if (!value) return noWorkspace

  return <OrbitContext value={value}>{children}</OrbitContext>
}

export function useOrbit(): Orbit {
  const value = use(OrbitContext)
  if (!value) throw new Error('useOrbit must be used inside <OrbitProvider>')
  return value
}

/** The signed-in session and workspace, or `null` outside `OrbitProvider` (a shared view such as `Avatar`). */
export function useOrbitIfSignedIn(): Orbit | null {
  return use(OrbitContext)
}

/** A guest of the current workspace: it sees only Chat, its own channels and the people in them (`data/guest.ts`). */
export function useIsGuest(): boolean {
  return isGuestRole(useOrbit().workspace.role)
}
