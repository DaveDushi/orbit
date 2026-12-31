/**
 * Code workspaces (server/internal/codevm, .ai/project-vms.md): a GitHub-connected project's own exe.dev VM, where a
 * coding agent works on a brief from an Orbit agent and Orbit opens a pull request on a new branch. Admin → Code
 * workspaces holds the exe.dev key and the limits; each project has its switch in its GitHub settings. Not in the
 * OpenAPI contract.
 */
import type { Client } from './generated/client/index'

export type VmStatus = 'none' | 'creating' | 'running' | 'paused' | 'deleting' | 'failed'

export type CodeTaskStatus = 'queued' | 'starting' | 'preparing' | 'running' | 'publishing' | 'done' | 'failed' | 'cancelled'

export interface CodeTask {
  task_id: string
  project_id: string
  repository: string
  title: string
  status: CodeTaskStatus
  branch: string | null
  pull_number: number | null
  pull_url: string | null
  files_changed: number
  additions: number
  deletions: number
  result: string | null
  error: string | null
  model_cost_usd: number
  created_at: number
}

export interface ProjectCodeWorkspace {
  /** An installation admin turned code workspaces on and saved the exe.dev key. */
  available: boolean
  /** The project has a GitHub repository. */
  connected: boolean
  repository: string | null
  enabled: boolean
  vm_status: VmStatus
  last_active_at: number | null
  /** Owners and admins only. */
  vm_error?: string | null
  setup_script?: string
  can_manage: boolean
  hourly_usd: number
  cap_usd: number
  /** The workspace's VM cost this month. */
  month_cost_usd: number
  last_task: CodeTask | null
}

export interface CodeSettings {
  enabled: boolean
  cpu: number
  memory_gb: number
  idle_minutes: number
  monthly_cap_cents: number
  task_minutes: number
  task_budget_cents: number
}

export interface CodeAdminVm {
  project_id: string
  project_name: string
  workspace_name: string
  repository: string | null
  vm_name: string
  vm_status: VmStatus
  enabled: boolean
  last_active_at: number | null
  vm_error: string | null
}

export interface CodeAdminView {
  settings: CodeSettings
  has_api_key: boolean
  api_key_hint: string
  /** The server has an app key (the exe.dev key is sealed with it). */
  app_key: boolean
  vms: CodeAdminVm[]
  month_cost_usd: number
  hourly_usd: number
  tag: string
  /** The exe.dev command that makes a key limited to the needed commands and to the tag. */
  key_command: string
}

const projectPath = (workspaceId: string, projectId: string) =>
  `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/projects/${encodeURIComponent(projectId)}/code-workspace`

export async function readProjectCodeWorkspace(client: Client, workspaceId: string, projectId: string): Promise<ProjectCodeWorkspace> {
  const { data } = await client.get({ url: projectPath(workspaceId, projectId), throwOnError: true })
  return data as ProjectCodeWorkspace
}

export async function saveProjectCodeWorkspace(
  client: Client,
  workspaceId: string,
  projectId: string,
  change: { enabled: boolean; setup_script?: string },
): Promise<ProjectCodeWorkspace> {
  const { data } = await client.put({ url: projectPath(workspaceId, projectId), body: change, throwOnError: true })
  return data as ProjectCodeWorkspace
}

export async function readCodeAdmin(client: Client): Promise<CodeAdminView> {
  const { data } = await client.get({ url: '/api/v1/admin/settings/code-workspaces', throwOnError: true })
  return data as CodeAdminView
}

/** api_key: absent keeps the saved key, '' removes it. */
export async function saveCodeAdmin(client: Client, settings: CodeSettings & { api_key?: string }): Promise<CodeAdminView> {
  const { data } = await client.put({ url: '/api/v1/admin/settings/code-workspaces', body: settings, throwOnError: true })
  return data as CodeAdminView
}

export async function testCodeAdmin(client: Client): Promise<{ ok: boolean; detail: string }> {
  const { data } = await client.post({ url: '/api/v1/admin/settings/code-workspaces/test', throwOnError: true })
  return data as { ok: boolean; detail: string }
}

/** The VM's state in words. */
export function vmStatusText(status: VmStatus): string {
  switch (status) {
    case 'none':
      return 'No VM yet (made on the first task)'
    case 'creating':
      return 'Creating the VM…'
    case 'running':
      return 'Running'
    case 'paused':
      return 'Paused (costs nothing but its disk)'
    case 'deleting':
      return 'Deleting…'
    case 'failed':
      return 'Failed'
  }
}

export const codeTaskStatusText: Record<CodeTaskStatus, string> = {
  queued: 'Waiting',
  starting: 'Starting the VM',
  preparing: 'Getting the code',
  running: 'Coding agent working',
  publishing: 'Opening the pull request',
  done: 'Done',
  failed: 'Failed',
  cancelled: 'Cancelled',
}

/** A dollar amount: $0.105, $1.20, $20. */
export function usdText(value: number): string {
  if (value === 0) return '$0'
  if (value < 1) return `$${value.toFixed(value < 0.1 ? 3 : 2)}`
  return Number.isInteger(value) ? `$${value}` : `$${value.toFixed(2)}`
}
