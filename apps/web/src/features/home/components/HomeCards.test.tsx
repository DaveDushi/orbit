import { afterEach, expect, test } from 'bun:test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { queryKeys } from '@/api/queryKeys'
import { WorkspaceProvider } from '@/features/workspaces/WorkspaceProvider'
import { NO_MEMBER_ABILITIES } from '@/features/workspaces/models'
import { HomeCardBody } from './HomeCards'

const originalFetch = globalThis.fetch
afterEach(() => { globalThis.fetch = originalFetch })

test('opening an item of the Inbox card marks it read and takes it off the card', async () => {
  window.localStorage.clear()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(queryKeys.workspaces, [{ id: 'workspace-1', name: 'Alpha', role: 'owner', permissions: [], version: 1 }])
  client.setQueryData(queryKeys.members('workspace-1'), [{
    id: 'user-owner', membershipId: 'm1', name: 'Owner', handle: 'owner', email: 'o@x',
    role: 'Owner', color: '#000', title: '', roleIds: [], can: NO_MEMBER_ABILITIES, version: 1,
  }])
  const notification = {
    id: 'n1', workspace_id: 'workspace-1', recipient_user_id: 'me', actor_user_id: 'user-owner',
    kind: 'task_assigned', task_id: 'task-9', comment_id: null, read_at: null as string | null, created_at: '2026-09-06T10:00:00Z',
  }
  const reads: string[] = []
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = input instanceof Request ? input : new Request(String(input), init)
    if (request.method === 'POST' && request.url.endsWith('/notifications/n1/read')) {
      reads.push(request.url)
      notification.read_at = '2026-09-06T11:00:00Z'
      return Response.json(notification)
    }
    if (request.url.includes('/notifications')) return Response.json({ items: notification.read_at ? [] : [notification], next_cursor: null })
    return new Response('missing', { status: 404 })
  }) as unknown as typeof fetch

  const view = render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={['/?workspace=workspace-1']}>
        <WorkspaceProvider>
          <HomeCardBody id="inbox" limit={5} />
        </WorkspaceProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )

  fireEvent.click(await view.findByText('You were assigned a task'))
  await waitFor(() => expect(reads).toHaveLength(1))
  expect(await view.findByText('You are all caught up.')).toBeTruthy()
})
