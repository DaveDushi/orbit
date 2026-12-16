import { useEffect } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { apiClient, type createApiClient } from '@/api/client'
import { recordPageVisit, setPageLock } from '@orbit/api/generated/sdk.gen'
import type { Page } from '@orbit/api/generated/types.gen'
import { queryKeys } from '@/api/queryKeys'
import { reconcilePage } from './pages'

type ApiClient = ReturnType<typeof createApiClient>

/** A page stays open this long before it counts as visited (skims through the tree do not). */
const VISIT_AFTER_MS = 1500

async function lockPage(client: ApiClient, workspaceId: string, pageId: string, locked: boolean): Promise<Page> {
  const { data } = await setPageLock({ client, path: { workspace_id: workspaceId, page_id: pageId }, body: { locked }, throwOnError: true })
  if (!data) throw new Error('Lock response was empty.')
  return data
}

/**
 * Locks or unlocks a page (any member who can see it). The server then closes every co-editing socket of the page
 * with 4423, so open editors (this one too) reload the page and reconnect read-only or editable.
 */
export function useSetPageLock(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation<Page, Error, { pageId: string; locked: boolean }>({
    mutationFn: ({ pageId, locked }) => lockPage(apiClient, workspaceId, pageId, locked),
    onSuccess: (page) => reconcilePage(queryClient, workspaceId, page),
  })
}

/**
 * Records a visit once the page has stayed open for {@link VISIT_AFTER_MS} (one per mount: background refetches and
 * realtime refreshes never count). Failures are ignored; the recent list is a convenience.
 */
export function usePageVisit(workspaceId: string, pageId: string, enabled = true) {
  const queryClient = useQueryClient()
  useEffect(() => {
    if (!enabled) return
    const timer = setTimeout(() => {
      recordPageVisit({ client: apiClient, path: { workspace_id: workspaceId, page_id: pageId }, throwOnError: true })
        .then(() => Promise.all([
          queryClient.invalidateQueries({ queryKey: queryKeys.pages.recent(workspaceId) }),
          // ⌘K's recent items
          queryClient.invalidateQueries({ queryKey: ['workspace', workspaceId, 'search', 'recent'] }),
        ]))
        .catch(() => {})
    }, VISIT_AFTER_MS)
    return () => clearTimeout(timer)
  }, [workspaceId, pageId, enabled, queryClient])
}
