import type { MailFolder } from '@orbit/api/generated/types.gen'

/**
 * Every TanStack Query key of the app. The resource comes first and the workspace second, so a prefix such as
 * `['task', workspaceId]` reaches every task detail of one workspace.
 */
export const keys = {
  workspaces: ['workspaces'] as const,
  /** The number on the app icon: unread chat and inbox of every workspace (`GET /api/v1/push/badge`). */
  appBadge: ['app-badge'] as const,
  tasks: (workspaceId: string) => ['tasks', workspaceId] as const,
  /** A server view (`mine`, `my_week` …) or a Home card query, under the `tasks` prefix so task changes reach it. */
  taskView: (workspaceId: string, view: string) => ['tasks', workspaceId, view] as const,
  /** The task list's quick search (ids that match), under the `tasks` prefix so task changes refresh it. */
  taskSearchIds: (workspaceId: string) => ['tasks', workspaceId, 'search-ids'] as const,
  taskActivity: (workspaceId: string, taskId: string) => ['task-activity', workspaceId, taskId] as const,
  /** A filter's tasks (`POST /tasks/query`, the body as JSON) and the task trash, under `tasks` so task changes reach them. */
  taskQuery: (workspaceId: string, body: string) => ['tasks', workspaceId, 'query', body] as const,
  taskTrash: (workspaceId: string) => ['tasks', workspaceId, 'trash'] as const,
  /** Saved task views; one view's detail is under the list's prefix. */
  views: (workspaceId: string) => ['views', workspaceId] as const,
  view: (workspaceId: string, viewId: string) => ['views', workspaceId, viewId] as const,
  task: (workspaceId: string, taskId: string) => ['task', workspaceId, taskId] as const,
  comments: (workspaceId: string, taskId: string) => ['comments', workspaceId, taskId] as const,
  projects: (workspaceId: string) => ['projects', workspaceId] as const,
  statuses: (workspaceId: string) => ['statuses', workspaceId] as const,
  members: (workspaceId: string) => ['members', workspaceId] as const,
  labels: (workspaceId: string) => ['labels', workspaceId] as const,
  milestones: (workspaceId: string, projectId: string) => ['milestones', workspaceId, projectId] as const,
  cycles: (workspaceId: string, projectId: string) => ['cycles', workspaceId, projectId] as const,
  conversations: (workspaceId: string) => ['conversations', workspaceId] as const,
  chatCategories: (workspaceId: string) => ['chat-categories', workspaceId] as const,
  chatStates: (workspaceId: string) => ['chat-states', workspaceId] as const,
  /** Read receipts of one DM or group DM: how far its other members got. */
  chatReceipts: (workspaceId: string, conversationId: string) => ['chat-receipts', workspaceId, conversationId] as const,
  /** The user's "Send read receipts". */
  readReceipts: (workspaceId: string) => ['chat-read-receipts', workspaceId] as const,
  /** The workspace's custom emoji, which chat events change. */
  chatEmoji: (workspaceId: string) => ['chat-emoji', workspaceId] as const,
  messages: (workspaceId: string, conversationId: string) => ['messages', workspaceId, conversationId] as const,
  /** The reader's taps and form sends on one card of the agent. */
  sentActions: (workspaceId: string, messageId: string) => ['chat-sent-actions', workspaceId, messageId] as const,
  notifications: (workspaceId: string) => ['notifications', workspaceId] as const,
  unreadNotifications: (workspaceId: string) => ['notifications', workspaceId, 'unread'] as const,
  pages: (workspaceId: string) => ['pages', workspaceId] as const,
  drive: (workspaceId: string) => ['drive', workspaceId] as const,
  /** A Drive folder's items (`top`: the top level). */
  driveChildren: (workspaceId: string, parentId: string | null) => ['drive', workspaceId, 'children', parentId ?? 'top'] as const,
  driveNode: (workspaceId: string, nodeId: string) => ['drive', workspaceId, 'node', nodeId] as const,
  page: (workspaceId: string, pageId: string) => ['page', workspaceId, pageId] as const,
  teamspaces: (workspaceId: string) => ['teamspaces', workspaceId] as const,
  /** A docs database: its properties, views and rows. */
  database: (workspaceId: string, databaseId: string) => ['database', workspaceId, databaseId] as const,
}

