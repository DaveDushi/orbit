import { useQueryClient } from '@tanstack/react-query'
import { type ReactNode, useEffect, useState } from 'react'

import { cacheStorage } from './cache-file'
import { cacheBuster, createQueryStore, type QueryStore } from './data/persist'

/** Each account's query cache on disk (`data/persist.ts`), one file per account slot. Sign-out deletes the account's. */
const stores = new Map<string, QueryStore>()

const storeOf = (slot: string) => {
  let store = stores.get(slot)
  if (!store) {
    store = createQueryStore(cacheStorage, `orbit-query-cache-${slot}`)
    stores.set(slot, store)
  }
  return store
}

/** Deletes an account's cache on disk; no save that still waits writes it again. */
export const forgetCache = (slot: string) => storeOf(slot).forget().catch(() => undefined)

/** Deletes the one cache file of versions before accounts. */
export const forgetLegacyCache = () => Promise.resolve().then(() => cacheStorage.removeItem('orbit-query-cache')).catch(() => undefined)

/**
 * Loads the open account's saved lists before the screens render, so they open with the last data and refresh in
 * place, then keeps saving the cache while the account is open.
 */
export function PersistedCache({ slot, server, userId, children }: { slot: string; server: string; userId: string; children: ReactNode }) {
  const queryClient = useQueryClient()
  const buster = cacheBuster(server, userId)
  const store = storeOf(slot)
  const [restored, setRestored] = useState<string | null>(null)
  useEffect(() => {
    let stop: (() => void) | undefined
    let cancelled = false
    // an unreadable cache only means the screens load from the server
    void store
      .restore(queryClient, buster)
      .catch(() => undefined)
      .then(() => {
        if (cancelled) return
        stop = store.keep(queryClient, buster)
        setRestored(buster)
      })
    return () => {
      cancelled = true
      stop?.()
    }
  }, [buster, queryClient, store])
  return restored === buster ? children : null
}
