import { afterEach, expect, test } from 'bun:test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { GithubPage } from './GithubPage'
import { waitForAbsence } from '@/test/waitForAbsence'
import { testWorkspace } from '@/test/workspace'

const originalFetch = globalThis.fetch
const originalSubmit = HTMLFormElement.prototype.submit
afterEach(() => { globalThis.fetch = originalFetch; HTMLFormElement.prototype.submit = originalSubmit })

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const workspace = testWorkspace()
  return render(<QueryClientProvider client={client}><WorkspaceContext.Provider value={{ workspace, workspaces: [workspace], selectWorkspace: () => {} }}><GithubPage /></WorkspaceContext.Provider></QueryClientProvider>)
}

test('workspace settings start GitHub App registration', async () => {
  let sentBody: unknown
  let requestPath = ''
  let submitted: { action: string; manifest: string | undefined } | undefined
  HTMLFormElement.prototype.submit = function () {
    submitted = { action: this.action, manifest: this.querySelector<HTMLInputElement>('input[name="manifest"]')?.value }
  }
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    if (request.method === 'POST') {
      requestPath = new URL(request.url).pathname
      sentBody = await request.json()
      return Response.json({ action: 'https://github.com/organizations/acme/settings/apps/new?state=secret', manifest: { name: 'Orbit', default_events: ['issues'] } })
    }
    return Response.json({ app_slug: null, install_url: null, can_manage: true, key_configured: true })
  }) as typeof fetch

  const view = renderPage()
  await view.findByRole('button', { name: 'Register GitHub App' })
  await userEvent.type(view.getByLabelText('GitHub organization (optional)'), 'acme')
  await userEvent.click(view.getByRole('button', { name: 'Register GitHub App' }))

  await waitFor(() => expect(submitted?.manifest).toContain('"default_events":["issues"]'))
  expect(submitted?.action).toContain('/organizations/acme/settings/apps/new')
  expect(requestPath).toBe('/api/v1/workspaces/workspace-1/github/manifest')
  expect(sentBody).toEqual({ organization: 'acme' })
})

test('workspace settings show installation controls after registration', async () => {
  globalThis.fetch = (async () => Response.json({ app_slug: 'orbit-test', install_url: 'https://github.com/apps/orbit-test/installations/new', repositories: [
    { installation_id: 1, repository: 'acme/first' },
    { installation_id: 2, repository: 'other/second' },
  ], can_manage: true, key_configured: true })) as unknown as typeof fetch
  const view = renderPage()
  expect(await view.findByText('App: orbit-test')).toBeTruthy()
  expect(view.getByRole('button', { name: 'Install or change repositories' })).toBeTruthy()
  expect([...view.getByRole('list', { name: 'Installed repositories' }).querySelectorAll('li')].map((item) => item.textContent)).toEqual(['acme/first', 'other/second'])
  expect(view.queryByRole('button', { name: 'Register GitHub App' })).toBeNull()
})

test('workspace settings show an empty state before repositories are installed', async () => {
  globalThis.fetch = (async () => Response.json({ app_slug: 'orbit-test', install_url: null, repositories: [], can_manage: false, key_configured: true })) as unknown as typeof fetch
  const view = renderPage()
  expect(await view.findByText('No repositories installed yet.')).toBeTruthy()
})

test('registration can be started again after browser Back restores the page', async () => {
  const submitted: string[] = []
  let requests = 0
  HTMLFormElement.prototype.submit = function () { submitted.push(this.action) }
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    if (request.method === 'POST') {
      requests += 1
      return Response.json({ action: `https://github.com/settings/apps/new?state=attempt-${requests}`, manifest: { default_events: ['issues', 'pull_request'] } })
    }
    return Response.json({ app_slug: null, install_url: null, can_manage: true, key_configured: true })
  }) as typeof fetch

  const view = renderPage()
  const register = await view.findByRole('button', { name: 'Register GitHub App' })
  await userEvent.click(register)
  await waitFor(() => expect(submitted).toHaveLength(1))
  await waitFor(() => expect(register.hasAttribute('disabled')).toBe(false))
  await userEvent.click(register)
  await waitFor(() => expect(submitted).toHaveLength(2))
  expect(submitted[0]).toContain('state=attempt-1')
  expect(submitted[1]).toContain('state=attempt-2')
})

