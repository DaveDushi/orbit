import { expect, test } from 'bun:test'
import { canIn, canPurgeTask } from './permissions'

test('a workspace-wide permission covers every project', () => {
  const workspace = { permissions: ['tasks.purge' as const], project_permissions: [] }
  expect(canIn(workspace, 'tasks.purge', 'p1')).toBe(true)
  expect(canIn(workspace, 'tasks.purge', 'p2')).toBe(true)
  expect(canPurgeTask(workspace, 'p2')).toBe(true)
})

test('a project grant covers only that project', () => {
  const workspace = { permissions: [], project_permissions: [{ project_id: 'p1', permissions: ['tasks.purge' as const] }] }
  expect(canIn(workspace, 'tasks.purge', 'p1')).toBe(true)
  expect(canIn(workspace, 'tasks.purge', 'p2')).toBe(false)
  expect(canIn(workspace, 'comments.moderate', 'p1')).toBe(false)
  expect(canPurgeTask(workspace, 'p1')).toBe(true)
  expect(canPurgeTask(workspace, 'p2')).toBe(false)
})

test('pages.purge purges tasks in every project', () => {
  expect(canPurgeTask({ permissions: ['pages.purge'], project_permissions: [] }, 'p1')).toBe(true)
})

test('no grant, or no project_permissions field, purges nothing', () => {
  expect(canPurgeTask({ permissions: ['audit.view'], project_permissions: [] }, 'p1')).toBe(false)
  expect(canPurgeTask({ permissions: [] }, 'p1')).toBe(false)
})

test('projects.manage granted in one project manages only that project', () => {
  const workspace = { permissions: [], project_permissions: [{ project_id: 'p1', permissions: ['projects.manage' as const] }] }
  expect(canIn(workspace, 'projects.manage', 'p1')).toBe(true)
  expect(canIn(workspace, 'projects.manage', 'p2')).toBe(false)
  expect(canIn({ permissions: ['projects.manage'], project_permissions: [] }, 'projects.manage', 'p2')).toBe(true)
  expect(canIn(workspace, 'projects.manage', undefined)).toBe(false)
})
