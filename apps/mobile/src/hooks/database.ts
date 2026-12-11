/** Docs databases, read-only on the phone: the web app edits properties, views and values. */
import { refetchWhileIndexing, retryRows } from '@orbit/database/errors'
import { FIRST_PAGE, loadedRows, nextPageParam, type PageParam, relatedPagesOf, type RowPages } from '@orbit/database/pages'
import type { Property, ViewContext } from '@orbit/database/types'
import { parseDatabase, parseRow } from '@orbit/database/values'
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { useMemo, useState } from 'react'

import * as api from '../data/database-api'
import { keys } from '../data/keys'
import { useOrbit } from '../orbit-context'
import { useMembers } from '../queries'

export function useDatabase(databaseId: string | null) {
  const { client, workspaceId } = useOrbit()
  return useQuery({
    queryKey: keys.database(workspaceId, databaseId ?? ''),
    queryFn: () => api.database(client, workspaceId, databaseId!),
    select: parseDatabase,
    enabled: databaseId !== null,
  })
}

/**
 * The rows of a view a page at a time (`POST …/query`, its filter and sorts on the server), parsed for display. A
 * large database answers `database_indexing` while the jobs fill its keys: the query asks again after Retry-After.
 */
export function useViewRows(databaseId: string, viewId: string | null, properties: readonly Property[]) {
  const { client, workspaceId } = useOrbit()
  const query = useInfiniteQuery({
    queryKey: [...keys.database(workspaceId, databaseId), 'rows', viewId],
    enabled: viewId !== null,
    initialPageParam: FIRST_PAGE,
    queryFn: ({ pageParam }) => api.rowPage(client, workspaceId, databaseId, viewId!, (pageParam as PageParam).cursor),
    getNextPageParam: nextPageParam,
    retry: retryRows,
    refetchInterval: refetchWhileIndexing,
  })
  const data = query.data as RowPages | undefined
  const rows = useMemo(() => loadedRows(data).map((row) => parseRow(row, properties)), [data, properties])
  const relatedPages = useMemo(() => relatedPagesOf(data), [data])
  return { query, rows, relatedPages, total: data?.pages[0]?.total ?? 0 }
}

/** One live row with its computed values (a row page's properties). */
export function useDatabaseRow(databaseId: string, rowId: string) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: [...keys.database(workspaceId, databaseId), 'row', rowId], queryFn: () => api.row(client, workspaceId, databaseId, rowId) })
}

/** The viewer, the members and the clock that `@orbit/database` formats and filters with. */
export function useViewContext(): ViewContext {
  const { user } = useOrbit()
  const members = useMembers()
  const [now] = useState(() => Date.now())
  const [timeZone] = useState(() => Intl.DateTimeFormat().resolvedOptions().timeZone)
  return useMemo(
    () => ({ userId: user.id, now, timeZone, members: new Map((members.data ?? []).map((member) => [member.user_id, member.display_name])) }),
    [members.data, now, timeZone, user.id],
  )
}
