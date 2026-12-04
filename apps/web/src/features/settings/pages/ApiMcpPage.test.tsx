import { afterEach, expect, mock, test } from 'bun:test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { ApiMcpPage } from './ApiMcpPage'
import { testWorkspace } from '@/test/workspace'

const originalFetch = globalThis.fetch
const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard')

afterEach(() => {
  globalThis.fetch = originalFetch
  if (originalClipboard) Object.defineProperty(navigator, 'clipboard', originalClipboard)
  else Reflect.deleteProperty(navigator, 'clipboard')
})

function renderPage(role: 'owner' | 'admin' | 'member') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const workspace = testWorkspace(role)
  return render(<QueryClientProvider client={client}><WorkspaceContext.Provider value={{ workspace, workspaces: [workspace], selectWorkspace: () => {} }}><ApiMcpPage /></WorkspaceContext.Provider></QueryClientProvider>)
}

/** Opens the create dialog from the API tokens card; the dialog's queries find its fields. */
async function openCreateDialog(view: ReturnType<typeof renderPage>) {
  await userEvent.click(view.getByRole('button', { name: 'Create token' }))
  return within(await view.findByRole('dialog'))
}

test('members see the MCP setup and their connected apps, but cannot manage API tokens', async () => {
  const urls: string[] = []
  globalThis.fetch = mock(async (input: RequestInfo | URL) => {
    urls.push(new Request(input).url)
    return Response.json({ items: [] })
  }) as unknown as typeof fetch
  const view = renderPage('member')
  expect(view.getByText('MCP server')).toBeTruthy()
  expect(view.getByText('Only workspace owners and administrators can manage API tokens.')).toBeTruthy()
  expect(view.queryByRole('button', { name: 'Create token' })).toBeNull()
  await waitFor(() => expect(urls.some((url) => url.includes('/oauth/grants'))).toBe(true))
  expect(urls.filter((url) => url.includes('api-tokens') || url.includes('/projects'))).toEqual([])
})

test('admins can create a token and see its secret once', async () => {
  const requests: Request[] = []
  globalThis.fetch = mock(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = new Request(input, init)
    requests.push(request)
    if (request.method === 'POST') return Response.json({ id: 'token-1', name: 'Discord bot', project_ids: ['project-1', 'project-2'], service_account_id: 'service-1', service_account_name: 'Discord bot', token_prefix: 'orb_12345678', scopes: ['tasks:read'], created_at: '2026-09-18T10:00:00Z', last_used_at: null, token: 'orb_123456789-secret' }, { status: 201 })
    if (request.url.includes('/projects')) return Response.json({ items: [{ id: 'project-1', workspace_id: 'workspace-1', name: 'Support', project_key: 'SUP', color: '#ffffff', version: 0 }, { id: 'project-2', workspace_id: 'workspace-1', name: 'Platform', project_key: 'PLAT', color: '#ffffff', version: 0 }], next_cursor: null })
    return Response.json(request.url.includes('/oauth/') ? { items: [] } : [])
  }) as unknown as typeof fetch
  const view = renderPage('admin')
  const dialog = await openCreateDialog(view)
  await waitFor(() => expect(view.getByRole('checkbox', { name: 'Support' })).toBeTruthy())
  await userEvent.click(view.getByRole('checkbox', { name: 'Select all' }))
  expect(view.getByRole('checkbox', { name: 'Support' }).getAttribute('aria-checked')).toBe('true')
  expect(view.getByRole('checkbox', { name: 'Platform' }).getAttribute('aria-checked')).toBe('true')
  // New tokens start with tasks read-only.
  expect(within(view.getByRole('group', { name: 'Tasks' })).getByRole('button', { name: 'Read' }).getAttribute('aria-pressed')).toBe('true')
  expect(view.getByLabelText('Expiration').textContent).toContain('Never expires')
  await userEvent.click(view.getByLabelText('Expiration'))
  await userEvent.click(view.getByRole('option', { name: '30 days' }))
  await userEvent.type(view.getByPlaceholderText('Discord bot'), 'Discord bot')
  const serviceAccount = view.getByRole('checkbox', { name: /Use a service account/ })
  expect(serviceAccount.getAttribute('aria-checked')).toBe('false')
  await userEvent.click(within(view.getByRole('group', { name: 'Drive' })).getByRole('button', { name: 'Read' }))
  // A service account drops the scopes it cannot have (docs, chat, Drive) and keeps its task access.
  await userEvent.click(serviceAccount)
  expect(serviceAccount.getAttribute('aria-checked')).toBe('true')
  expect(within(view.getByRole('group', { name: 'Docs' })).getByRole('button', { name: 'Read' }).hasAttribute('disabled')).toBe(true)
  expect(within(view.getByRole('group', { name: 'Drive' })).getByRole('button', { name: 'No access' }).getAttribute('aria-pressed')).toBe('true')
  await userEvent.click(dialog.getByRole('button', { name: 'Create token' }))
  await waitFor(() => expect(view.getByText('orb_123456789-secret')).toBeTruthy())
  // the dialog closes; the secret shows on the card
  await waitFor(() => expect(view.queryByRole('dialog')).toBeNull())
  const request = requests.find((item) => item.method === 'POST')
  expect(request).toBeTruthy()
  expect(await request!.json()).toEqual({ name: 'Discord bot', project_ids: ['project-1', 'project-2'], all_projects: false, scopes: ['tasks:read'], service_account: true, expires_in_days: 30 })
  expect(view.getByText('Copy this token now. You cannot see it again.')).toBeTruthy()

  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: {
    writeText: async () => { throw new Error('Permission denied') },
  } })
  fireEvent.click(within(view.getByRole('status')).getByRole('button', { name: 'Copy' }))
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(within(view.getByRole('status')).queryByRole('button', { name: 'Copied' })).toBeNull()

  let finishWrite!: () => void
  let clipboardText = ''
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: {
    writeText: (text: string) => new Promise<void>((resolve) => {
      finishWrite = () => { clipboardText = text; resolve() }
    }),
  } })
  fireEvent.click(within(view.getByRole('status')).getByRole('button', { name: 'Copy' }))
  expect(within(view.getByRole('status')).queryByRole('button', { name: 'Copied' })).toBeNull()
  finishWrite()
  await waitFor(() => expect(within(view.getByRole('status')).getByRole('button', { name: 'Copied' })).toBeTruthy())
  expect(clipboardText).toBe('orb_123456789-secret')
})

