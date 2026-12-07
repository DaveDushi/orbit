import { describe, expect, test } from 'bun:test'
import type { AgentStatus, AskAgents } from '@orbit/api/agent'

import { askDonnaAgent, clearPageItem, currentPageItem, pageAreaOf, pageContextFor, setPageItem } from './ask-donna'

const connection = (connected: boolean) => ({ connected, invalid: false, account_id: null, connected_at: null })
const status = (overrides: Partial<Extract<AgentStatus, { enabled: true }>> = {}): AgentStatus => ({
  enabled: true,
  online: true,
  can_connect: true,
  bot_user_id: 'bot-1',
  name: 'Donna',
  chatgpt: connection(true),
  login: null,
  ...overrides,
})

const donna = { user_id: 'bot-1', name: 'Donna', avatar_url: null, default: true, billing: 'personal' as const, ready: true, reason: null }
const writer = { user_id: 'writer', name: 'Writer', avatar_url: null, default: false, billing: 'workspace' as const, ready: true, reason: null }
const ask = (agent: string | null, agents = [donna, writer]): AskAgents => ({ agents, choice: null, agent })

describe('askDonnaAgent', () => {
  test('the bar asks the agent the server picked: Donna with ChatGPT', () => {
    expect(askDonnaAgent(status(), ask('bot-1'), false)).toEqual({ name: 'Donna', userId: 'bot-1' })
  })

  test('without ChatGPT, the workspace agent, with no setup', () => {
    expect(askDonnaAgent(status({ chatgpt: connection(false) }), ask('writer'), false)).toEqual({ name: 'Writer', userId: 'writer' })
  })

  test('a guest never sees it', () => {
    expect(askDonnaAgent(status(), ask('bot-1'), true)).toBeNull()
  })

  test('no agent can run, the agent is off, or nothing loaded yet: hidden', () => {
    expect(askDonnaAgent(status({ chatgpt: connection(false) }), ask(null), false)).toBeNull()
    expect(askDonnaAgent({ enabled: false }, ask('bot-1'), false)).toBeNull()
    expect(askDonnaAgent(status(), undefined, false)).toBeNull()
    expect(askDonnaAgent(undefined, undefined, false)).toBeNull()
  })
})

describe('page context', () => {
  test('each tab is its area, and Chat has none', () => {
    expect(pageAreaOf('/')).toBe('home')
    expect(pageAreaOf('/tasks/abc')).toBe('tasks')
    expect(pageAreaOf('/docs')).toBe('docs')
    expect(pageAreaOf('/activity')).toBe('activity')
    expect(pageAreaOf('/settings')).toBe('settings')
    expect(pageAreaOf('/settings/members')).toBe('settings')
    expect(pageAreaOf('/settings/profile')).toBe('account')
    expect(pageAreaOf('/settings/admin/users')).toBe('admin')
    expect(pageAreaOf('/chat')).toBeNull()
    expect(pageAreaOf('/chat/abc/members')).toBeNull()
    // a prefix is not an area
    expect(pageAreaOf('/tasksx')).toBe('other')
  })

  test('the open item is sent only on its own area', () => {
    const task = { kind: 'task' as const, id: 't1', title: 'Ship it' }
    expect(pageContextFor('/tasks/t1', task)).toEqual({ page: 'tasks', item: task })
    expect(pageContextFor('/docs', task)).toEqual({ page: 'docs', item: null })
    expect(pageContextFor('/chat', task)).toBeNull()
  })

  test('a screen that goes away clears only its own item', () => {
    const first = { kind: 'doc' as const, id: 'p1', title: 'Plan' }
    const second = { kind: 'doc' as const, id: 'p2', title: 'Notes' }
    setPageItem(first)
    setPageItem(second)
    clearPageItem(first)
    expect(currentPageItem()).toBe(second)
    clearPageItem(second)
    expect(currentPageItem()).toBeNull()
  })
})
