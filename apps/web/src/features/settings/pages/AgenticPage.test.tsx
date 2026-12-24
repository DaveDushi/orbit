import { afterEach, expect, mock, test } from 'bun:test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { MovedTo } from '@/app/MovedTo'
import { ChatContext } from '@/features/chat/api/chatContext'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { testWorkspace } from '@/test/workspace'
import { AgenticAgents, AgenticMemory, AgenticModels, AgenticSafety, AgenticTabs } from './AgenticPage'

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
    if (url === '/api/v1/agent-browser/sites') return Response.json({ sites: [] })
    return Response.json({ items: [], next_cursor: null, lines: [], can_delete: false })
  }) as unknown as typeof fetch
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const workspace = testWorkspace(role)
  const view = render(
    <QueryClientProvider client={client}>
      <WorkspaceContext.Provider value={{ workspace, workspaces: [workspace], selectWorkspace: () => {} }}>
        <ChatContext.Provider value={{ client: null, workspaceId: workspace.id, currentUserId: 'u' }}>
        <MemoryRouter initialEntries={[path]}>
          <Where />
          <Routes>
            <Route path="settings/agentic" element={<AgenticTabs />}>
              <Route index element={null} />
              <Route path="workspace" element={null} />
              <Route path="admin" element={null} />
              <Route path="agents" element={<AgenticAgents />} />
              <Route path="models" element={<AgenticModels />} />
              <Route path="safety" element={<AgenticSafety />} />
              <Route path="memory" element={<AgenticMemory />} />
            </Route>
            <Route path="settings/agent-tools" element={<MovedTo path="/settings/connectors" />} />
            <Route path="settings/connectors" element={<p>Connectors page</p>} />
            <Route path="agentic/admin" element={<MovedTo path="/settings/agentic/models" />} />
            <Route path="profile/agentic" element={<MovedTo path="/settings/agentic/models" />} />
            <Route path="settings/api" element={<p>API & MCP page</p>} />
          </Routes>
        </MemoryRouter>
        </ChatContext.Provider>
      </WorkspaceContext.Provider>
    </QueryClientProvider>,
  )
  return { view, asked }
}

test('Safety shows approvals, Models & billing the ChatGPT sign-in, Memory the memory; with the agent off, the page opens API & MCP', async () => {
  for (const role of ['owner', 'admin', 'member'] as const) {
    const safety = show(role, false, true, '/settings/agentic/safety')
    expect(await safety.view.findByText('Your Always allow rules')).toBeTruthy()
    // only owners and admins see the other members' rules
    expect(safety.view.queryAllByText("Other members' rules")).toHaveLength(role === 'member' ? 0 : 1)
    cleanup()
    const models = show(role, false, true, '/settings/agentic/models')
    expect(await models.view.findByText('ChatGPT connection')).toBeTruthy()
    cleanup()
    const memory = show(role, false, true, '/settings/agentic/memory')
    expect(await memory.view.findByText('Memories')).toBeTruthy()
    cleanup()
    const off = show(role, false, false, '/settings/agentic?from=app')
    expect(await off.view.findByText('API & MCP page')).toBeTruthy()
    expect(off.view.getByTestId('where').textContent).toBe('/settings/api?from=app')
    cleanup()
  }
})

test('the old You address opens Agents with the team instructions; members never call the connectors API there', async () => {
  const { view, asked } = show('member', false, true, '/settings/agentic')
  expect(await view.findByText('Team instructions')).toBeTruthy()
  expect(view.getByTestId('where').textContent).toBe('/settings/agentic/agents')
  expect(view.queryAllByText('Connected services')).toHaveLength(0)
  expect(asked.some((url) => url.endsWith('/agent-integrations'))).toBe(false)
})

test('the old Admin, Workspace and Account addresses open Models & billing, where only an instance admin sees the default model', async () => {
  for (const path of ['/settings/agentic/admin', '/agentic/admin', '/settings/agentic/workspace', '/profile/agentic']) {
    const admin = show('member', true, true, path)
    await admin.view.findByRole('heading', { name: 'Default model' })
    expect(admin.view.getByTestId('where').textContent).toBe('/settings/agentic/models')
    cleanup()
  }
  const other = show('owner', false, true, '/settings/agentic/admin')
  await other.view.findByText('ChatGPT connection')
  expect(other.view.getByTestId('where').textContent).toBe('/settings/agentic/models')
  expect(other.view.queryAllByRole('heading', { name: 'Default model' })).toHaveLength(0)
})

test('an old address keeps its query and hash; the old tools sign-in comes back to Connectors', async () => {
  const tools = show('owner', false, true, '/settings/agent-tools?from=app#add')
  await tools.view.findByText('Connectors page')
  expect(tools.view.getByTestId('where').textContent).toBe('/settings/connectors?from=app#add')
  cleanup()
  const signIn = show('owner', false, true, '/settings/agentic/workspace?agent_tool_connect=connected')
  await signIn.view.findByText('Connectors page')
  expect(signIn.view.getByTestId('where').textContent).toBe('/settings/connectors?agent_tool_connect=connected')
})