/**
 * Which threads a mail list shows (the web's `ThreadFilter`). Without `folder`: the inbox, or with `labelId` or
 * `starred` the inbox and the archive, or with `sent` every folder but the trash. Without `mailboxId`: every mailbox.
 */
export interface ThreadFilter {
  mailboxId?: string
  folder?: MailFolder
  labelId?: string
  starred?: boolean
  sent?: boolean
  unread?: boolean
}

/**
 * The mail keys, as the web's: outside `workspaceDataKeys`, since mail has its own live topic (`mail`), so a task or
 * page change does not read the mail again.
 */
export const mailKeys = {
  all: (workspaceId: string) => ['mail', workspaceId] as const,
  me: (workspaceId: string) => ['mail', workspaceId, 'me'] as const,
  counts: (workspaceId: string) => ['mail', workspaceId, 'counts'] as const,
  /** Prefix of every thread list: the folder and label lists and the searches. */
  lists: (workspaceId: string) => ['mail', workspaceId, 'list'] as const,
  threads: (workspaceId: string, filter: ThreadFilter) => ['mail', workspaceId, 'list', 'threads', filter] as const,
  search: (workspaceId: string, query: string) => ['mail', workspaceId, 'list', 'search', query] as const,
  threadDetails: (workspaceId: string) => ['mail', workspaceId, 'thread'] as const,
  thread: (workspaceId: string, threadId: string) => ['mail', workspaceId, 'thread', threadId] as const,
  drafts: (workspaceId: string) => ['mail', workspaceId, 'drafts'] as const,
  draft: (workspaceId: string, draftId: string) => ['mail', workspaceId, 'draft', draftId] as const,
  outbound: (workspaceId: string, view: 'scheduled' | 'outbox') => ['mail', workspaceId, 'outbound', view] as const,
  outboundAll: (workspaceId: string) => ['mail', workspaceId, 'outbound'] as const,
  fromAddresses: (workspaceId: string, threadId?: string) => ['mail', workspaceId, 'from-addresses', threadId ?? null] as const,
  contacts: (workspaceId: string, query: string) => ['mail', workspaceId, 'contacts', query] as const,
  sendPolicy: (workspaceId: string) => ['mail', workspaceId, 'send-policy'] as const,
  /** Outside `all`: a resync must not fetch a new document for a message on screen. */
  view: (workspaceId: string, messageId: string, loadImages: boolean) => ['mail-view', workspaceId, messageId, loadImages ? 'images' : 'blocked'] as const,
}

export type QueryKey = readonly string[]

/**
 * What the workspace events socket refreshes: everything but chat, which has its own live socket. Members and
 * notifications are in it, as on the web, where the event refreshes the whole workspace. `billing` is the trial or
 * subscription banner, `workspace` the agent's routines and scripts, and `agent` the agents, skills and agent tools
 * (keyed `['agent', <part>, workspaceId]`).
 */
export function workspaceDataKeys(workspaceId: string): QueryKey[] {
  return [
    ...(['tasks', 'task', 'comments', 'task-activity', 'projects', 'statuses', 'labels', 'milestones', 'cycles', 'members', 'workspace-profile', 'notifications', 'pages', 'page', 'teamspaces', 'drive', 'billing', 'workspace', 'views', 'home-layout', 'apps', 'managed-apps', 'agent-memory', 'workspace-exports', 'database'] as const).map(
      (resource) => [resource, workspaceId],
    ),
    ['agent'],
  ]
}

/** What a chat resync refetches. */
export function chatKeys(workspaceId: string): QueryKey[] {
  return [keys.conversations(workspaceId), keys.chatCategories(workspaceId), keys.chatStates(workspaceId), keys.chatEmoji(workspaceId), ['chat-stickers', workspaceId], ['messages', workspaceId], ['chat-receipts', workspaceId]]
}
