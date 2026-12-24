import { afterEach, expect, mock, test } from 'bun:test'
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook, waitFor } from '@testing-library/react'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { testWorkspace } from '@/test/workspace'
import { useSettingsArea } from './settingsNav'

const originalFetch = globalThis.fetch
afterEach(() => {
  globalThis.fetch = originalFetch
})

/** The settings links that a role sees, with the agent status answer `agent` (`'fail'`: the request fails). */
async function integrations(role: 'owner' | 'admin' | 'member', agent: boolean | 'fail') {
  globalThis.fetch = mock(async (input: RequestInfo | URL) => {
    const url = new URL(new Request(input).url).pathname
    if (url === '/api/v1/agent') return agent === 'fail' ? new Response(null, { status: 500 }) : Response.json({ enabled: agent })
    return Response.json({})
  }) as unknown as typeof fetch
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const workspace = testWorkspace(role)
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <WorkspaceContext.Provider value={{ workspace, workspaces: [workspace], selectWorkspace: () => {} }}>{children}</WorkspaceContext.Provider>
    </QueryClientProvider>
  )
  const { result } = renderHook(() => useSettingsArea('settings'), { wrapper })
  await waitFor(() => expect(client.getQueryState(['agent'])?.status).not.toBe('pending'))
  return result.current.sections.flatMap((section) => section.items.map((item) => item.label))
}

test('API & MCP shows to every role; Agents and Connectors show to every role and hide only when the server says the agent is off', async () => {
  for (const role of ['owner', 'admin', 'member'] as const) {
    expect(await integrations(role, true)).toContain('API & MCP')
    expect(await integrations(role, true)).toContain('Agents')
    expect(await integrations(role, true)).toContain('Connectors')
    expect(await integrations(role, false)).not.toContain('Agents')
    expect(await integrations(role, false)).not.toContain('Connectors')
    expect(await integrations(role, 'fail')).toContain('Agents')
  }
  expect(await integrations('member', true)).not.toContain('API tokens')
})
