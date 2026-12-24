import { describe, expect, test } from 'bun:test'
import type { AgentProfile, AgentProfiles } from '@orbit/api/agent'
import type { Routine, Script } from '@orbit/api/scheduled'
import type { ConversationRecord } from '@orbit/api/generated/types.gen'

import {
  agentChannelChoices,
  agentFormOf,
  agentSave,
  agenticTabs,
  customAgentInput,
  defaultAgentInput,
  INTEGRATION_TOOL,
  NO_SCRIPT,
  pickedTab,
  routineActions,
  routineChange,
  routineFormOf,
  routineTargets,
  servicesLabel,
  skillAgents,
  skillDraftReady,
  timeZoneChoices,
} from './agentic'

describe('agenticTabs', () => {
  const values = (agent: boolean | null) => agenticTabs(agent).map((tab) => tab.value)
  const all = ['agents', 'routines', 'skills', 'models', 'safety', 'memory']

  test('the web tabs of Settings → Agents with the team agent', () => {
    expect(values(true)).toEqual(all)
  })

  test('without the team agent no tab (the screen opens API & MCP)', () => {
    expect(values(false)).toEqual([])
  })

  // Regression: the tabs showed only after `/api/v1/agent` answered `enabled: true`, so a slow or failed answer hid
  // them with no message.
  test('while the agent status loads or after it failed, every tab shows', () => {
    expect(values(null)).toEqual(all)
  })

  test('a link to a tab this person does not have opens Agents; the old tabs open their new place', () => {
    expect(pickedTab(agenticTabs(false), 'routines')).toBe('agents')
    expect(pickedTab(agenticTabs(true), 'routines')).toBe('routines')
    expect(pickedTab(agenticTabs(null), 'routines')).toBe('routines')
    expect(pickedTab(agenticTabs(true), 'bots')).toBe('agents')
    expect(pickedTab(agenticTabs(true), undefined)).toBe('agents')
    expect(pickedTab(agenticTabs(true), 'you')).toBe('agents')
    expect(pickedTab(agenticTabs(true), 'workspace')).toBe('models')
    expect(pickedTab(agenticTabs(true), 'admin')).toBe('models')
  })
})

const agent = (over: Partial<AgentProfile> = {}): AgentProfile => ({
  id: 'a1',
  user_id: 'u-a1',
  name: 'Writer',
  avatar_url: null,
  instructions: 'Draft posts',
  tools: ['read_doc', INTEGRATION_TOOL],
  model: null,
  thinking: 'high',
  answer_level: 'normal',
  all_channels: false,
  channels: [{ id: 'c1', name: 'blog', kind: 'public' }],
  integration_ids: ['i1'],
  created_at: 0,
  updated_at: 0,
  ...over,
})

describe('agent form → body', () => {
  test('a custom agent keeps the services tool out of the form, adds it back with a connector, and leaves the connectors to Connectors', () => {
    const form = agentFormOf(agent())
    expect(form.tools).toEqual(['read_doc'])
    expect(form.model).toBe('default')
    expect(customAgentInput(form)).toEqual({
      instructions: 'Draft posts',
      summary: '',
      model: null,
      thinking: 'high',
      answer_level: 'normal',
      billing: 'personal',
      name: 'Writer',
      tools: ['read_doc', INTEGRATION_TOOL],
      all_channels: false,
      channel_ids: ['c1'],
      selected_users_only: false,
    })
  })

  test('who can use it: the list goes only with "Only selected people"; a new agent starts with its creator', () => {
    const form = agentFormOf(agent({ selected_users_only: true, user_ids: ['u1', 'u2'] }))
    expect(customAgentInput(form)).toMatchObject({ selected_users_only: true, user_ids: ['u1', 'u2'] })
    expect(customAgentInput({ ...form, selectedOnly: false }).user_ids).toBeUndefined()
    expect(agentFormOf(null, undefined, 'me')).toMatchObject({ selectedOnly: false, userIds: ['me'] })
  })

  test('who pays: a workspace card keeps it, and a default card sends it too', () => {
    expect(customAgentInput(agentFormOf(agent({ billing: 'workspace' }))).billing).toBe('workspace')
    const main = { user_id: 'bot', name: 'Donna', avatar_url: null, instructions: '', model: null, thinking: null, answer_level: 'normal', billing: 'workspace', integration_ids: [], can_rename: false } as AgentProfiles['default_agent']
    expect(defaultAgentInput(agentFormOf(null, main), 'Donna').billing).toBe('workspace')
  })

  test('no service: no services tool', () => {
    const form = { ...agentFormOf(agent()), services: [] }
    expect(customAgentInput(form).tools).toEqual(['read_doc'])
  })

  test('the default agent sends its name only when it changed', () => {
    const main = { user_id: 'bot', name: 'Donna', avatar_url: null, instructions: '', model: 'gpt-x', thinking: null, answer_level: 'short', integration_ids: [], can_rename: false } as AgentProfiles['default_agent']
    const form = agentFormOf(null, main)
    expect(defaultAgentInput(form, 'Donna')).toEqual({ instructions: '', summary: '', model: 'gpt-x', thinking: null, answer_level: 'short', billing: 'personal' })
    expect(defaultAgentInput({ ...form, name: ' Dana ' }, 'Donna').name).toBe('Dana')
  })

  test('services label counts only for managers', () => {
    const integrations = [{ id: 'i1', name: 'A', kind: 'mcp' as const }, { id: 'i2', name: 'B', kind: 'http' as const }]
    expect(servicesLabel({ can_manage: false, integrations }, ['i1'])).toBe('No connectors')
    expect(servicesLabel({ can_manage: true, integrations }, ['i1'])).toBe('1 of 2 connectors')
    expect(servicesLabel({ can_manage: true, integrations }, ['i1', 'i2'])).toBe('All connectors')
  })
})

