import { useContext } from 'react'
import { useNavigate } from 'react-router'
import { toast } from 'sonner'
import { confirmAction } from '@/components/common/confirmAction'
import { useChatContext } from '@/features/chat/api/chatContext'
import { useArchiveChannel, useDeleteDm, useLeaveChannel, useMarkRead, useSetFavorite, useSetHidden, useSetNotify } from '@/features/chat/api/mutations'
import { useConversationState, useConversations } from '@/features/chat/api/queries'
import type { Conversation, NotifyLevel } from '@/features/chat/api/types'
import { CHAT_PATH, conversationPath } from '@/features/chat/chatRoutes'
import { dmDeletionText, dmPeersGone } from '@/features/chat/lib/sidebar'
import { useChatLocation } from '@/features/chat/useChatNavigation'
import { useMembers } from '@/features/workspaces/api'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'

/** The current user manages chat (an owner, an admin, or `chat.manage` of a custom role): every channel and the shared categories. */
export function useIsChatAdmin(): boolean {
  const { workspaceId, currentUserId } = useChatContext()
  const role = useMembers(workspaceId).data?.find((member) => member.id === currentUserId)?.role
  const granted = useContext(WorkspaceContext)?.workspace.permissions.includes('chat.manage') ?? false
  return granted || role === 'Owner' || role === 'Admin'
}

/**
 * What the row menu and the header menu can do with a conversation, and whether the user may. Write errors show a
 * toast with the action's name; the optimistic change rolls back in the mutation.
 */
/** A workspace owner or admin: only they delete a DM for good. */
function useIsOwnerOrAdmin(): boolean {
  const { workspaceId, currentUserId } = useChatContext()
  const role = useMembers(workspaceId).data?.find((member) => member.id === currentUserId)?.role
  return role === 'Owner' || role === 'Admin'
}

export function useConversationActions(conversation: Conversation) {
  const { client, workspaceId, currentUserId } = useChatContext()
  const admin = useIsChatAdmin()
  const ownerOrAdmin = useIsOwnerOrAdmin()
  const members = useMembers(workspaceId).data
  const conversations = useConversations().data
  const here = useChatLocation()
  const navigate = useNavigate()
  const state = useConversationState(conversation.id).data
  const markRead = useMarkRead()
  const setFavorite = useSetFavorite()
  const setNotify = useSetNotify()
  const leaveChannel = useLeaveChannel()
  const archiveChannel = useArchiveChannel()
  const setHidden = useSetHidden()
  const deleteDm = useDeleteDm()

  const id = conversation.id
  const channel = conversation.kind !== 'dm'
  const canManage = channel && !conversation.archived && (admin || conversation.createdBy === currentUserId)
  const failed = (action: string) => () => void toast.error(`Could not ${action}. Try again.`)
  const dm = conversation.kind === 'dm' && conversation.isMember
  // the conversation goes from the list: leave it for the default channel (not `/chat`, which can reopen it)
  const leaveIfOpen = () => {
    const open = (here.view === 'conversation' || here.view === 'thread') && here.conversationId === id
    if (!open) return
    const fallback = conversations?.find((item) => item.isDefault && item.id !== id)
    navigate(fallback ? conversationPath(fallback.id) : CHAT_PATH, { replace: true })
  }

  return {
    state,
    /** Edit the channel. */
    canManage,
    canArchive: canManage && !conversation.isDefault,
    // every workspace member is in a public channel (#general too): only a private one can be left
    canLeave: conversation.kind === 'private' && conversation.isMember,
    /** Every member closes a DM in their own list. */
    canHide: dm && state !== undefined,
    /** Owners and admins delete a DM for good once everyone else in it is deleted or suspended. */
    canDelete: dm && ownerOrAdmin && members !== undefined && currentUserId !== null && dmPeersGone(conversation, members, currentUserId),
    markRead: () => markRead.mutate(id, { onError: failed('mark as read') }),
    toggleFavorite: () => setFavorite.mutate({ conversationId: id, favorite: !state?.favorite }, { onError: failed(state?.favorite ? 'remove the star' : 'add the star') }),
    setNotify: (notify: NotifyLevel) => setNotify.mutate({ conversationId: id, notify }, { onError: failed('change the notification setting') }),
    copyLink: () => {
      navigator.clipboard
        .writeText(`${window.location.origin}${conversationPath(id)}`)
        .then(() => toast.success('Link copied'))
        .catch(failed('copy the link'))
    },
    leave: async () => {
      // leaving a private channel removes it for the user: they need an invitation to come back
      if (conversation.kind === 'private') {
        const confirmed = await confirmAction({
          title: `Leave ${conversation.name}?`,
          description: 'This is a private channel. To come back, a member has to add you again.',
          confirmLabel: 'Leave channel',
          danger: true,
        })
        if (!confirmed) return
      }
      leaveChannel.mutate(id, { onError: failed('leave the channel') })
    },
    hide: () => {
      setHidden.mutate({ conversationId: id, hidden: true }, { onError: failed('hide the conversation') })
      leaveIfOpen()
    },
    deleteForEveryone: async () => {
      if (!client) return
      let counts
      try {
        counts = await client.dmDeletion(id)
      } catch {
        failed('delete the conversation')()
        return
      }
      const confirmed = await confirmAction({
        title: 'Delete this conversation?',
        description: dmDeletionText(counts),
        confirmLabel: 'Delete for everyone',
        danger: true,
      })
      if (!confirmed) return
      deleteDm.mutate(id, { onSuccess: leaveIfOpen, onError: failed('delete the conversation') })
    },
    archive: async () => {
      const confirmed = await confirmAction({
        title: `Archive #${conversation.name}?`,
        description: 'The channel becomes read-only and leaves the sidebar for everyone. Its messages stay searchable.',
        confirmLabel: 'Archive channel',
        danger: true,
      })
      if (confirmed) archiveChannel.mutate(id, { onError: failed('archive the channel') })
    },
  }
}

export type ConversationActions = ReturnType<typeof useConversationActions>