test('registration can be retried after a pending-registration error', async () => {
  let requests = 0
  let submitted = false
  HTMLFormElement.prototype.submit = function () { submitted = true }
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    if (request.method === 'POST') {
      requests += 1
      if (requests === 1) return Response.json({ code: 'github_registration_pending', detail: 'Registration pending', status: 409, title: 'Conflict' }, { status: 409, headers: { 'content-type': 'application/problem+json' } })
      return Response.json({ action: 'https://github.com/settings/apps/new?state=retry', manifest: { default_events: ['issues', 'pull_request'] } })
    }
    return Response.json({ app_slug: null, install_url: null, can_manage: true, key_configured: true })
  }) as typeof fetch

  const view = renderPage()
  const register = await view.findByRole('button', { name: 'Register GitHub App' })
  await userEvent.click(register)
  await view.findByRole('alert')
  window.dispatchEvent(new Event('pageshow'))
  await waitForAbsence(() => view.queryByRole('alert'))
  await userEvent.click(register)
  await waitFor(() => expect(submitted).toBe(true))
  expect(requests).toBe(2)
  expect(view.queryByRole('alert')).toBeNull()
})

test('an app from before PR review is only upgraded in place, by an owner or admin', async () => {
  globalThis.fetch = (async () => Response.json({ app_slug: 'orbit-test', install_url: null, repositories: [], can_manage: true, can_manage_client: false, callback_urls: [], key_configured: true, needs_recreate: true })) as unknown as typeof fetch
  const view = renderPage()
  expect(await view.findByText('Ask a workspace owner or admin to upgrade it.')).toBeTruthy()
  expect(view.queryByRole('button', { name: /Re-create/ })).toBeNull()
  expect(view.queryByLabelText('Client secret')).toBeNull()
})

test('an owner upgrades an app from before PR review with its OAuth client', async () => {
  let sent: { method: string; path: string; body: unknown } | undefined
  let upgraded = false
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    if (request.method === 'PUT') {
      sent = { method: request.method, path: new URL(request.url).pathname, body: await request.json() }
      upgraded = true
      return new Response(null, { status: 204 })
    }
    return Response.json({ app_slug: 'orbit-test', install_url: null, repositories: [], can_manage: true, can_manage_client: true, callback_urls: ['https://orbit.test/api/v1/integrations/github/user/callback', 'https://app.orbit.test/api/v1/integrations/github/user/callback'], key_configured: true, needs_recreate: !upgraded })
  }) as typeof fetch
  const view = renderPage()
  expect(await view.findByText('https://app.orbit.test/api/v1/integrations/github/user/callback')).toBeTruthy()
  await userEvent.type(view.getByLabelText('Client ID'), ' Iv23liAbc ')
  await userEvent.type(view.getByLabelText('Client secret'), 'f00d')
  await userEvent.click(view.getByRole('button', { name: 'Upgrade GitHub App' }))

  await waitForAbsence(() => view.queryByRole('alert'))
  expect(sent).toEqual({ method: 'PUT', path: '/api/v1/workspaces/workspace-1/github/client', body: { client_id: 'Iv23liAbc', client_secret: 'f00d', replace: false } })
})

test('an owner replaces the OAuth client, which disconnects every member', async () => {
  let sent: unknown
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    if (request.method === 'PUT') {
      sent = await request.json()
      return new Response(null, { status: 204 })
    }
    return Response.json({ app_slug: 'orbit-test', install_url: null, repositories: [], can_manage: true, can_manage_client: true, callback_urls: [], key_configured: true, needs_recreate: false })
  }) as typeof fetch
  const view = renderPage()
  await userEvent.click(await view.findByRole('button', { name: 'Replace OAuth client secret' }))
  await userEvent.type(view.getByLabelText('Client ID'), 'Iv23liAbc')
  await userEvent.type(view.getByLabelText('Client secret'), 'n3w')
  await userEvent.click(view.getByRole('button', { name: 'Replace and disconnect all members' }))
  await waitFor(() => expect(sent).toEqual({ client_id: 'Iv23liAbc', client_secret: 'n3w', replace: true }))
})

test('workspace settings let the member connect their own GitHub account too', async () => {
  let opened = ''
  const originalAssign = window.location.assign
  window.location.assign = ((url: string) => { opened = url }) as typeof window.location.assign
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    const path = new URL(request.url).pathname
    if (path.endsWith('/github/me') && request.method === 'POST') return Response.json({ authorize_url: 'https://github.com/login/oauth/authorize?client_id=Iv1.abc' })
    if (path.endsWith('/github/me')) return Response.json({ status: 'disconnected', login: null })
    return Response.json({ app_slug: 'orbit-test', install_url: null, repositories: [], can_manage: false, key_configured: true, needs_recreate: false, can_manage_client: false, callback_urls: [] })
  }) as typeof fetch
  const view = renderPage()
  expect(await view.findByText('Your GitHub account')).toBeTruthy()
  await userEvent.click(await view.findByRole('button', { name: 'Connect GitHub' }))
  await waitFor(() => expect(opened).toBe('https://github.com/login/oauth/authorize?client_id=Iv1.abc'))
  window.location.assign = originalAssign
})
