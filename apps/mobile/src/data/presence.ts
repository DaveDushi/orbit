/**
 * Who shows as online, from the live socket: its first frame lists everybody who does not show as offline (agents that
 * can answer too), and `presence` frames change one member. The web's `features/realtime/presence.ts` without custom
 * statuses: the app shows only the dot.
 */
import { useSyncExternalStore } from 'react'

import type { Presence } from '../ui/Avatar'

export type PresenceMap = ReadonlyMap<string, Presence>

const SHOWN = new Set<Presence>(['online', 'idle', 'dnd'])

const entryOf = (value: unknown): [string, Presence] | null => {
  const { user_id: userId, status } = (value ?? {}) as { user_id?: unknown; status?: unknown }
  return typeof userId === 'string' && SHOWN.has(status as Presence) ? [userId, status as Presence] : null
}

/** The hello frame's `presence` list. */
export function presenceFromHello(list: unknown): PresenceMap {
  return new Map(Array.isArray(list) ? list.map(entryOf).filter((entry) => entry !== null) : [])
}

/** A `presence` event (`{type: "presence", user_id, status}`); `offline` and unknown statuses remove the member. */
export function withPresenceEvent(map: PresenceMap, event: unknown): PresenceMap {
  const { type, user_id: userId } = (event ?? {}) as { type?: unknown; user_id?: unknown }
  if (type !== 'presence' || typeof userId !== 'string') return map
  const entry = entryOf(event)
  const next = new Map(map)
  if (entry) next.set(userId, entry[1])
  else next.delete(userId)
  return next
}

const listeners = new Set<() => void>()
let presence: PresenceMap = new Map()

export function setPresenceMap(next: PresenceMap) {
  presence = next
  for (const listener of listeners) listener()
}

export const currentPresence = () => presence

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/** Everybody who does not show as offline. */
export function usePresenceMap(): PresenceMap {
  return useSyncExternalStore(subscribe, currentPresence)
}

/** One member's dot: `offline` when the live socket does not list them. */
export function usePresenceOf(userId: string): Presence {
  return usePresenceMap().get(userId) ?? 'offline'
}
