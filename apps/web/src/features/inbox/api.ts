import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { pullPath, type PullRef } from '@orbit/api/github'
import { apiClient } from '@/api/client'
import { queryKeys } from '@/api/queryKeys'
import {
  listNotifications,
  readAllNotifications,
  readNotification,
} from '@orbit/api/generated/sdk.gen'
import type { ChatVoiceSummary, NotificationRecord } from '@orbit/api/generated/types.gen'
import { formatVoiceDuration } from '@/features/chat/lib/voiceNote'
import { fetchAllPages } from '@/api/pagination'
import { taskPath } from '@/lib/taskLinks'

function required<T>(data: T | undefined, message: string): T {
  if (data === undefined) throw new Error(message)
  return data
}

export function useNotifications(workspaceId: string, unread = false) {
  return useQuery({
    queryKey: queryKeys.notifications(workspaceId, unread),
    queryFn: async () => {
      const page = await fetchAllPages(async (cursor) => {
        const { data } = await listNotifications({
          client: apiClient,
          path: { workspace_id: workspaceId },
          query: { unread, chat_messages: true, mail: true, improvements: true, cursor, limit: 100 },
          throwOnError: true,
        })
        return required(data, 'Notifications response was empty.')
      })
      return page.items
    },
  })
}

/** The newest notifications (or the newest unread ones), for the bell's popover: one page, not the whole list. */
/** `more` is true when the server has more after this page. */
export function useLatestNotifications(workspaceId: string, { unread = false, limit }: { unread?: boolean; limit: number }) {
  return useQuery({
    // under the list's key, so what refreshes the inbox refreshes this
    queryKey: [...queryKeys.notifications(workspaceId, unread), 'latest', limit] as const,
    queryFn: async () => {
      const { data } = await listNotifications({
        client: apiClient,
        path: { workspace_id: workspaceId },
        query: { unread, chat_messages: true, mail: true, improvements: true, limit },
        throwOnError: true,
      })
      const page = required(data, 'Notifications response was empty.')
      return { items: page.items, more: Boolean(page.next_cursor) }
    },
  })
}

/** Whether the inbox has an unread notification: one row is enough to know. */
/** `enabled` is off for a guest: it has no Activity. */
export function useHasUnreadNotifications(workspaceId: string, enabled = true) {
  return useQuery({
    enabled,
    // under the list's key, so what refreshes the inbox refreshes this
    queryKey: [...queryKeys.notifications(workspaceId, true), 'any'] as const,
    queryFn: async () => {
      const { data } = await listNotifications({
        client: apiClient,
        path: { workspace_id: workspaceId },
        query: { unread: true, chat_messages: true, mail: true, improvements: true, limit: 1 },
        throwOnError: true,
      })
      return required(data, 'Notifications response was empty.').items.length > 0
    },
  })
}

export function useMarkNotificationRead(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (notificationId: string) => {
      const { data } = await readNotification({
        client: apiClient,
        path: { workspace_id: workspaceId, notification_id: notificationId },
        throwOnError: true,
      })
      return required(data, 'Read notification response was empty.')
    },
    // the dot goes at once in every list (the page, the bell's popover); the refresh after it confirms it
    onMutate: async (notificationId) => {
      const lists = { queryKey: [...queryKeys.workspace(workspaceId), 'notifications'] }
      // a refresh already on its way would bring the dot back
      await queryClient.cancelQueries(lists)
      const readAt = new Date().toISOString()
      const read = (items: NotificationRecord[]) =>
        items.map((item) => (item.id === notificationId && !item.read_at ? { ...item, read_at: readAt } : item))
      queryClient.setQueriesData(lists, (data: unknown) => {
        if (Array.isArray(data)) return read(data as NotificationRecord[])
        if (data && typeof data === 'object' && 'items' in data) return { ...data, items: read((data as { items: NotificationRecord[] }).items) }
        return data
      })
    },
    // after a failure too: the refresh puts the dot back
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.workspace(workspaceId) })
    },
  })
}

export function useMarkAllNotificationsRead(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async () => {
      const { data } = await readAllNotifications({
        client: apiClient,
        path: { workspace_id: workspaceId },
        throwOnError: true,
      })
      return required(data, 'Read-all response was empty.')
    },
    // Stay pending until the unread count refreshes, so the button does not re-enable for a moment.
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.workspace(workspaceId) }),
  })
}

/** The pull request a GitHub notice is about; it opens over the Inbox. */
export function notificationPull(notification: NotificationRecord): PullRef | null {
  if (!notification.kind.startsWith('github_')) return null
  const [owner, repo] = (notification.github_repository ?? '').split('/')
  return owner && repo && notification.github_pull_number ? { owner, repo, number: notification.github_pull_number } : null
}

