import type { NotificationRecord } from './orbit'
import { pullRoute } from './pull-route'
import { voiceNoticeLine } from './voice-note'

/** Where a notification leads in the app: the pull request, the chat message in its conversation, the page, the task or the chat reports, as on the web. */
export function notificationTarget(notification: NotificationRecord): string | null {
  if (notification.kind.startsWith('github_')) {
    const [owner, repo] = (notification.github_repository ?? '').split('/')
    return owner && repo && notification.github_pull_number ? pullRoute({ owner, repo, number: notification.github_pull_number }) : null
  }
  if ((notification.kind === 'chat_mentioned' || notification.kind === 'chat_message') && notification.chat_conversation_id) {
    // a reply that shows only in its thread opens the thread
    if (notification.chat_thread_root_id) return `/chat/thread/${notification.chat_thread_root_id}`
    const message = notification.chat_message_id ? `?message=${encodeURIComponent(notification.chat_message_id)}` : ''
    return `/chat/${notification.chat_conversation_id}${message}`
  }
  if (notification.kind === 'chat_reported') return '/settings/reports'
  if (notification.kind === 'improvement_status') return isImprovementReview(notification) ? '/settings/admin/feedback' : '/settings/suggestions'
  if (notification.page_id) return `/docs/${notification.page_id}`
  return notification.task_id ? `/tasks/${notification.task_id}` : null
}

/** The second line of a notice (the web's `notificationLine`): the actor and the body, except for GitHub notices
 *  (their title names who acted). */
export function notificationLine(notification: NotificationRecord, body: string, actorName: string | undefined): string {
  if (!actorName || notification.kind.startsWith('github_') || notification.kind === 'improvement_status') return body
  return `${actorName} · ${body}`
}

/** The Activity "Mentions" tab. */
export const isMention = (notification: NotificationRecord) =>
  ['comment_mentioned', 'description_mentioned', 'page_comment_mentioned', 'page_mentioned', 'chat_mentioned'].includes(notification.kind)

/** Who caused a notification: a member, or the GitHub author of a note from GitHub (as on the web). */
export function notificationActor(
  notification: NotificationRecord,
  people: readonly { id: string; name: string }[],
): { id?: string; name: string } | undefined {
  // the agent that builds suggestions has no Orbit user: "Orbit"
  if (notification.kind === 'improvement_status' && notification.actor_github_login) return { name: notification.actor_github_login }
  // the author of a suggestion need not be a member of this workspace
  if (isImprovementReview(notification) && notification.improvement_author_name) {
    return people.find((person) => person.id === notification.actor_user_id) ?? { id: notification.actor_user_id ?? undefined, name: notification.improvement_author_name }
  }
  if (notification.actor_github_login) return { name: `${notification.actor_github_login} (GitHub)` }
  return people.find((person) => person.id === notification.actor_user_id)
}

/** The web inbox's wording (`notificationCopy` in `features/inbox/api.ts`). */
export function notificationCopy(notification: NotificationRecord, pageTitle: string | undefined, actorName: string | undefined): { title: string; body: string } {
  const actor = actorName ?? 'Someone'
  const page = pageTitle === undefined ? 'a page' : `“${pageTitle.trim() || 'Untitled'}”`
  if (notification.kind.startsWith('github_')) {
    // a member who connected that GitHub account, else the GitHub login
    const who = actor
    const body = `${notification.github_repository ?? ''}#${notification.github_pull_number ?? ''}`
    if (notification.kind === 'github_review_requested') return { title: `${who} asked for your review`, body }
    if (notification.kind === 'github_merged') return { title: `${who} merged your pull request`, body }
    if (notification.github_review_state === 'approved') return { title: `${who} approved your pull request`, body }
    if (notification.github_review_state === 'changes_requested') return { title: `${who} requested changes`, body }
    return { title: `${who} commented on your pull request`, body }
  }
  // a voice note says so, with the start of its transcript once it is ready
  const voice = notification.chat_voice ? voiceNoticeLine(notification.chat_voice) : null
  switch (notification.kind) {
    case 'chat_mentioned':
      return { title: `${actor} mentioned you in chat`, body: voice ?? 'Open the conversation to see the message.' }
    case 'chat_message':
      return notification.chat_thread_root_id
        ? { title: `${actor} replied in a thread`, body: voice ?? 'Open the thread to see the reply.' }
        : { title: `${actor} sent you a message`, body: voice ?? 'Open the conversation to see the message.' }
    case 'chat_reported':
      return { title: `${actor} reported a chat message`, body: 'Open the reports to see the message.' }
    case 'page_mentioned':
      return { title: `${actor} mentioned you in ${page}`, body: 'Open the page to see where.' }
    case 'page_comment_mentioned':
      return { title: 'You were mentioned in a comment', body: `Someone mentioned you in a comment on ${page}.` }
    case 'comment_mentioned':
      return { title: 'You were mentioned', body: 'Someone mentioned you in a task comment.' }
    case 'description_mentioned':
      return { title: 'You were mentioned', body: 'Someone mentioned you in a task description.' }
    case 'task_commented':
      return { title: `${actor} commented on a task you follow`, body: 'Open the task to read the comment.' }
    case 'task_status_changed':
      return { title: `${actor} changed the status of a task you follow`, body: 'Open the task to see its status.' }
    case 'improvement_status':
      // an installation admin's item: someone else's suggestion waits for approval (the text is untrusted, plain text)
      if (isImprovementReview(notification)) {
        return { title: `${notification.improvement_author_name ?? actor} suggested: ${notification.improvement_text ?? 'a change'}`, body: 'Open Feedback & fixes to approve or decline it.' }
      }
      // the note is untrusted text, shown as plain text
      return { title: `Your suggestion is ${improvementStatusWords(notification.improvement_status)}`, body: notification.improvement_note || 'Open My suggestions to see it.' }
    default:
      return { title: 'You were assigned a task', body: 'A task was assigned to you.' }
  }
}

/** An installation admin's item about someone else's suggestion that waits for approval (as on the web). */
export function isImprovementReview(notification: NotificationRecord): boolean {
  return notification.kind === 'improvement_status' && !!notification.improvement_author_id && notification.improvement_author_id !== notification.recipient_user_id
}

/** How a notice names a suggestion's status ("Your suggestion is live"), as on the web. */
export function improvementStatusWords(status: string | null | undefined): string {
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
