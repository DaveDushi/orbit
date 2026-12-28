import { describe, expect, test } from 'bun:test'
import type { Permission } from '@orbit/api/generated/types.gen'

import { ACCOUNT_NAV, ADMIN_NAV, allowedNav, settingsSections, WORKSPACE_NAV } from './settings-nav'

// the server's `policy.Can` (server/internal/policy/policy.go), for the permissions these links use
const ADMIN: Permission[] = ['workspace.update', 'members.manage', 'api_tokens.manage', 'integrations.manage', 'chat.manage', 'apps.manage', 'workspace.export']
const OWNER: Permission[] = [...ADMIN, 'workspace.delete', 'workspace.transfer', 'billing.manage']
const labels = (items: readonly { label: string }[]) => items.map((item) => item.label)

describe('workspace settings links', () => {
  test('an owner sees every page, Billing only in Orbit Cloud', () => {
    expect(labels(allowedNav(WORKSPACE_NAV, OWNER, { cloud: true, agent: true }))).toEqual(['General', 'Members', 'Billing', 'Task fields', 'Emoji', 'Stickers', 'Reports', 'Agents', 'Connectors', 'File storage', 'GitHub', 'API & MCP', 'Apps', 'Webhooks', 'Import', 'Export', 'Danger zone'])
    expect(labels(allowedNav(WORKSPACE_NAV, OWNER))).not.toContain('Billing')
  })

  test('an admin has no Danger zone', () => {
    expect(labels(allowedNav(WORKSPACE_NAV, ADMIN, { agent: true }))).toEqual(['General', 'Members', 'Task fields', 'Emoji', 'Stickers', 'Reports', 'Agents', 'Connectors', 'File storage', 'GitHub', 'API & MCP', 'Apps', 'Webhooks', 'Import', 'Export'])
  })

  test('a member sees no admin pages', () => {
    expect(labels(allowedNav(WORKSPACE_NAV, [], { cloud: true, agent: true }))).toEqual(['General', 'Members', 'Billing', 'Task fields', 'Agents', 'Connectors', 'File storage', 'GitHub', 'API & MCP', 'Import'])
  })

  test('API & MCP shows to every role but a guest; Agents hides when the server says the agent is off', () => {
    for (const permissions of [OWNER, ADMIN, []]) {
      expect(labels(allowedNav(WORKSPACE_NAV, permissions, { agent: false }))).toContain('API & MCP')
      expect(labels(allowedNav(WORKSPACE_NAV, permissions, { agent: false }))).not.toContain('Agents')
    }
    expect(labels(allowedNav(WORKSPACE_NAV, [], { agent: true }, true))).not.toContain('API & MCP')
  })

  test('a guest sees only the Settings page itself', () => {
    expect(labels(allowedNav(WORKSPACE_NAV, [], { cloud: true, agent: true }, true))).toEqual(['General'])
  })
})

test('My suggestions shows only to people who may suggest a change', () => {
  expect(labels(allowedNav(ACCOUNT_NAV, []))).not.toContain('My suggestions')
  expect(labels(allowedNav(ACCOUNT_NAV, [], { suggestions: true }))).toContain('My suggestions')
  expect(labels(allowedNav(ACCOUNT_NAV, [], { suggestions: true }, true))).not.toContain('My suggestions')
})

test('Feedback & fixes shows only while Suggest a change is on', () => {
  expect(labels(allowedNav(ADMIN_NAV, []))).not.toContain('Feedback & fixes')
  expect(labels(allowedNav(ADMIN_NAV, [], { improvements: true }))).toContain('Feedback & fixes')
})

describe('the Settings page sections', () => {
  const view = (sections: ReturnType<typeof settingsSections>) => Object.fromEntries(sections.map((section) => [section.title, labels(section.items)]))
  const ACCOUNT = ['Profile', 'Security', 'Sessions', 'GitHub', 'Blocked people', 'Appearance', 'Notifications']

  test('an instance admin who owns the workspace sees Workspace, Account and Admin, without General in Workspace', () => {
    expect(view(settingsSections(OWNER, { agent: true }, false, true))).toEqual({
      Workspace: ['Members', 'Task fields', 'Emoji', 'Stickers', 'Reports', 'Agents', 'Connectors', 'File storage', 'GitHub', 'API & MCP', 'Apps', 'Webhooks', 'Import', 'Export', 'Danger zone'],
      Account: [...ACCOUNT, 'Ask bar'],
      Admin: ['General', 'Users', 'Outgoing email (SMTP)', 'Limits', 'Storage', 'Backups', 'Audit log', 'Background jobs'],
    })
  })

  test('a member sees Workspace without the admin pages, and no Admin section', () => {
    expect(view(settingsSections([], { cloud: true, agent: true }, false, false))).toEqual({ Workspace: ['Members', 'Billing', 'Task fields', 'Agents', 'Connectors', 'File storage', 'GitHub', 'API & MCP', 'Import'], Account: [...ACCOUNT, 'Ask bar'] })
  })

  test('a guest sees only Account', () => {
    expect(view(settingsSections([], { cloud: true, agent: true }, true, false))).toEqual({ Account: ACCOUNT.filter((label) => label !== 'GitHub') })
  })

  test('Admin follows the instance admin flag, not the workspace role', () => {
    expect(view(settingsSections([], {}, true, true)).Admin).toContain('Users')
  })

  test('every page has one row only: Agents is one page', () => {
    const hrefs = settingsSections(OWNER, { agent: true, cloud: true, improvements: true }, false, true).flatMap((section) => section.items.map((item) => item.href))
    expect(new Set(hrefs).size).toBe(hrefs.length)
    expect(hrefs.filter((href) => href.includes('agentic'))).toEqual(['/settings/agentic'])
  })
})