/** Where a notification leads: the task, the page with the comment thread open, the page at the mention, the chat message (in its thread), the mail thread, the chat reports, or the pull request. */
export function notificationTarget(notification: NotificationRecord): string | null {
  if (notification.kind.startsWith('github_')) {
    const [owner, repo] = (notification.github_repository ?? '').split('/')
    return owner && repo && notification.github_pull_number ? pullPath({ owner, repo, number: notification.github_pull_number }) : null
  }
  if (notification.kind === 'chat_reported') return '/settings/reports'
  if (notification.kind === 'improvement_status') {
    return isImprovementReview(notification) ? `/admin/feedback?request=${encodeURIComponent(notification.improvement_request_id ?? '')}` : '/profile/suggestions'
  }
  if (notification.kind === 'mail_received' && notification.mail_thread_id) return `/mail/t/${notification.mail_thread_id}`
  if (notification.kind === 'mail_rules_failed') return '/settings/mail/providers'
  if ((notification.kind === 'chat_mentioned' || notification.kind === 'chat_message') && notification.chat_conversation_id) {
    const message = notification.chat_message_id ? `?m=${encodeURIComponent(notification.chat_message_id)}` : ''
    // a reply that shows only in its thread opens the thread at the reply
    const thread = notification.chat_thread_root_id ? `/thread/${notification.chat_thread_root_id}` : ''
    return `/chat/${notification.chat_conversation_id}${thread}${message}`
  }
  if (notification.kind === 'page_mentioned' && notification.page_id) {
    const block = notification.page_block_id ? `?block=${encodeURIComponent(notification.page_block_id)}` : ''
    return `/docs/${notification.page_id}${block}`
  }
  if (notification.kind === 'page_comment_mentioned' && notification.page_id) {
    const thread = notification.page_thread_id ? `?thread=${encodeURIComponent(notification.page_thread_id)}` : ''
    return `/docs/${notification.page_id}${thread}`
  }
  // the task page replaces the id with the identifier once the task loads
  return notification.task_id ? taskPath({ id: notification.task_id }) : null
}

/** Notices whose title names who acted (or Orbit's own notes): their second line is the body alone. */
const NAMED_IN_TITLE = new Set(['improvement_status', 'mail_rules_failed', 'chat_mentioned', 'chat_message', 'mail_received'])

/** The second line of a notice: the actor and the body. A notice that names who acted in its title (GitHub, chat,
 *  mail) shows the body alone. */
export function notificationLine(notification: NotificationRecord, body: string, actorName: string | undefined): string {
  if (!actorName || notification.kind.startsWith('github_') || NAMED_IN_TITLE.has(notification.kind)) return body
  return `${actorName} · ${body}`
}

/** Mentions in task comments and descriptions, page comments, page bodies and chat. */
export function isMention(notification: NotificationRecord): boolean {
  return ['comment_mentioned', 'description_mentioned', 'page_comment_mentioned', 'page_mentioned', 'chat_mentioned'].includes(
    notification.kind,
  )
}

/** The name of an author who is not a member: a customer's email address (support email), or a GitHub login. */
export function externalActorName(login: string): string {
  return login.includes('@') ? login : `${login} (GitHub)`
}

/** Who caused a notification: a member, the GitHub author of a note from GitHub, or a customer who emailed. */
export function notificationActor(
  notification: NotificationRecord,
  members: readonly { id: string; name: string }[] | undefined,
): { id?: string; name: string } | undefined {
  // the agent that builds suggestions has no Orbit user: "Orbit"
  // Orbit's own notes have no Orbit user: "Orbit"
  if ((notification.kind === 'improvement_status' || notification.kind === 'mail_rules_failed') && notification.actor_github_login) return { name: notification.actor_github_login }
  if (notification.actor_github_login) return { name: externalActorName(notification.actor_github_login) }
  return members?.find((member) => member.id === notification.actor_user_id)
}

/** The start of a chat message as an Activity line (`chat_preview`, untrusted plain text): names for the mention tokens
 *  (`people`: the members the reader knows), no Markdown marks, one line, short. */
