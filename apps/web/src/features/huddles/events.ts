import type { QueryClient } from '@tanstack/react-query'
import type { HuddleList } from '@orbit/api/generated/types.gen'
import { invitesTo, isHuddleEvent, withHuddleEvent } from '@orbit/api/huddleStore'
import { chatKeys } from '@/features/chat/api/keys'
import type { Conversation } from '@/features/chat/api/types'
import { huddlesKey } from './api'
import { huddles } from './call'

/**
 * An event of the live socket's `huddle` topic: the list of live huddles and the tab's own call follow it. A huddle
 * that somebody else just started in a DM of the user shows the Join card, unless the user is in a huddle already.
 */
export function huddleChanged(queryClient: QueryClient, workspaceId: string, currentUserId: string, event: unknown) {
  if (!isHuddleEvent(event)) return
  const known = queryClient.getQueryData<HuddleList>(huddlesKey(workspaceId))
  if (known) queryClient.setQueryData<HuddleList>(huddlesKey(workspaceId), withHuddleEvent(known, event))
  // The list is still loading: its answer can be older than this event, so it is read again.
  else void queryClient.invalidateQueries({ queryKey: huddlesKey(workspaceId) })
  huddles.sawEvent(workspaceId, event)
  if (!known || event.type !== 'huddle.updated' || huddles.running()) return
  const conversation = queryClient.getQueryData<Conversation[]>(chatKeys.conversations(workspaceId))?.find((item) => item.id === event.huddle.conversation_id)
  if (invitesTo(known.items, event, currentUserId, conversation)) huddles.invite({ workspaceId, conversationId: event.huddle.conversation_id })
}
