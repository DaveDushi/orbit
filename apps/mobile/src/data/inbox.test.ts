import { expect, test } from 'bun:test'

import { isMention, notificationActor, notificationCopy, notificationLine, notificationTarget } from './inbox'
import type { NotificationRecord } from './orbit'

const notification = (fields: Partial<NotificationRecord>): NotificationRecord => ({
  id: 'n1',
  kind: 'task_assigned',
  actor_user_id: 'ada',
  recipient_user_id: 'me',
  workspace_id: 'w',
  created_at: '2026-10-23T10:00:00Z',
  ...fields,
})

test('a notification leads to its conversation, page or task', () => {
  expect(notificationTarget(notification({ task_id: 't1' }))).toBe('/tasks/t1')
  expect(notificationTarget(notification({ kind: 'chat_mentioned', chat_conversation_id: 'c1', chat_message_id: 'm1' }))).toBe('/chat/c1?message=m1')
  expect(notificationTarget(notification({ kind: 'chat_mentioned', chat_conversation_id: 'c1', chat_message_id: null }))).toBe('/chat/c1')
  expect(notificationTarget(notification({ kind: 'page_mentioned', page_id: 'p1' }))).toBe('/docs/p1')
  expect(notificationTarget(notification({}))).toBe(null)
})

test('copy names the actor and the page like the web', () => {
  expect(notificationCopy(notification({ kind: 'chat_mentioned' }), undefined, 'Ada')).toEqual({ title: 'Ada mentioned you in chat', body: 'Open the conversation to see the message.' })
  expect(notificationCopy(notification({ kind: 'page_mentioned' }), ' ', 'Ada').title).toBe('Ada mentioned you in “Untitled”')
  expect(notificationCopy(notification({ kind: 'page_comment_mentioned' }), 'Roadmap', 'Ada').body).toBe('Someone mentioned you in a comment on “Roadmap”.')
  expect(notificationCopy(notification({ kind: 'comment_mentioned' }), undefined, undefined).body).toBe('Someone mentioned you in a task comment.')
  expect(notificationCopy(notification({}), undefined, 'Ada')).toEqual({ title: 'You were assigned a task', body: 'A task was assigned to you.' })
})

test('mentions are every mention kind, not assignments', () => {
  expect(isMention(notification({ kind: 'page_mentioned' }))).toBe(true)
  expect(isMention(notification({ kind: 'task_assigned' }))).toBe(false)
})

test('GitHub notices open the pull request and use the web wording', () => {
  const github = notification({ kind: 'github_review', github_repository: 'acme/repo', github_pull_number: 12, actor_user_id: null, actor_github_login: 'octo', github_review_state: 'approved' })
  expect(notificationTarget(github)).toBe('/pulls/acme/repo/12')
  const who = notificationActor(github, [])?.name
  expect(notificationCopy(github, undefined, who)).toEqual({ title: 'octo (GitHub) approved your pull request', body: 'acme/repo#12' })
  expect(notificationCopy({ ...github, kind: 'github_review_requested' }, undefined, 'Ada').title).toBe('Ada asked for your review')
  expect(notificationCopy({ ...github, kind: 'github_merged' }, undefined, 'Ada').title).toBe('Ada merged your pull request')
  expect(isMention(github)).toBe(false)
})

test('the second line names the actor, except for GitHub notices', () => {
  expect(notificationLine(notification({}), 'Body', 'Ada')).toBe('Ada · Body')
  expect(notificationLine(notification({ kind: 'github_review' }), 'acme/repo#12', 'Bob')).toBe('acme/repo#12')
})

test('a chat report opens the reports and names the reporter', () => {
  const reported = notification({ kind: 'chat_reported', chat_report_id: 'r1' })
  expect(notificationTarget(reported)).toBe('/settings/reports')
  expect(notificationCopy(reported, undefined, 'Ada')).toEqual({ title: 'Ada reported a chat message', body: 'Open the reports to see the message.' })
  expect(isMention(reported)).toBe(false)
})

test('a direct message or a thread reply opens its conversation or thread', () => {
  const dm = notification({ kind: 'chat_message', chat_conversation_id: 'c1', chat_message_id: 'm1' })
  expect(notificationTarget(dm)).toBe('/chat/c1?message=m1')
  expect(notificationCopy(dm, undefined, 'Nora')).toEqual({ title: 'Nora sent you a message', body: 'Open the conversation to see the message.' })
  const reply = { ...dm, chat_thread_root_id: 'r1' }
  expect(notificationTarget(reply)).toBe('/chat/thread/r1')
  expect(notificationCopy(reply, undefined, 'Muse').title).toBe('Muse replied in a thread')
  expect(notificationTarget({ ...reply, kind: 'chat_mentioned' })).toBe('/chat/thread/r1')
})

test('a chat item previews its message and a mail item its subject, with the sender in the title only', () => {
  const dm = notification({ kind: 'chat_message', chat_conversation_id: 'c1', chat_message_id: 'm1', chat_preview: '**Hi** <@u2>, see <#c9>' })
  expect(notificationCopy(dm, undefined, 'Nora', [{ id: 'u2', name: 'Ada' }])).toEqual({ title: 'Nora sent you a message', body: 'Hi @Ada, see #channel' })
  expect(notificationLine(dm, 'Hi', 'Nora')).toBe('Hi')
  const mail = notification({ kind: 'mail_received', actor_user_id: null, actor_github_login: 'ann@sender.test', mail_subject: 'Order 5040' })
  expect(notificationCopy(mail, undefined, 'ann@sender.test')).toEqual({ title: 'New email from ann@sender.test', body: 'Order 5040' })
})

test('a chat item with a voice note shows its length and the start of its transcript', () => {
  const base = { id: 'n1', workspace_id: 'w', recipient_user_id: 'u', kind: 'chat_message', chat_conversation_id: 'c', created_at: 1 } as unknown as Parameters<typeof notificationCopy>[0]
  expect(notificationCopy({ ...base, chat_voice: { duration_ms: 42_400, transcript: null } }, undefined, 'Ada').body).toBe('🎤 Voice note (0:42)')
  expect(notificationCopy({ ...base, chat_voice: { duration_ms: 3000, transcript: 'Ship it' } }, undefined, undefined).body).toBe('🎤 Voice note (0:03): Ship it')
  expect(notificationCopy(base, undefined, undefined).body).toBe('Open the conversation to see the message.')
})