export function chatPreviewLine(body: string, people: readonly { id: string; name: string }[] = []): string {
  const text = body
    .replace(/<@([^<>\s]+)>/g, (_token, userId: string) => `@${people.find((person) => person.id === userId)?.name ?? 'someone'}`)
    .replace(/<#[^<>\s]+>/g, '#channel')
    .replace(/<!(channel|here)>/g, '@$1')
    .replace(/\*\*|__|~~|`/g, '')
    .replace(/\[([^\]]*)\]\([^)\s]*\)/g, '$1')
    .replace(/^[ \t]*(#{1,6}\s+|>\s?|[-*+]\s+)/gm, '')
    .replace(/\s+/g, ' ')
    .trim()
  return text.length > 140 ? `${text.slice(0, 139)}…` : text
}

export function notificationCopy(notification: NotificationRecord, pageTitle?: string, actorName?: string, people?: readonly { id: string; name: string }[]): { title: string; body: string } {
  if (notification.kind.startsWith('github_')) {
    // a member who connected that GitHub account, else the GitHub login
    const who = actorName ?? 'Someone'
    const body = `${notification.github_repository ?? ''}#${notification.github_pull_number ?? ''}`
    if (notification.kind === 'github_review_requested') return { title: `${who} asked for your review`, body }
    if (notification.kind === 'github_merged') return { title: `${who} merged your pull request`, body }
    if (notification.github_review_state === 'approved') return { title: `${who} approved your pull request`, body }
    if (notification.github_review_state === 'changes_requested') return { title: `${who} requested changes`, body }
    return { title: `${who} commented on your pull request`, body }
  }
  // A voice note says so, with the start of its transcript once it is ready.
  // Else the start of the message (the server sends it only while the reader may read it), or a hint to open it.
  const voice = notification.chat_voice ? voiceNoticeLine(notification.chat_voice) : null
  const preview = voice ?? (notification.chat_preview ? chatPreviewLine(notification.chat_preview, people) : '')
  if (notification.kind === 'chat_mentioned') {
    return { title: `${actorName ?? 'Someone'} mentioned you in chat`, body: preview || 'Open the conversation to see the message.' }
  }
  if (notification.kind === 'chat_message' && notification.chat_thread_root_id) {
    return { title: `${actorName ?? 'Someone'} replied in a thread`, body: preview || 'Open the thread to see the reply.' }
  }
  if (notification.kind === 'chat_message') {
    return { title: `${actorName ?? 'Someone'} sent you a message`, body: preview || 'Open the conversation to see the message.' }
  }
  if (notification.kind === 'mail_received') {
    return { title: `New email from ${notification.actor_github_login ?? 'someone'}`, body: notification.mail_subject?.trim() || 'Open Mail to read it.' }
  }
  if (notification.kind === 'mail_rules_failed') {
    return { title: `Cloudflare rules missing on ${notification.mail_domain_name ?? 'a mail domain'}`, body: 'Mail to some addresses bounces. Open Settings → Mail → Providers and choose Retry.' }
  }
  if (notification.kind === 'improvement_status' && isImprovementReview(notification)) {
    // the text is untrusted; React shows it as plain text
    return { title: `${notification.improvement_author_name ?? actorName ?? 'Someone'} suggested: ${notification.improvement_text ?? 'a change'}`, body: 'Open Feedback & fixes to approve or decline it.' }
  }
  if (notification.kind === 'improvement_status') {
    // the note is untrusted text; React shows it as plain text
    return { title: `Your suggestion is ${improvementStatusWords(notification.improvement_status)}`, body: notification.improvement_note || 'Open My suggestions to see it.' }
  }
  if (notification.kind === 'chat_reported') {
    return { title: `${actorName ?? 'Someone'} reported a chat message`, body: 'Open the reports to see the message.' }
  }
  if (notification.kind === 'page_mentioned') {
    const page = pageTitle === undefined ? 'a page' : `“${pageTitle.trim() || 'Untitled'}”`
    return { title: `${actorName ?? 'Someone'} mentioned you in ${page}`, body: 'Open the page to see where.' }
  }
  if (notification.kind === 'page_comment_mentioned') {
    const page = pageTitle === undefined ? 'a page' : `“${pageTitle.trim() || 'Untitled'}”`
    return { title: 'You were mentioned in a comment', body: `Someone mentioned you in a comment on ${page}.` }
  }
  if (notification.kind === 'comment_mentioned') {
    return { title: 'You were mentioned', body: 'Someone mentioned you in a task comment.' }
  }
  if (notification.kind === 'description_mentioned') {
    return { title: 'You were mentioned', body: 'Someone mentioned you in a task description.' }
  }
  if (notification.kind === 'task_commented' && notification.actor_github_login?.includes('@')) {
    return { title: `New email from ${notification.actor_github_login}`, body: 'Open the ticket to read it.' }
  }
  if (notification.kind === 'task_commented') {
    return { title: `${actorName ?? 'Someone'} commented on a task you follow`, body: 'Open the task to read the comment.' }
  }
  if (notification.kind === 'task_status_changed') {
    return { title: `${actorName ?? 'Someone'} changed the status of a task you follow`, body: 'Open the task to see its status.' }
  }
  return { title: 'You were assigned a task', body: 'A task was assigned to you.' }
}

/** An installation admin's item about someone else's suggestion that waits for approval (not the author's own). */
function isImprovementReview(notification: NotificationRecord): boolean {
  return notification.kind === 'improvement_status' && !!notification.improvement_author_id && notification.improvement_author_id !== notification.recipient_user_id
}

/** How a notice names a suggestion's status ("Your suggestion is live"). */
function improvementStatusWords(status: string | null | undefined): string {
  switch (status) {
    case 'pending_approval':
      return 'waiting for approval'
    case 'new':
      return 'approved'
    case 'building':
      return 'being built'
    case 'review':
      return 'in review'
    case 'live':
      return 'live'
    case 'declined':
      return 'declined'
    default:
      return 'updated'
  }
}

/** "🎤 Voice note (0:42)", and the start of the transcript when it is ready. */
export function voiceNoticeLine(voice: ChatVoiceSummary): string {
  const line = `🎤 Voice note (${formatVoiceDuration(voice.duration_ms)})`
  const words = voice.transcript?.trim().replace(/\s+/g, ' ')
  return words ? `${line}: ${words.length > 120 ? `${words.slice(0, 119)}…` : words}` : line
}
