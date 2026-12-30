/**
 * The reconnect cue of a huddle (`.ai/huddles.md`, "Reconnect cue"), shared by the web app (also in the desktop web
 * views) and the iPhone app: when the person's own connection is lost (ICE restart, a new join) or the sound of
 * another person stops (they reconnect), the person hears soft short low beeps and sees "Reconnecting…" or "Rachel is
 * reconnecting…", as WhatsApp does: they know that nobody hears them. Not in the first second (a short blip). At the
 * recovery the beeps stop at once and the "connected" chirp of the ring plays; when the call gives up, three short
 * beeps and "Call dropped". The sound plays on this device only, never into the call.
 */
import type { HuddleCallState } from './huddle'
import type { RingbackPattern, RingbackPlayer } from './huddleRing'

/** `self`: the person's own connection is lost; `peer`: the others in `userIds` are reconnecting. */
export interface ReconnectView {
  who: 'self' | 'peer'
  userIds: readonly string[]
}

/** A short low beep every 1.5 s, quiet (the player plays it softer than the ringback). */
export const RECONNECT_TONE: RingbackPattern = { frequencies: [400], onMs: 160, offMs: 1340 }

/** A loss shorter than this is a blip: no cue. */
export const RECONNECT_DEBOUNCE_MS = 1_000

/** What the call says now, before the debounce: `null` while it runs normally (or joins, or ended). */
export function reconnectOf(state: Pick<HuddleCallState, 'status' | 'peersReconnecting'>): ReconnectView | null {
  if (state.status === 'reconnecting') return { who: 'self', userIds: [] }
  if (state.status === 'connected' && state.peersReconnecting.length > 0) return { who: 'peer', userIds: state.peersReconnecting }
  return null
}

/** "Reconnecting…", "Rachel is reconnecting…", "Rachel and Tom are reconnecting…". */
export function reconnectText(view: ReconnectView, name: (userId: string) => string): string {
  if (view.who === 'self' || view.userIds.length === 0) return 'Reconnecting…'
  const names = view.userIds.map(name)
  if (names.length === 1) return `${names[0]} is reconnecting…`
  return `${names.length === 2 ? names.join(' and ') : `${names[0]} and ${names.length - 1} others`} are reconnecting…`
}

const same = (a: ReconnectView | null, b: ReconnectView | null) => a?.who === b?.who && (a?.userIds ?? []).join() === (b?.userIds ?? []).join()

/**
 * Follows one call: `update` at each change of its state. After the debounce it shows the view and loops the tone;
 * at the recovery it stops the tone and chirps; when the call drops it plays the end beeps. `quiet`: the call rings
 * out (the ringback plays), so no cue. `stop` silences it.
 */
export function watchReconnect(options: {
  player: RingbackPlayer | undefined
  onChange: (view: ReconnectView | null) => void
  debounceMs?: number
}): { update: (state: Pick<HuddleCallState, 'status' | 'peersReconnecting' | 'end'>, quiet?: boolean) => void; stop: () => void } {
  let shown: ReconnectView | null = null
  let pending: ReconnectView | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  let stopped = false
  const show = (view: ReconnectView | null) => {
    if (same(view, shown)) return
    shown = view
    options.onChange(view)
  }
  const cancel = () => {
    clearTimeout(timer)
    timer = undefined
    pending = null
  }
  return {
    update(state, quiet = false) {
      if (stopped) return
      if (state.status === 'ended') {
        cancel()
        // The call gave up: the person hears it. Left, replaced or removed: silence.
        if (state.end === 'failed' && shown) options.player?.play('ended', RECONNECT_TONE)
        else if (shown) options.player?.stop()
        show(null)
        stopped = true
        return
      }
      const next = quiet ? null : reconnectOf(state)
      if (!next) {
        cancel()
        if (shown) {
          if (quiet) options.player?.stop()
          else options.player?.play('connected', RECONNECT_TONE)
        }
        show(null)
        return
      }
      if (shown) {
        // Still lost: the tone goes on; who is lost can change (the person's own link, another person).
        show(next)
        return
      }
      pending = next
      if (timer) return
      timer = setTimeout(() => {
        timer = undefined
        const view = pending
        pending = null
        if (stopped || !view) return
        options.player?.play('reconnecting', RECONNECT_TONE)
        show(view)
      }, options.debounceMs ?? RECONNECT_DEBOUNCE_MS)
    },
    stop() {
      if (stopped) return
      stopped = true
      cancel()
      if (shown) options.player?.stop()
      show(null)
    },
  }
}
