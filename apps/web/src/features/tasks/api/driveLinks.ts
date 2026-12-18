// Drive files and folders linked to tasks: the task's "Drive" section, and the item's linked tasks in Drive. A link
// points at the Drive item, so a rename or move in Drive shows here; an item in the Drive trash is left out.
import { queryOptions, useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { apiClient } from '@/api/client'
import { queryKeys } from '@/api/queryKeys'
import { linkDriveItem, listDriveLinkedTasks, listTaskDriveLinks, unlinkDriveItem } from '@orbit/api/generated/sdk.gen'
import type { LinkedDriveItem, LinkedTask } from '@orbit/api/generated/types.gen'

export function taskDriveLinksQuery(workspaceId: string, taskId: string, enabled = true) {
  return queryOptions({
    queryKey: queryKeys.taskDriveLinks(workspaceId, taskId),
    enabled,
    queryFn: async (): Promise<LinkedDriveItem[]> => {
      const { data } = await listTaskDriveLinks({ client: apiClient, path: { workspace_id: workspaceId, task_id: taskId }, throwOnError: true })
      return data
    },
  })
}

export function useTaskDriveLinks(workspaceId: string, taskId: string | undefined) {
  return useQuery(taskDriveLinksQuery(workspaceId, taskId ?? '', Boolean(taskId)))
}

export function useDriveLinkedTasks(workspaceId: string, nodeId: string) {
  return useQuery({
    queryKey: queryKeys.driveLinkedTasks(workspaceId, nodeId),
    queryFn: async (): Promise<LinkedTask[]> => {
      const { data } = await listDriveLinkedTasks({ client: apiClient, path: { workspace_id: workspaceId, node_id: nodeId }, throwOnError: true })
      return data
    },
  })
}

export interface DriveLink {
  taskId: string
  nodeId: string
}

/** After a link or unlink: the task's Drive items and activity, and the item's linked tasks. */
function invalidateDriveLink(queryClient: QueryClient, workspaceId: string, { taskId, nodeId }: DriveLink) {
  void queryClient.invalidateQueries({ queryKey: queryKeys.taskDriveLinks(workspaceId, taskId) })
  void queryClient.invalidateQueries({ queryKey: queryKeys.taskActivity(workspaceId, taskId) })
  void queryClient.invalidateQueries({ queryKey: queryKeys.driveLinkedTasks(workspaceId, nodeId) })
}

/** Link and unlink, from a task or from a Drive item. */
export function useDriveLinkWrites(workspaceId: string) {
  const queryClient = useQueryClient()
  const link = useMutation<LinkedDriveItem, Error, DriveLink>({
    mutationFn: async ({ taskId, nodeId }) => {
      const { data } = await linkDriveItem({ client: apiClient, path: { workspace_id: workspaceId, task_id: taskId }, body: { node_id: nodeId }, throwOnError: true })
      return data
    },
    onSettled: (_item, _error, variables) => invalidateDriveLink(queryClient, workspaceId, variables),
  })
  const unlink = useMutation<void, Error, DriveLink>({
    mutationFn: async ({ taskId, nodeId }) => {
      await unlinkDriveItem({ client: apiClient, path: { workspace_id: workspaceId, task_id: taskId, node_id: nodeId }, throwOnError: true })
    },
    onSettled: (_result, _error, variables) => invalidateDriveLink(queryClient, workspaceId, variables),
  })
  return { link, unlink }
}
