import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  addBookmark,
  createManagedApp,
  readBookmarks,
  removeBookmark,
  deleteManagedApp,
  readApps,
  readManagedApps,
  rotateManagedAppSecret,
  updateManagedApp,
  type ManagedAppInput,
} from '@orbit/api/apps'
import { apiClient } from '@/api/client'

const visibleKey = (workspaceId: string) => ['apps', workspaceId] as const
const managedKey = (workspaceId: string) => ['workspace-apps', workspaceId] as const

/** The apps this member may open. */
export function useApps(workspaceId: string) {
  return useQuery({ queryKey: visibleKey(workspaceId), queryFn: () => readApps(apiClient, workspaceId), enabled: workspaceId !== '' })
}

export function useManagedApps(workspaceId: string, enabled: boolean) {
  return useQuery({ queryKey: managedKey(workspaceId), queryFn: () => readManagedApps(apiClient, workspaceId), enabled })
}

function useRefresh(workspaceId: string) {
  const queryClient = useQueryClient()
  return () => {
    void queryClient.invalidateQueries({ queryKey: managedKey(workspaceId) })
    void queryClient.invalidateQueries({ queryKey: visibleKey(workspaceId) })
  }
}

export function useCreateManagedApp(workspaceId: string) {
  const onSettled = useRefresh(workspaceId)
  return useMutation({ mutationFn: (input: ManagedAppInput) => createManagedApp(apiClient, workspaceId, input), onSettled })
}

export function useUpdateManagedApp(workspaceId: string) {
  const onSettled = useRefresh(workspaceId)
  return useMutation({ mutationFn: ({ id, input }: { id: string; input: ManagedAppInput }) => updateManagedApp(apiClient, workspaceId, id, input), onSettled })
}

export function useDeleteManagedApp(workspaceId: string) {
  const onSettled = useRefresh(workspaceId)
  return useMutation({ mutationFn: (id: string) => deleteManagedApp(apiClient, workspaceId, id), onSettled })
}

export function useRotateManagedAppSecret(workspaceId: string) {
  const onSettled = useRefresh(workspaceId)
  return useMutation({ mutationFn: (id: string) => rotateManagedAppSecret(apiClient, workspaceId, id), onSettled })
}

const bookmarksKey = (workspaceId: string) => ['bookmarks', workspaceId] as const

/** This person's own bookmarks in the workspace. */
export function useBookmarks(workspaceId: string) {
  return useQuery({ queryKey: bookmarksKey(workspaceId), queryFn: () => readBookmarks(apiClient, workspaceId), enabled: workspaceId !== '' })
}

export function useAddBookmark(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: { name: string; url: string }) => addBookmark(apiClient, workspaceId, input),
    onSettled: () => queryClient.invalidateQueries({ queryKey: bookmarksKey(workspaceId) }),
  })
}

export function useRemoveBookmark(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => removeBookmark(apiClient, workspaceId, id),
    onSettled: () => queryClient.invalidateQueries({ queryKey: bookmarksKey(workspaceId) }),
  })
}
