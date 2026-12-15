import { expect, test } from 'bun:test'

import { improvementContext } from './improvements'

test('the context passes the server check: no space in the revision, a whole-number viewport', () => {
  expect(improvementContext('/chat/c1', 390.4, 844, '1.0.0')).toEqual({ path: '/chat/c1', viewport: '390x844', revision: 'ios-app-1.0.0' })
  expect(improvementContext('tasks', 0, 844.6, undefined)).toEqual({ path: '/tasks', viewport: '1x845', revision: 'ios-app-development' })
  const odd = improvementContext('/a b', 390, 844, '1.0 beta+2')
  expect(odd.path).toBe('/ab')
  expect(odd.revision).toMatch(/^[\w.-]+$/)
})

test('admins see the requests that wait for approval first; authors may withdraw until the agent starts', async () => {
  const { adminOrder, mayWithdraw } = await import('./improvements')
  const request = (id: string, status: 'pending_approval' | 'new' | 'live') => ({ id, status }) as Parameters<typeof adminOrder>[0][number]
  expect(adminOrder([request('a', 'live'), request('b', 'pending_approval'), request('c', 'new')]).map((item) => item.id)).toEqual(['b', 'a', 'c'])
  expect((['pending_approval', 'new', 'building', 'review', 'live', 'declined'] as const).map((status) => mayWithdraw({ status }))).toEqual([true, true, false, false, false, false])
})

test('a status change notice names the status, shows the note and opens My suggestions', async () => {
  const { notificationCopy, notificationTarget, notificationActor, notificationLine } = await import('./inbox')
  const { appPathOf } = await import('./push')
  const notice = { kind: 'improvement_status', improvement_status: 'review', improvement_note: 'Screenshots sent', actor_github_login: 'Orbit' } as Parameters<typeof notificationCopy>[0]
  expect(notificationCopy(notice, undefined, 'Orbit')).toEqual({ title: 'Your suggestion is in review', body: 'Screenshots sent' })
  expect(notificationTarget(notice)).toBe('/settings/suggestions')
  expect(notificationActor(notice, [])).toEqual({ name: 'Orbit' })
  expect(notificationLine(notice, 'Screenshots sent', 'Orbit')).toBe('Screenshots sent')
  expect(appPathOf('/profile/suggestions')).toBe('/settings/suggestions')
})

test("an admin's notice about a member's suggestion names the author and opens Feedback & fixes", async () => {
  const { notificationCopy, notificationTarget } = await import('./inbox')
  const { appPathOf } = await import('./push')
  const notice = { kind: 'improvement_status', recipient_user_id: 'admin', actor_user_id: 'erol', improvement_author_id: 'erol', improvement_author_name: 'Erol', improvement_text: 'Show due dates', improvement_status: 'pending_approval' } as Parameters<typeof notificationCopy>[0]
  expect(notificationCopy(notice, undefined, undefined)).toEqual({ title: 'Erol suggested: Show due dates', body: 'Open Feedback & fixes to approve or decline it.' })
  expect(notificationTarget(notice)).toBe('/settings/admin/feedback')
  expect(appPathOf('/admin/feedback?request=r1')).toBe('/settings/admin/feedback')
})
