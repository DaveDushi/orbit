import { afterEach, expect, test } from 'bun:test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import type { AgentStatus, AskAgents } from '@orbit/api/agent'
import { ChatContext } from '@/features/chat/api/chatContext'
import type { ChatClient } from '@/features/chat/api/client'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { testWorkspace } from '@/test/workspace'
import { useAskDonna } from './useAskDonna'

afterEach(cleanup)

const connection = (connected: boolean) => ({ connected, invalid: false, account_id: connected ? 'acct' : null, connected_at: connected ? 1 : null })
const status = (connected: boolean): AgentStatus => ({
  enabled: true, online: true, can_connect: true, bot_user_id: 'bot', name: 'Donna', login: null, chatgpt: connection(connected),
})

const donna = { user_id: 'bot', name: 'Donna', avatar_url: null, default: true, billing: 'personal' as const, reason: null }
const writer = { user_id: 'writer', name: 'Writer', avatar_url: null, default: false, billing: 'workspace' as const, reason: null }
/** The server's answer: Donna can run with ChatGPT; `withWriter`: a workspace agent that can run too. */
const askView = (connected: boolean, withWriter = false): AskAgents => {
  const agents = [{ ...donna, ready: connected, reason: connected ? null : 'Connect your ChatGPT account first.' }, ...(withWriter ? [{ ...writer, ready: true }] : [])]
  return { agents, choice: null, agent: connected ? 'bot' : withWriter ? 'writer' : null }
}

function setup(connected: boolean, withWriter = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(['agent'], status(connected))
  const workspaceId = testWorkspace('member').id
  for (const flag of [true, false]) client.setQueryData(['agent', 'ask', workspaceId, flag], askView(flag, withWriter))
  const opened: string[][] = []
  const chat = { openDm: async (ids: string[]) => (opened.push(ids), { id: `dm-${ids[0]}` }), sendMessage: async () => ({}) } as unknown as ChatClient
  const workspace = testWorkspace('member')
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={['/tasks']}>
        <WorkspaceContext.Provider value={{ workspace, workspaces: [workspace], selectWorkspace: () => {} }}>
          <ChatContext.Provider value={{ client: chat, workspaceId: workspace.id, currentUserId: 'u1' }}>{children}</ChatContext.Provider>
        </WorkspaceContext.Provider>
      </MemoryRouter>
    </QueryClientProvider>
  )
  return { client, opened, hook: renderHook(() => useAskDonna(), { wrapper }) }
}

test('no bar without a ChatGPT connection and without a workspace agent', () => {
  expect(setup(false).hook.result.current).toBeNull()
})

test('without ChatGPT a workspace agent is the bar\'s agent, with no setup', async () => {
  const { hook, opened } = setup(false, true)
  expect(hook.result.current?.name).toBe('Writer')
  await act(async () => {
    await hook.result.current!.ask('Hi')
  })
  expect(opened).toEqual([['writer']])
})

test('with ChatGPT the default agent stays, and the picker lists both', () => {
  const ask = setup(true, true).hook.result.current
  expect(ask?.name).toBe('Donna')
  expect(ask?.agents.map((agent) => agent.user_id)).toEqual(['bot', 'writer'])
})

test('the bar shows with a ChatGPT connection', () => {
  expect(setup(true).hook.result.current?.name).toBe('Donna')
})

test('losing the connection closes the open panel', async () => {
  const { client, hook } = setup(true)
  await act(async () => {
    await hook.result.current!.ask('')
  })
  expect(hook.result.current?.panel.open).toBeTrue()

  act(() => client.setQueryData(['agent'], status(false)))
  await waitFor(() => expect(hook.result.current).toBeNull())

  act(() => client.setQueryData(['agent'], status(true)))
  await waitFor(() => expect(hook.result.current).not.toBeNull())
  expect(hook.result.current?.panel.open).toBeFalse()
})
