import { expect, test } from 'bun:test'
import { AGENTIC_TABS, agenticTabsView } from './settingsNav'

const labels = (view: ReturnType<typeof agenticTabsView>) => view.tabs.map((tab) => tab.label)
const ALL = ['Agents', 'Routines', 'Skills', 'Models & billing', 'Safety', 'Memory']

test('every section shows and stays on its address', () => {
  for (const [path, label] of [['/settings/agentic/agents', 'Agents'], ['/settings/agentic/agents/', 'Agents'], ['/settings/agentic/routines', 'Routines'], ['/settings/agentic/skills', 'Skills'], ['/settings/agentic/models', 'Models & billing'], ['/settings/agentic/safety', 'Safety'], ['/settings/agentic/memory', 'Memory']]) {
    const view = agenticTabsView(AGENTIC_TABS, true, path)
    expect(labels(view)).toEqual(ALL)
    expect(view.current?.label).toBe(label)
    expect(view.redirect).toBeNull()
  }
})

test("an agent's Internet access page is on the Agents tab", () => {
  const view = agenticTabsView(AGENTIC_TABS, true, '/settings/agentic/agents/a1/internet')
  expect(view.current?.label).toBe('Agents')
  expect(view.redirect).toBeNull()
})

test('the old tabs go to their new sections: You to Agents, Workspace and Admin to Models & billing', () => {
  for (const agent of [true, null]) {
    expect(agenticTabsView(AGENTIC_TABS, agent, '/settings/agentic').redirect).toBe('/settings/agentic/agents')
    expect(agenticTabsView(AGENTIC_TABS, agent, '/settings/agentic/').redirect).toBe('/settings/agentic/agents')
    expect(agenticTabsView(AGENTIC_TABS, agent, '/settings/agentic/bots').redirect).toBe('/settings/agentic/agents')
  }
  for (const agent of [true, false, null]) {
    expect(agenticTabsView(AGENTIC_TABS, agent, '/settings/agentic/workspace').redirect).toBe('/settings/agentic/models')
    expect(agenticTabsView(AGENTIC_TABS, agent, '/settings/agentic/admin/').redirect).toBe('/settings/agentic/models')
  }
})

test("the old Connected services sign-in comes back to Connectors, where that card is now", () => {
  expect(agenticTabsView(AGENTIC_TABS, true, '/settings/agentic/workspace', '?agent_tool_connect=connected').redirect).toBe('/settings/connectors')
})

test('with the agent off no tab shows, the page and unknown addresses go to API & MCP, and a tab link still opens', () => {
  expect(labels(agenticTabsView(AGENTIC_TABS, false, '/settings/agentic/agents'))).toEqual([])
  for (const path of ['/settings/agentic', '/settings/agentic/', '/settings/agentic/bots']) expect(agenticTabsView(AGENTIC_TABS, false, path).redirect).toBe('/settings/api')
  const memory = agenticTabsView(AGENTIC_TABS, false, '/settings/agentic/memory')
  expect(memory.redirect).toBeNull()
  expect(memory.current?.label).toBe('Memory')
  // while the answer failed, the tabs show (they load or say they failed)
  expect(labels(agenticTabsView(AGENTIC_TABS, null, '/settings/agentic/agents'))).toEqual(ALL)
})
