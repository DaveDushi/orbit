/**
 * Who the other members see as online, from the live socket, as the web keeps it (`features/realtime/presence.ts`):
 * the `hello` frame lists everybody who does not show as offline, and each `presence` signal changes one member.
 * Nobody is in the map before the first `hello`, so everybody shows as offline.
 */
import { useSyncExternalStore } from 'react'

import { onAccountChange } from './account-reset'

export type ShownPresence = 'online' | 'idle' | 'dnd' | 'offline'

export interface PresenceEntry {
  status: Exclude<ShownPresence, 'offline'>
  emoji: string | null
  text: string | null
  /** RFC 3339. Ends the custom status only; the presence stays. */
  expiresAt: string | null
}

export type PresenceMap = ReadonlyMap<string, PresenceEntry>

interface WirePresence {
  type?: unknown
  user_id?: unknown
  status?: unknown
  emoji?: unknown
  text?: unknown
  expires_at?: unknown
}

const SHOWN = new Set(['online', 'idle', 'dnd'])
const text = (value: unknown) => (typeof value === 'string' && value !== '' ? value : null)
const isWire = (value: unknown): value is WirePresence => typeof value === 'object' && value !== null

/** `null` is offline (or garbage). */
function toEntry(wire: WirePresence): PresenceEntry | null {
  if (typeof wire.status !== 'string' || !SHOWN.has(wire.status)) return null
  return { status: wire.status as PresenceEntry['status'], emoji: text(wire.emoji), text: text(wire.text), expiresAt: text(wire.expires_at) }
}

/** The `presence` list of a `hello` frame as a map; entries it cannot read are left out. */
export function presenceFromHello(list: unknown): PresenceMap {
  const map = new Map<string, PresenceEntry>()
  if (!Array.isArray(list)) return map
  for (const wire of list) {
    const entry = isWire(wire) && typeof wire.user_id === 'string' ? toEntry(wire) : null
    if (entry) map.set(wire.user_id as string, entry)
  }
  return map
}

/** The map after a `presence` signal (`{ type: 'presence', user_id, status, … }`); the same map when nothing changed. */
export function withPresenceSignal(map: PresenceMap, event: unknown): PresenceMap {
  if (!isWire(event) || event.type !== 'presence' || typeof event.user_id !== 'string') return map
  const entry = toEntry(event)
  if (!entry && !map.has(event.user_id)) return map
  const next = new Map(map)
  if (entry) next.set(event.user_id, entry)
  else next.delete(event.user_id)
  return next
}

/** What a member shows as, and their custom status while it has not ended. */
export function presenceOf(map: PresenceMap, userId: string | null | undefined, now = Date.now()): { status: ShownPresence; emoji: string | null; text: string | null } {
  const entry = userId ? map.get(userId) : undefined
  if (!entry) return { status: 'offline', emoji: null, text: null }
  const ended = entry.expiresAt !== null && !(Date.parse(entry.expiresAt) > now)
  return { status: entry.status, emoji: ended ? null : entry.emoji, text: ended ? null : entry.text }
}

// ---- the app's one map, fed by `useLiveUpdates`

const listeners = new Set<() => void>()
let presence: PresenceMap = new Map()

/** Publishes a new map; the same map changes nothing. */
export function setPresenceMap(next: PresenceMap) {
  if (next === presence) return
  presence = next
  for (const listener of listeners) listener()
}

/** The socket closed for good (sign-out, another workspace): nobody is known to be online. */
export const resetPresence = () => {
  if (presence.size > 0) setPresenceMap(new Map())
}

onAccountChange(resetPresence)

export const currentPresence = () => presence

const subscribe = (listener: () => void) => {
  listeners.add(listener)
  return () => void listeners.delete(listener)
}

export function usePresence(): PresenceMap {
  return useSyncExternalStore(subscribe, currentPresence, currentPresence)
}
