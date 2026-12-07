import { afterEach, expect, mock, test } from 'bun:test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { MovedTo } from '@/app/MovedTo'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { testWorkspace } from '@/test/workspace'
import { AgenticAgents, AgenticTabs, AgenticWorkspace, AgenticYou } from './AgenticPage'

const originalFetch = globalThis.fetch
afterEach(() => {
  cleanup()
  globalThis.fetch = originalFetch
})

function Where() {
  const { pathname, search, hash } = useLocation()
  return <p data-testid="where">{pathname}{search}{hash}</p>
}

type Role = 'owner' | 'admin' | 'member'

function show(role: Role, instanceAdmin: boolean, enabled: boolean, path: string) {
  const asked: string[] = []
  globalThis.fetch = mock(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(new Request(input, init).url).pathname
    asked.push(url)
    if (url === '/api/v1/agent') return Response.json(enabled ? { enabled, online: true, can_connect: true, bot_user_id: 'bot', name: 'Ada', chatgpt: { connected: false, invalid: false, account_id: null, connected_at: null }, login: null } : { enabled })
    if (url === '/api/v1/auth/me') return Response.json({ id: 'u', email: 'a@b.c', display_name: 'A', installation_admin: instanceAdmin, root: instanceAdmin })
    if (url === '/api/v1/admin/agent/model') return Response.json({ model: null, thinking: null, available: null, thinking_levels: [], updated_by_name: null })
    if (url.endsWith('/agent-integrations')) return Response.json({ items: [], can_keep_secrets: true })
    if (url.endsWith('/agents')) return Response.json({ default_agent: { user_id: 'bot', name: 'Ada', avatar_url: null, instructions: '', model: null, thinking: null, answer_level: 'normal', integration_ids: [], can_rename: instanceAdmin }, agents: [], integrations: [], can_manage: role !== 'member', tools: [], models: null, thinking_levels: [], max_instructions_chars: 4000, max_agents: 20 })
    if (url.endsWith('/agent/approvals')) return Response.json({ mode: 'ask_all', modes: ['ask_all', 'risky_only'], risky: ['Deleting anything'], rules: [], others: role === 'member' ? null : [] })
    if (url.endsWith('/agent/ask')) return Response.json({ agents: [{ user_id: 'bot', name: 'Ada', avatar_url: null, default: true, billing: 'personal', ready: false, reason: 'Connect your ChatGPT account first.' }], choice: null, agent: null })
    if (url.endsWith('/agent')) return Response.json({ instructions: '', can_edit: role !== 'member', max_chars: 4000, updated_at: null, updated_by_name: null })
    if (url === '/api/v1/oauth/grants') return Response.json({ items: [] })
    return Response.json({ items: [], next_cursor: null, lines: [], can_delete: false })
  }) as unknown as typeof fetch
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const workspace = testWorkspace(role)
  const view = render(
    <QueryClientProvider client={client}>
      <WorkspaceContext.Provider value={{ workspace, workspaces: [workspace], selectWorkspace: () => {} }}>
        <MemoryRouter initialEntries={[path]}>
          <Where />
          <Routes>
            <Route path="settings/agentic" element={<AgenticTabs />}>
              <Route index element={<AgenticYou />} />
              <Route path="workspace" element={<AgenticWorkspace />} />
              <Route path="agents" element={<AgenticAgents />} />
              <Route path="admin" element={<MovedTo path="/settings/agentic/agents" />} />
            </Route>
            <Route path="settings/agent-tools" element={<MovedTo path="/settings/agentic/workspace" />} />
            <Route path="agentic/admin" element={<MovedTo path="/settings/agentic/agents" />} />
            <Route path="settings/api" element={<p>API & MCP page</p>} />
          </Routes>
        </MemoryRouter>
      </WorkspaceContext.Provider>
    </QueryClientProvider>,
  )
  return { view, asked }
}

test('You shows the ChatGPT sign-in, approvals and memory; with the agent off, Agentic opens API & MCP, which has the MCP setup', async () => {
  for (const role of ['owner', 'admin', 'member'] as const) {
    const on = show(role, false, true, '/settings/agentic')
    expect(await on.view.findByText('ChatGPT connection')).toBeTruthy()
    expect(await on.view.findByText('Your Always allow rules')).toBeTruthy()
    // only owners and admins see the other members' rules
    expect(on.view.queryAllByText("Other members' rules")).toHaveLength(role === 'member' ? 0 : 1)
    expect(await on.view.findByText('Memories')).toBeTruthy()
    expect(on.view.queryAllByText('MCP server')).toHaveLength(0)
    cleanup()
    const off = show(role, false, false, '/settings/agentic?from=app')
    expect(await off.view.findByText('API & MCP page')).toBeTruthy()
    expect(off.view.getByTestId('where').textContent).toBe('/settings/api?from=app')
    cleanup()
  }
})

test('Workspace shows Tools to owners and admins; members read instructions and never call the tools API', async () => {
  for (const role of ['owner', 'admin'] as const) {
    const { view } = show(role, false, true, '/settings/agentic/workspace')
    expect(await view.findByText('Connected services')).toBeTruthy()
    cleanup()
  }
  const { view, asked } = show('member', false, true, '/settings/agentic/workspace')
  expect(await view.findByText('Team instructions')).toBeTruthy()
  expect(view.queryAllByText('Connected services')).toHaveLength(0)
  expect(asked.some((url) => url.endsWith('/agent-integrations'))).toBe(false)
})

test('the old Admin addresses open Agents, where only an instance admin sees the default model', async () => {
  for (const path of ['/settings/agentic/admin', '/agentic/admin']) {
    const admin = show('member', true, true, path)
    await admin.view.findByRole('heading', { name: 'Default model' })
    expect(admin.view.getByTestId('where').textContent).toBe('/settings/agentic/agents')
    cleanup()
  }
  const other = show('owner', false, true, '/settings/agentic/admin')
  await other.view.findByText('Ada')
  expect(other.view.getByTestId('where').textContent).toBe('/settings/agentic/agents')
  expect(other.view.queryAllByRole('heading', { name: 'Default model' })).toHaveLength(0)
  expect(other.view.queryAllByRole('tab', { name: 'Admin' })).toHaveLength(0)
})

test('an old address keeps its query and hash', async () => {
  const { view } = show('owner', false, true, '/settings/agent-tools?from=app#add')
  await view.findByText('Connected services')
  expect(view.getByTestId('where').textContent).toBe('/settings/agentic/workspace?from=app#add')
})
