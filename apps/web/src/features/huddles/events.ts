import type { QueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import type { HuddleList } from '@orbit/api/generated/types.gen'
import { isHuddleEvent, withHuddleEvent } from '@orbit/api/huddleStore'
import { queryKeys } from '@/api/queryKeys'
import type { User } from '@/features/workspaces/models'
import { huddlesKey } from './api'
import { huddles } from './call'

/**
 * An event of the live socket's `huddle` topic: the list of live huddles, the person's rings (the incoming-huddle card
 * reads them from the list) and the tab's own call follow it. A decline of somebody the person asked in shows as a
 * quiet note, unless the call shows it.
 */
export function huddleChanged(queryClient: QueryClient, workspaceId: string, event: unknown) {
  if (!isHuddleEvent(event)) return
  const known = queryClient.getQueryData<HuddleList>(huddlesKey(workspaceId))
  if (known) queryClient.setQueryData<HuddleList>(huddlesKey(workspaceId), withHuddleEvent(known, event))
  // The list is still loading: its answer can be older than this event, so it is read again.
  else void queryClient.invalidateQueries({ queryKey: huddlesKey(workspaceId) })
  huddles.sawEvent(workspaceId, event)
  // A call that waits for its answer says "Rachel declined" itself (`outgoing`).
  if (event.type === 'huddle.declined' && huddles.running()?.state.huddle?.id === event.huddle_id && !huddles.getSnapshot().outgoing) {
    const name = queryClient.getQueryData<User[]>(queryKeys.members(workspaceId))?.find((person) => person.id === event.user_id)?.name
    toast(`${name ?? 'Somebody'} declined the huddle`)
  }
}