const conversation = (over: Partial<ConversationRecord>): ConversationRecord =>
  ({ id: 'c', kind: 'public', name: 'c', archived: false, member_ids: [], ...over }) as ConversationRecord

describe('conversation choices', () => {
  const list = [
    conversation({ id: 'open', kind: 'public' }),
    conversation({ id: 'secret', kind: 'private', member_ids: ['other'] }),
    conversation({ id: 'mine', kind: 'private', member_ids: ['me'] }),
    conversation({ id: 'old', kind: 'public', archived: true, member_ids: ['me'] }),
    conversation({ id: 'dm-agent', kind: 'dm', member_ids: ['me', 'bot'] }),
    conversation({ id: 'dm-other', kind: 'dm', member_ids: ['me', 'other'] }),
  ]

  test('an agent can get open channels and private ones the person is in', () => {
    expect(agentChannelChoices(list, 'me').map((item) => item.id)).toEqual(['open', 'mine'])
  })

  test('a routine posts where the person is, and in a DM only with its agent', () => {
    expect(routineTargets(list, 'me', 'bot').map((item) => item.id)).toEqual(['mine', 'dm-agent'])
  })
})

const routine = (over: Partial<Routine> = {}): Routine =>
  ({ id: 'r1', agent_user_id: 'bot', conversation_id: 'c1', name: 'Daily', prompt: 'Sum up', schedule: '0 9 * * 1-5', time_zone: 'Europe/Berlin', status: 'active', script_id: null, can_edit: true, can_stop: true, ...over }) as Routine

describe('routineChange', () => {
  const scripts = [{ id: 's1', code_hash: 'hash1' }] as Script[]

  test('unchanged target, agent and script are left out', () => {
    expect(routineChange(routine(), routineFormOf(routine()), scripts)).toEqual({ name: 'Daily', prompt: 'Sum up', schedule: '0 9 * * 1-5', time_zone: 'Europe/Berlin' })
  })

  test('a newly picked script is approved at its code hash', () => {
    const form = { ...routineFormOf(routine()), scriptId: 's1', agentId: 'other-bot', target: 'c2' }
    expect(routineChange(routine(), form, scripts)).toMatchObject({ script_id: 's1', approve_script_hash: 'hash1', agent_user_id: 'other-bot', conversation_id: 'c2' })
  })

  test('removing the script sends an empty id and no approval', () => {
    const current = routine({ script_id: 's1' })
    const change = routineChange(current, { ...routineFormOf(current), scriptId: NO_SCRIPT }, scripts)
    expect(change.script_id).toBe('')
    expect(change.approve_script_hash).toBeUndefined()
  })
})

describe('routineActions', () => {
  test('a manager who is not the creator may pause and delete, not edit or resume', () => {
    expect(routineActions(routine({ can_edit: false, can_stop: true }))).toEqual({ pause: true, resume: false, edit: false, test: false, remove: true })
    expect(routineActions(routine({ status: 'paused', can_edit: false, can_stop: true })).resume).toBe(false)
  })

  test('the creator resumes a paused routine', () => {
    expect(routineActions(routine({ status: 'paused' }))).toMatchObject({ pause: false, resume: true })
  })
})

test('timeZoneChoices keeps a saved zone the engine does not list', () => {
  expect(timeZoneChoices('Mars/Base')[0]).toBe('Mars/Base')
})

describe('skills', () => {
  const draft = { source: '', file: null, name: '', description: '', body: '' }
  test('each way to add a skill needs its own fields', () => {
    expect(skillDraftReady('install', draft)).toBe(false)
    expect(skillDraftReady('install', { ...draft, source: ' owner/repo@skill ' })).toBe(true)
    expect(skillDraftReady('upload', draft)).toBe(false)
    expect(skillDraftReady('upload', { ...draft, file: new Blob(['zip']) })).toBe(true)
    expect(skillDraftReady('write', { ...draft, name: 'weekly-report', description: 'Reports' })).toBe(false)
    expect(skillDraftReady('write', { ...draft, name: 'weekly-report', description: 'Reports', body: 'Steps' })).toBe(true)
  })

  test('turning an agent on or off keeps each agent once', () => {
    expect(skillAgents(['default'], 'bot-1', true)).toEqual(['default', 'bot-1'])
    expect(skillAgents(['default', 'bot-1'], 'bot-1', true)).toEqual(['default', 'bot-1'])
    expect(skillAgents(['default', 'bot-1'], 'default', false)).toEqual(['bot-1'])
  })
})

// Regression: Edit on an external agent sent the custom agent's body to `PATCH …/agents/{id}`, which answers 422
// ("Edit an external agent with its own form").
describe('agentSave', () => {
  test('an external agent saves on its own route with only its own fields', () => {
    const external = agent({ kind: 'external', external: { scopes: ['tasks:read'], allow_dms: false, projects: [], last_seen_at: null, tokens: [], connections: [] } })
    const form = { ...agentFormOf(external), name: ' Muse ' }
    expect(form.allowDms).toBe(false)
    expect(agentSave(external, form)).toEqual({ external: true, input: { name: 'Muse', channel_ids: ['c1'], allow_dms: false, selected_users_only: false } })
  })

  test('a custom agent and a new one keep the custom body', () => {
    const form = agentFormOf(agent())
    expect(agentSave(agent(), form)).toEqual({ external: false, input: customAgentInput(form) })
    expect(agentSave(null, form).external).toBe(false)
  })
})