test('a token without task access needs no project', async () => {
  const requests: Request[] = []
  globalThis.fetch = mock(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = new Request(input, init)
    requests.push(request)
    if (request.method === 'POST') return Response.json({ id: 'token-1', name: 'Docs bot', project_ids: [], service_account_id: null, service_account_name: null, token_prefix: 'orb_12345678', scopes: ['docs:read'], created_at: '2026-09-18T10:00:00Z', last_used_at: null, token: 'orb_123456789-secret' }, { status: 201 })
    if (request.url.includes('/projects')) return Response.json({ items: [{ id: 'project-1', workspace_id: 'workspace-1', name: 'Support', project_key: 'SUP', color: '#ffffff', version: 0 }], next_cursor: null })
    return Response.json(request.url.includes('/oauth/') ? { items: [] } : [])
  }) as unknown as typeof fetch
  const view = renderPage('admin')
  const dialog = await openCreateDialog(view)
  await waitFor(() => expect(view.getByRole('checkbox', { name: 'Support' })).toBeTruthy())
  await userEvent.type(view.getByPlaceholderText('Discord bot'), 'Docs bot')
  await userEvent.click(within(view.getByRole('group', { name: 'Tasks' })).getByRole('button', { name: 'No access' }))
  await userEvent.click(within(view.getByRole('group', { name: 'Docs' })).getByRole('button', { name: 'Read' }))
  await userEvent.click(dialog.getByRole('button', { name: 'Create token' }))
  await waitFor(() => expect(view.getByText('orb_123456789-secret')).toBeTruthy())
  const request = requests.find((item) => item.method === 'POST')
  expect(await request!.json()).toEqual({ name: 'Docs bot', project_ids: [], all_projects: false, scopes: ['docs:read'], service_account: false, expires_in_days: null })
})

test('an expired token is marked as expired', async () => {
  const token = (name: string, expires_at: string | null) => ({ id: name, name, project_ids: [], service_account_id: null, service_account_name: null, token_prefix: 'orb_12345678', scopes: ['docs:read'], created_at: '2026-09-18T10:00:00Z', last_used_at: null, expires_at })
  globalThis.fetch = mock(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = new Request(input, init)
    if (request.url.includes('/projects')) return Response.json({ items: [], next_cursor: null })
    if (request.url.includes('/oauth/')) return Response.json({ items: [] })
    return Response.json([token('Old bot', '2020-01-01T00:00:00Z'), token('New bot', '2999-01-01T00:00:00Z')])
  }) as unknown as typeof fetch
  const view = renderPage('admin')
  const oldRow = (await view.findByText('Old bot')).closest('[data-slot="settings-row"]') as HTMLElement
  const newRow = view.getByText('New bot').closest('[data-slot="settings-row"]') as HTMLElement
  expect(within(oldRow).getAllByText('Expired').length).toBe(1)
  expect(within(oldRow).getAllByText(/ · expired /).length).toBe(1)
  expect(within(newRow).queryAllByText('Expired').length).toBe(0)
  expect(within(newRow).getAllByText(/ · expires /).length).toBe(1)
})

test('a closed dialog forgets its form, and a new token replaces the shown secret', async () => {
  const posts: unknown[] = []
  globalThis.fetch = mock(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = new Request(input, init)
    if (request.method === 'POST') {
      posts.push(await request.json())
      return Response.json({ id: `token-${posts.length}`, name: 'Bot', project_ids: [], all_projects: true, service_account_id: null, service_account_name: null, token_prefix: 'orb_12345678', scopes: ['tasks:read'], created_at: '2026-09-18T10:00:00Z', last_used_at: null, token: `orb_secret-${posts.length}` }, { status: 201 })
    }
    if (request.url.includes('/projects')) return Response.json({ items: [], next_cursor: null })
    return Response.json(request.url.includes('/oauth/') ? { items: [] } : [])
  }) as unknown as typeof fetch
  const view = renderPage('owner')
  let dialog = await openCreateDialog(view)
  await userEvent.type(view.getByPlaceholderText('Discord bot'), 'Draft')
  await userEvent.click(dialog.getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(view.queryByRole('dialog')).toBeNull())
  dialog = await openCreateDialog(view)
  expect((view.getByPlaceholderText('Discord bot') as HTMLInputElement).value).toBe('')
  await userEvent.type(view.getByPlaceholderText('Discord bot'), 'Bot')
  await userEvent.click(view.getByRole('checkbox', { name: 'All projects, including future ones' }))
  await userEvent.click(dialog.getByRole('button', { name: 'Create token' }))
  await view.findByText('orb_secret-1')
  dialog = await openCreateDialog(view)
  await userEvent.type(view.getByPlaceholderText('Discord bot'), 'Bot')
  await userEvent.click(view.getByRole('checkbox', { name: 'All projects, including future ones' }))
  await userEvent.click(dialog.getByRole('button', { name: 'Create token' }))
  await view.findByText('orb_secret-2')
  expect(view.queryByText('orb_secret-1')).toBeNull()
  expect(posts).toHaveLength(2)
})
