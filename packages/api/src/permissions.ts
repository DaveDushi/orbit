import type { Permission } from './generated/types.gen'

/** What each permission lets a member do, in words. */
const PERMISSION_LABELS: Record<Permission, { label: string; help: string }> = {
  'workspace.update': { label: 'Change the workspace name and logo', help: 'Rename the workspace and change its logo.' },
  'workspace.delete': { label: 'Delete the workspace', help: 'Move the workspace to the trash.' },
  'workspace.transfer': { label: 'Transfer ownership', help: 'Make another member the owner.' },
  'members.manage': { label: 'Manage members', help: 'Invite people, revoke invitations, and suspend or remove ordinary members. Never makes or changes admins.' },
  'audit.view': { label: 'View the audit log', help: 'Read the log of changes through the API. It also names changes in private projects.' },
  'api_tokens.manage': { label: 'Manage API tokens', help: 'Create and revoke API tokens and service accounts.' },
  'integrations.manage': { label: 'Manage GitHub and support email', help: 'Connect GitHub and support mailboxes to the projects the member sees.' },
  'teamspaces.delete': { label: 'Delete teamspaces', help: 'Delete empty teamspaces.' },
  'pages.purge': { label: 'Permanently delete pages and tasks', help: 'Delete teamspace docs, and tasks and projects of every project the member sees, forever.' },
  'views.manage_shared': { label: 'Manage shared views', help: 'Edit and delete workspace views that other members made.' },
  'comments.moderate': { label: 'Moderate comments', help: 'Delete comments that other members wrote.' },
  'chat.manage': { label: 'Manage chat', help: 'Manage categories, channels, emoji and stickers, delete messages of other members, and handle message reports. A report shows the reported message, also from a private conversation.' },
  'billing.manage': { label: 'Manage billing', help: "Subscribe to and manage the workspace's Orbit Cloud plan." },
  'storage.manage': { label: 'Manage file storage', help: "Connect the workspace's own S3 bucket and manage its stored files." },
  'agent_memory.manage': { label: 'Manage the agent’s memory', help: 'Delete memories of the agent’s team memory.' },
  'apps.manage': { label: 'Manage apps', help: "Add, change and remove the workspace's apps and their sign-in clients." },
  'workspace.export': { label: 'Export the workspace', help: 'Export what the member can see as a ZIP file.' },
  'drive.purge': { label: 'Permanently delete Drive files', help: 'Delete files and folders of the Drive trash forever.' },
  'drive.shares.manage': { label: 'Manage public Drive links', help: 'Turn off public links that other members made.' },
  'routines.manage': { label: 'Manage routines', help: "See, pause and delete every member's agent routines." },
  'label_rules.manage': { label: 'Manage label rules', help: 'Change the rules that assign people by label, in the projects the member sees.' },
  'roles.manage': { label: 'Manage roles', help: "Create, change and delete the workspace's custom roles, and give them to members." },
  'projects.view_private': { label: 'See private projects', help: 'See private projects that the member does not belong to, with their tasks.' },
  'tasks.purge': { label: 'Permanently delete tasks', help: 'Delete the tasks of a project, or the project in the trash, forever.' },
  'projects.manage': { label: 'Manage projects', help: 'Change the settings, icon, access, statuses and labels of a project the member sees, and delete or restore it.' },
  'agents.manage': { label: 'Manage agents', help: 'Set up the team agent, custom and external agents, their tools and skills.' },
  'time.manage': { label: 'Manage time entries', help: "Log time for other members, and edit and delete the time they logged, in the projects the member sees." },
}

/** A permission of a newer server has no label here yet. */
export const permissionLabel = (permission: Permission) => PERMISSION_LABELS[permission]?.label ?? permission
export const permissionHelp = (permission: Permission) => PERMISSION_LABELS[permission]?.help ?? ''

/** `project_permissions` is absent on an older server. */
type Grants = { permissions: Permission[]; project_permissions?: { project_id: string; permissions: Permission[] }[] }

/**
 * Whether the caller holds `permission` in one project: workspace-wide, or through a grant for that project (from a
 * custom role or direct). Mirrors `Actor.CanIn` in `server/internal/policy/actor.go`.
 */
export function canIn(workspace: Grants, permission: Permission, projectId: string | undefined): boolean {
  if (workspace.permissions.includes(permission)) return true
  if (projectId === undefined) return false
  return workspace.project_permissions?.some((grant) => grant.project_id === projectId && grant.permissions.includes(permission)) ?? false
}

/** Mirrors the server's `can_purge_task`: `pages.purge` anywhere, or `tasks.purge` in the task's project. */
export function canPurgeTask(workspace: Grants, projectId: string | undefined): boolean {
  return workspace.permissions.includes('pages.purge') || canIn(workspace, 'tasks.purge', projectId)
}
