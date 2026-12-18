import { afterEach, expect, test } from 'bun:test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import type { Task, TaskStatusDef, TaskViewState } from '@/features/tasks/api/models'
import { TaskDetail } from './TaskDetail'
import { testWorkspace } from '@/test/workspace'

const originalFetch = globalThis.fetch
afterEach(() => { globalThis.fetch = originalFetch })

const workspace = testWorkspace()
const project = { id: 'project-1', workspace_id: 'workspace-1', name: 'Launch', key: 'ORB', color: '#e0457b', created_at: '', updated_at: '', version: 1, auto_close_parent: true, auto_close_sub_issues: true, private: false }
const todo: TaskStatusDef = { id: 'todo', projectId: 'project-1', name: 'Todo', description: '', color: '#888', category: 'unstarted', position: 0, version: 1 }
const task: Task = {
  id: 'task-3f2a', identifier: 'ORB-3F2A', title: 'Write the launch post', description: '', statusId: 'todo',
  position: 0, priority: 'none', assigneeIds: [], creatorId: 'user-1', projectId: 'project-1', labels: [], attachments: [],
  dueAt: null, createdAt: '', updatedAt: '', comments: [], activity: [], version: 1, duplicateOf: null, blocked: false,
}
const state: TaskViewState = { currentUserId: 'user-1', users: [], statuses: [todo], labels: [], tasks: [task] }
const node = (id: string, kind: 'file' | 'folder', name: string) => ({
  id, parent_id: null, kind, name, size: kind === 'file' ? 2048 : null, mime: kind === 'file' ? 'text/csv' : null, created_by: null,
  created_at: '', updated_by: null, updated_at: '', trashed_at: null, media: null, preview: null,
})
const pricing = { node_id: 'node-pricing', kind: 'file', name: 'Pricing.csv', accessible: true, folder_path: 'Sales', node: node('node-pricing', 'file', 'Pricing.csv'), linked_at: '2026-12-18T00:00:00Z' }
const hidden = { node_id: 'node-salaries', kind: 'file', name: 'Salaries.pdf', accessible: false, folder_path: null, node: null, linked_at: '2026-12-18T00:00:00Z' }

type Call = { method: string; path: string; body?: unknown }

function api(calls: Call[]) {
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    const path = new URL(request.url).pathname
    const body = request.method === 'POST' ? await request.json() : undefined
    calls.push({ method: request.method, path, body })
    if (path.endsWith('/drive-links') && request.method === 'GET') return Response.json([pricing, hidden])
    if (path.endsWith('/drive-links') && request.method === 'POST') return Response.json({ ...pricing, node_id: 'node-notes', name: 'Notes.txt' }, { status: 201 })
    if (request.method === 'DELETE') return new Response(null, { status: 204 })
    if (path.endsWith('/drive/nodes')) return Response.json({ items: [node('node-pricing', 'file', 'Pricing.csv'), node('node-notes', 'file', 'Notes.txt')], next_offset: null })
    if (path.endsWith('/github-links') || path.endsWith('/relations') || path.endsWith('/linked-docs')) return Response.json([])
    if (path.endsWith('/projects')) return Response.json({ items: [project], next_cursor: null })
    return Response.json({ items: [], next_cursor: null })
  }) as unknown as typeof fetch
}
const writes = (calls: Call[]) => calls.filter((call) => call.method !== 'GET')

function Wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return <QueryClientProvider client={client}><MemoryRouter><WorkspaceContext.Provider value={{ workspace, workspaces: [workspace], selectWorkspace: () => {} }}>{children}</WorkspaceContext.Provider></MemoryRouter></QueryClientProvider>
}

test('Link from Drive links a picked file, an item without Drive access stays a greyed name, and × unlinks', async () => {
  const calls: Call[] = []
  api(calls)
  const view = render(<TaskDetail task={task} project={project} state={state} onClose={() => {}} />, { wrapper: Wrapper })
  const section = await view.findByRole('region', { name: 'Drive' })
  expect(within(section).getByRole('button', { name: /^Pricing\.csv/ })).toBeTruthy()
  expect(within(section).getByLabelText('Open Pricing.csv in Drive').getAttribute('href')).toBe('/drive')
  // no access: no button, no Drive link, only the name and "No access"
  expect(within(section).queryByRole('button', { name: /Salaries\.pdf.*No access/ })).toBeNull()
  expect(within(section).getByText('Salaries.pdf').closest('span[title]')).toBeTruthy()
  expect(within(section).queryByLabelText('Open Salaries.pdf in Drive')).toBeNull()

  fireEvent.click(view.getByRole('button', { name: 'Link from Drive' }))
  const picker = await view.findByRole('dialog', { name: 'Link from Drive' })
  const option = await within(picker).findByRole('option', { name: /Notes\.txt/ })
  expect(within(picker).getByRole('option', { name: /Pricing\.csv/ }).getAttribute('aria-disabled')).toBe('true')
  fireEvent.click(option)
  await waitFor(() => expect(writes(calls)).toEqual([
    { method: 'POST', path: '/api/v1/workspaces/workspace-1/tasks/task-3f2a/drive-links', body: { node_id: 'node-notes' } },
  ]))

  fireEvent.click(within(section).getByRole('button', { name: 'Unlink Salaries.pdf' }))
  await waitFor(() => expect(writes(calls).at(-1)).toEqual(
    { method: 'DELETE', path: '/api/v1/workspaces/workspace-1/tasks/task-3f2a/drive-links/node-salaries', body: undefined },
  ))
}, 20000)
