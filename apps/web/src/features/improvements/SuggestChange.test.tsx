import { expect, test } from 'bun:test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { improvementBody, screenshotProblem, type ImprovementRequest } from '@orbit/api/improvements'
import type { NotificationRecord } from '@orbit/api/generated/types.gen'
import { queryKeys } from '@/api/queryKeys'
import { UserMenu } from '@/app/shell/UserMenu'
import { notificationCopy, notificationTarget } from '@/features/inbox/api'
import { improvementSenderKey, improvementSettingsKey } from './api'
import { adminOrder, mayWithdraw, pastedImage } from './logic'

function renderMenu(enabled: boolean, pending?: number) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(queryKeys.currentUser, { id: 'user-1', email: 'a@orbit.test', display_name: 'Ada', installation_admin: pending !== undefined })
  if (pending !== undefined) client.setQueryData(improvementSettingsKey, { enabled: true, max_text_chars: 4000, pending_count: pending })
  client.setQueryData(improvementSenderKey, { enabled, needs_approval: true, max_text_chars: 4000, max_screenshot_bytes: 5 * 1024 * 1024 })
  const view = render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <UserMenu />
      </MemoryRouter>
    </QueryClientProvider>,
  )
  fireEvent.click(view.getByRole('button', { name: 'Account menu for Ada' }))
  return view
}

test('a member sees Suggest a change and My suggestions while the server allows it', () => {
  const on = renderMenu(true)
  expect(on.queryAllByRole('menuitem', { name: 'Suggest a change' })).toHaveLength(1)
  expect(on.queryAllByRole('menuitem', { name: 'My suggestions' })).toHaveLength(1)
  on.unmount()
  const off = renderMenu(false)
  expect(off.queryAllByRole('menuitem', { name: 'Suggest a change' })).toHaveLength(0)
  expect(off.queryAllByRole('menuitem', { name: 'My suggestions' })).toHaveLength(0)
})

test('Send stays off until there is text, and the member is told that an admin looks first', async () => {
  const view = renderMenu(true)
  await userEvent.click(await view.findByRole('menuitem', { name: 'Suggest a change' }))
  const send = await view.findByRole('button', { name: 'Send' })
  expect(send.hasAttribute('disabled')).toBe(true)
  const text = view.getByRole('textbox', { name: 'What should change?' })
  expect(text.getAttribute('maxlength')).toBe('4000')
  await userEvent.type(text, '   ')
  expect(send.hasAttribute('disabled')).toBe(true)
  await userEvent.type(text, 'Pink buttons')
  expect(send.hasAttribute('disabled')).toBe(false)
  expect(view.getByText(/An admin looks at it first/)).toBeTruthy()
  // the file picker takes images only, never SVG
  expect(view.getByLabelText('Screenshot file').getAttribute('accept')).toBe('image/png,image/jpeg,image/webp')
})

test('a screenshot is a PNG, JPEG or WebP within the limit', () => {
  const max = 5 * 1024 * 1024
  expect(screenshotProblem({ type: 'image/png', size: 1000 }, max)).toBeNull()
  expect(screenshotProblem({ type: 'image/webp', size: max }, max)).toBeNull()
  expect(screenshotProblem({ type: 'image/svg+xml', size: 1000 }, max)).toBe('Choose a PNG, JPEG or WebP image.')
  expect(screenshotProblem({ type: 'image/gif', size: 1000 }, max)).toBe('Choose a PNG, JPEG or WebP image.')
  expect(screenshotProblem({ type: 'image/png', size: max + 1 }, max)).toBe('The image may have at most 5 MB.')
  expect(screenshotProblem({ type: 'image/png', size: 0 }, max)).toBe('The image is empty.')
})

test('a paste attaches its first image only', () => {
  const file = new File(['x'], 'shot.png', { type: 'image/png' })
  const text = { kind: 'string', type: 'text/plain', getAsFile: () => null }
  expect(pastedImage([text, { kind: 'file', type: 'image/png', getAsFile: () => file }])).toBe(file)
  expect(pastedImage([text, { kind: 'file', type: 'application/pdf', getAsFile: () => file }])).toBeNull()
})

test('the request body names the workspace only when there is one', () => {
  const context = { path: '/tasks', viewport: '1x1', revision: 'test' }
  expect(improvementBody({ text: 'A', context, category: 'bug' })).toEqual({ text: 'A', context, category: 'bug' })
  expect(improvementBody({ text: 'A', context, category: 'idea', workspaceId: 'ws' })).toEqual({ text: 'A', context, category: 'idea', workspace_id: 'ws' })
})

function request(id: string, status: ImprovementRequest['status']): ImprovementRequest {
  return { id, status, category: 'idea', text: id, context: { path: '/', viewport: '1x1', revision: 'test' }, author: { id: 'a', name: 'Ada', email: 'a@x' }, note: null, link: null, created_at: '', updated_at: '', screenshot: null }
}

test('admins see the requests that wait for approval first; authors may withdraw until the agent starts', () => {
  const order = adminOrder([request('a', 'live'), request('b', 'pending_approval'), request('c', 'new'), request('d', 'pending_approval')])
  expect(order.map((item) => item.id)).toEqual(['b', 'd', 'a', 'c'])
  expect(['pending_approval', 'new', 'building', 'review', 'live', 'declined'].map((status) => mayWithdraw({ status: status as ImprovementRequest['status'] }))).toEqual([true, true, false, false, false, false])
})

test('a status change notice names the status and shows the note', () => {
  const notice = { kind: 'improvement_status', improvement_status: 'live', improvement_note: 'Deployed on Monday', actor_github_login: 'Orbit' } as NotificationRecord
  expect(notificationCopy(notice)).toEqual({ title: 'Your suggestion is live', body: 'Deployed on Monday' })
  expect(notificationCopy({ ...notice, improvement_status: 'new', improvement_note: null })).toEqual({ title: 'Your suggestion is approved', body: 'Open My suggestions to see it.' })
  expect(notificationTarget(notice)).toBe('/profile/suggestions')
})

test('an admin sees how many suggestions wait for approval in the account menu', () => {
  const waiting = renderMenu(true, 2)
  expect(waiting.queryAllByRole('menuitem', { name: '2 suggestions wait for approval' })).toHaveLength(1)
  waiting.unmount()
  const none = renderMenu(true, 0)
  expect(none.queryAllByRole('menuitem', { name: /wait for approval/ })).toHaveLength(0)
})

test("an admin's notice about a member's suggestion names the author and opens it in Feedback & fixes", () => {
  const notice = {
    kind: 'improvement_status', recipient_user_id: 'admin', actor_user_id: 'erol', improvement_author_id: 'erol', improvement_author_name: 'Erol',
    improvement_request_id: 'req-1', improvement_text: 'Show due dates', improvement_status: 'pending_approval',
  } as NotificationRecord
  expect(notificationCopy(notice)).toEqual({ title: 'Erol suggested: Show due dates', body: 'Open Feedback & fixes to approve or decline it.' })
  expect(notificationTarget(notice)).toBe('/admin/feedback?request=req-1')
  // the author's own item stays a status notice
  const own = { ...notice, recipient_user_id: 'erol', improvement_status: 'declined', improvement_note: 'Not now' } as NotificationRecord
  expect(notificationCopy(own)).toEqual({ title: 'Your suggestion is declined', body: 'Not now' })
  expect(notificationTarget(own)).toBe('/profile/suggestions')
})
