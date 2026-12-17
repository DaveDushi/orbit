/**
 * The huddle of one app instance (a browser tab, the iPhone app): one call at a time, kept outside React so it lives
 * while the person moves through the app, and the invitation to a huddle the person may join. Shared by the web and the
 * iPhone app; each gives its WebRTC, its API calls and its remembered devices.
 */
import type { Huddle, HuddleList, HuddleRing } from './generated/types.gen'
import { HuddleCall, type HuddleApi, type HuddleCallState, type HuddlePlatform } from './huddle'

export interface ActiveCall {
  workspaceId: string
  call: HuddleCall
  state: HuddleCallState
}

/** A huddle that a notification's link named: the person may join it. Rings are in the list of huddles (`rings`). */
export interface HuddleInvite {
  workspaceId: string
  conversationId: string
}

export interface HuddleSnapshot {
  active: ActiveCall | null
  invite: HuddleInvite | null
  /** The expanded view shows cameras and screens; the small bar is audio only. */
  expanded: boolean
}

export type HuddleEvent =
  | { type: 'huddle.updated'; huddle: Huddle }
  | { type: 'huddle.ended'; huddle_id: string; conversation_id: string }
  /** The person is asked into a huddle: it rings (`ringing`), or shows a quiet Join card. */
  | { type: 'huddle.ring'; ring: HuddleRing }
  /** The person's ring is over on every device: answered, declined, timeout or ended. */
  | { type: 'huddle.ring_ended'; huddle_id: string; reason: string }
  /** Somebody the person asked in said no. */
  | { type: 'huddle.declined'; huddle_id: string; user_id: string }

const EVENT_TYPES = ['huddle.updated', 'huddle.ended', 'huddle.ring', 'huddle.ring_ended', 'huddle.declined']

export function isHuddleEvent(event: unknown): event is HuddleEvent {
  const type = (event as { type?: unknown } | null)?.type
  return typeof type === 'string' && EVENT_TYPES.includes(type)
}

/** The list of live huddles and of the person's rings after an event of the live socket's `huddle` topic. */
export function withHuddleEvent(list: HuddleList, event: HuddleEvent): HuddleList {
  const without = (huddleId: string) => list.rings.filter((ring) => ring.huddle_id !== huddleId)
  switch (event.type) {
    case 'huddle.updated':
      return { ...list, items: [...list.items.filter((huddle) => huddle.id !== event.huddle.id), event.huddle] }
    case 'huddle.ended':
      return { ...list, items: list.items.filter((huddle) => huddle.id !== event.huddle_id), rings: without(event.huddle_id) }
    case 'huddle.ring':
      return { ...list, rings: [...without(event.ring.huddle_id), event.ring] }
    case 'huddle.ring_ended': {
      // A person from outside the conversation keeps the card after a ring that nobody answered: it is their way in.
      const ring = list.rings.find((item) => item.huddle_id === event.huddle_id)
      if (ring && !ring.member && event.reason === 'timeout') return { ...list, rings: [...without(event.huddle_id), { ...ring, ringing: false }] }
      return { ...list, rings: without(event.huddle_id) }
    }
    default:
      return list
  }
}

/** Whether the ring still rings at `now` (the server's `ringing` and its end time). */
export const ringsNow = (ring: HuddleRing, now = Date.now()): boolean => ring.ringing && Date.parse(ring.ring_until) > now

export interface HuddleStoreOptions {
  platform: HuddlePlatform
  api: (workspaceId: string) => HuddleApi
  /** The devices the person chose before, for a new call. */
  devices?: () => { microphoneId?: string; cameraId?: string }
}

export function createHuddleStore(options: HuddleStoreOptions) {
  let snapshot: HuddleSnapshot = { active: null, invite: null, expanded: false }
  const listeners = new Set<() => void>()
  let stopWatching: (() => void) | undefined
  // the mini window (picture-in-picture) is open: it shows cameras and screens, as the expanded view does
  let mini = false

  const set = (patch: Partial<HuddleSnapshot>) => {
    snapshot = { ...snapshot, ...patch }
    for (const listener of listeners) listener()
  }
  const running = () => (snapshot.active && snapshot.active.state.status !== 'ended' ? snapshot.active : null)

  const dismiss = () => {
    stopWatching?.()
    stopWatching = undefined
    set({ active: null, expanded: false })
  }

  const leave = async () => {
    const active = snapshot.active
    if (!active) return
    await active.call.leave()
    if (snapshot.active?.call === active.call) dismiss()
  }

  return {
    subscribe: (listener: () => void) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    getSnapshot: () => snapshot,
    /** The call that runs now, if any. */
    running,
    /**
     * Joins the conversation's huddle (or starts one). A huddle the app is in is left first. Call it from a tap or a
     * click: the platform asks for the microphone and may play the others' audio.
     */
    async join(workspaceId: string, conversationId: string, userId: string, huddleId?: string): Promise<void> {
      const previous = running()
      if (previous?.workspaceId === workspaceId && previous.state.conversationId === conversationId) return
      if (snapshot.active) await leave()
      const call = new HuddleCall({ api: options.api(workspaceId), platform: options.platform, conversationId, huddleId, userId, video: mini, ...options.devices?.() })
      stopWatching = call.subscribe(() => {
        if (snapshot.active?.call === call) set({ active: { workspaceId, call, state: call.getState() } })
      })
      set({ active: { workspaceId, call, state: call.getState() }, invite: null, expanded: false })
      await call.start()
    },
    leave,
    /** Takes an ended call off the screen. */
    dismiss,
    setExpanded(expanded: boolean) {
      snapshot.active?.call.setVideo(expanded || mini)
      set({ expanded })
    },
    /** The mini window opened or closed: it pulls cameras and screens while it is open. */
    setMini(open: boolean) {
      mini = open
      snapshot.active?.call.setVideo(snapshot.expanded || open)
    },
    invite(invite: HuddleInvite | null) {
      set({ invite })
    },
    /** An event of the `huddle` topic, for the call the app is in and for a waiting invitation. */
    sawEvent(workspaceId: string, event: HuddleEvent) {
      const active = snapshot.active
      if (active?.workspaceId === workspaceId) {
        if (event.type === 'huddle.updated') active.call.update(event.huddle)
        else if (event.type === 'huddle.ended') active.call.ended(event.huddle_id)
      }
      // An invitation to a huddle that is over is void.
      if (event.type === 'huddle.ended' && snapshot.invite?.workspaceId === workspaceId && snapshot.invite.conversationId === event.conversation_id) set({ invite: null })
    },
    /** Whether the app's call is in the huddle of this conversation. */
    isIn(workspaceId: string, conversationId: string): boolean {
      const active = running()
      return active !== null && active.workspaceId === workspaceId && active.state.conversationId === conversationId
    },
  }
}

export type HuddleStore = ReturnType<typeof createHuddleStore>
