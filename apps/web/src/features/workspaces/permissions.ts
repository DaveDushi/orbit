import { useContext } from 'react'
import { canIn } from '@orbit/api/permissions'
import type { Permission } from '@orbit/api/generated/types.gen'
import { useCurrentUser } from '@/features/auth/api'
import { useWorkspace, WorkspaceContext } from './workspaceContext'

/**
 * Whether the caller holds `permission` in the current workspace, from their role or custom role. The list comes with the
 * workspace record (rules: `server/internal/policy/policy.go`), so this never makes a request.
 * It only decides what to show: the server checks the same table on every call.
 */
export function useCan(permission: Permission): boolean {
  return useWorkspace().workspace.permissions.includes(permission)
}

/** As `canIn`, in the current workspace. */
export function useCanIn(permission: Permission, projectId: string | undefined): boolean {
  return canIn(useWorkspace().workspace, permission, projectId)
}

/**
 * A guest of the current workspace: it sees only Chat, its own channels and the people in them (the server
 * refuses the rest). Outside a workspace (the operator frame) nobody is a guest.
 */
export function useIsGuest(): boolean {
  return useContext(WorkspaceContext)?.workspace.role === 'guest'
}

/** Can open Admin: the root user or an instance admin. */
export function useIsInstallationAdmin(): boolean {
  return useCurrentUser().data?.installation_admin ?? false
}

/** The root user, who also chooses the instance admins. */
export function useIsRoot(): boolean {
  return useCurrentUser().data?.root ?? false
}

export { canIn, canPurgeTask } from '@orbit/api/permissions'

/**
 * Manages the workspace's mail (domains, mailboxes, providers, labels). Fork: `mail.manage` is not a published
 * permission (custom roles cannot hold it); the server gives it to owners and admins (`policy.Can`).
 */
export function useCanManageMail(): boolean {
  const role = useContext(WorkspaceContext)?.workspace.role
  return role === 'owner' || role === 'admin'
}
