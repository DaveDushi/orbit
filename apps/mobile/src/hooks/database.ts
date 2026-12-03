/** Docs databases, read-only on the phone: the web app edits properties, views and values. */
import type { ViewContext } from '@orbit/database/types'
import { parseDatabase } from '@orbit/database/values'
import { useQuery } from '@tanstack/react-query'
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
