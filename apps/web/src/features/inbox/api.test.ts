import { expect, test } from 'bun:test'
import type { NotificationRecord } from '@orbit/api/generated/types.gen'
import { chatPreviewLine, isMention, notificationActor, notificationCopy, notificationLine, notificationTarget, voiceNoticeLine } from './api'

const base: NotificationRecord = {
  id: 'n1',
  workspace_id: 'w1',
  recipient_user_id: 'u1',
  actor_user_id: 'u2',
  kind: 'chat_mentioned',
  created_at: '2026-10-02T08:00:00Z',
}

test('a chat mention opens the conversation at the message', () => {
  const notification = { ...base, chat_conversation_id: 'c1', chat_message_id: 'm 1' }
  expect(notificationTarget(notification)).toBe('/chat/c1?m=m%201')
  expect(isMention(notification)).toBe(true)
  // Without its conversation there is nowhere to go.
  expect(notificationTarget(base)).toBeNull()
})

test('a description mention is a mention that opens the task', () => {
  const notification = { kind: 'description_mentioned', task_id: 'task-1' } as NotificationRecord
  expect(isMention(notification)).toBe(true)
  expect(notificationTarget(notification)).toBe('/tasks/task-1')
  expect(notificationCopy(notification).body).toBe('Someone mentioned you in a task description.')
})

test('GitHub notices open the pull request and say who did what', () => {
  const github = { kind: 'github_review', github_repository: 'acme/repo', github_pull_number: 12, actor_github_login: 'octo', github_review_state: 'approved' } as NotificationRecord
  expect(notificationTarget(github)).toBe('/tasks/pulls/acme/repo/12')
  const who = notificationActor(github, [])?.name
  expect(who).toBe('octo (GitHub)')
  expect(notificationCopy(github, undefined, who)).toEqual({ title: 'octo (GitHub) approved your pull request', body: 'acme/repo#12' })
  expect(notificationCopy({ ...github, github_review_state: 'changes_requested' }, undefined, 'Ada').title).toBe('Ada requested changes')
  expect(notificationCopy({ ...github, github_review_state: 'commented' }, undefined, 'Ada').title).toBe('Ada commented on your pull request')
  expect(notificationCopy({ ...github, kind: 'github_review_requested', github_review_state: null }, undefined, 'Ada').title).toBe('Ada asked for your review')
  expect(notificationCopy({ ...github, kind: 'github_merged', github_review_state: null }, undefined, 'Ada').title).toBe('Ada merged your pull request')
  expect(isMention(github)).toBe(false)
})

test('the second line names the actor, except for GitHub notices (their title names who acted)', () => {
  const task = { ...base, kind: 'task_assigned' } as NotificationRecord
  expect(notificationLine(task, 'Body', 'Ada')).toBe('Ada · Body')
  expect(notificationLine({ ...task, kind: 'github_review' }, 'acme/repo#12', 'Bob')).toBe('acme/repo#12')
  expect(notificationLine(task, 'Body', undefined)).toBe('Body')
  // chat and mail items name the sender in the title: the line is the preview alone
  expect(notificationLine({ ...task, kind: 'chat_message' }, 'hi', 'Ada')).toBe('hi')
  expect(notificationLine({ ...task, kind: 'mail_received' }, 'Order 5040', 'ann@sender.test')).toBe('Order 5040')
})

test('a chat item previews its message: mention names, no Markdown marks, one short line', () => {
  const dm = { ...base, kind: 'chat_message', chat_conversation_id: 'c1', chat_message_id: 'm1', chat_preview: '**Hi** <@u2>, see <#c9> and [the doc](https://x.test)\n- now' } as NotificationRecord
  expect(notificationCopy(dm, undefined, 'Nora', [{ id: 'u2', name: 'Ada' }])).toEqual({ title: 'Nora sent you a message', body: 'Hi @Ada, see #channel and the doc now' })
  expect(chatPreviewLine('<@u3> <!here>')).toBe('@someone @here')
  expect(chatPreviewLine('x'.repeat(200))).toHaveLength(140)
  // nothing to show (a file only): the hint stays
  expect(notificationCopy({ ...dm, chat_preview: '  ' }).body).toBe('Open the conversation to see the message.')
})

test('a chat report opens the reports page and names the reporter', () => {
  const report = { ...base, kind: 'chat_reported', chat_report_id: 'r1' } satisfies NotificationRecord
  expect(notificationTarget(report)).toBe('/settings/reports')
  expect(notificationCopy(report, undefined, 'Ada')).toEqual({ title: 'Ada reported a chat message', body: 'Open the reports to see the message.' })
  expect(isMention(report)).toBe(false)
})

test('a direct message or a thread reply opens its conversation or thread at the message', () => {
  const dm = { ...base, kind: 'chat_message', chat_conversation_id: 'c1', chat_message_id: 'm1' }
  expect(notificationTarget(dm)).toBe('/chat/c1?m=m1')
  expect(notificationCopy(dm, undefined, 'Nora')).toEqual({ title: 'Nora sent you a message', body: 'Open the conversation to see the message.' })
  const reply = { ...dm, chat_thread_root_id: 'r1' }
  expect(notificationTarget(reply)).toBe('/chat/c1/thread/r1?m=m1')
  expect(notificationCopy(reply, undefined, 'Muse').title).toBe('Muse replied in a thread')
  expect(isMention(reply)).toBe(false)
  // a mention in a thread opens the thread too
  expect(notificationTarget({ ...reply, kind: 'chat_mentioned' })).toBe('/chat/c1/thread/r1?m=m1')
})

test('a chat item with a voice note shows its length and the start of its transcript', () => {
  const base = { id: 'n1', workspace_id: 'w', recipient_user_id: 'u', kind: 'chat_message', chat_conversation_id: 'c', created_at: 1 } as unknown as Parameters<typeof notificationCopy>[0]
  expect(notificationCopy({ ...base, chat_voice: { duration_ms: 42_400, transcript: null } }, undefined, 'Ada')).toEqual({ title: 'Ada sent you a message', body: '🎤 Voice note (0:42)' })
  expect(notificationCopy({ ...base, chat_voice: { duration_ms: 61_000, transcript: ' Ship  the\nreport ' } }).body).toBe('🎤 Voice note (1:01): Ship the report')
  expect(voiceNoticeLine({ duration_ms: 1000, transcript: 'x'.repeat(200) })).toHaveLength('🎤 Voice note (0:01): '.length + 120)
  expect(notificationCopy(base).body).toBe('Open the conversation to see the message.')
})

test('a new mail item names the sender and opens the mail thread', () => {
  const mail = { ...base, kind: 'mail_received', actor_user_id: null, actor_github_login: 'ann@sender.test', mail_thread_id: 'th1' } as NotificationRecord
  expect(notificationTarget(mail)).toBe('/mail/t/th1')
  expect(notificationActor(mail, [])?.name).toBe('ann@sender.test')
  expect(notificationCopy(mail)).toEqual({ title: 'New email from ann@sender.test', body: 'Open Mail to read it.' })
  expect(notificationCopy({ ...mail, mail_subject: 'Order 5040: shipping update' }).body).toBe('Order 5040: shipping update')
  expect(isMention(mail)).toBe(false)
})
