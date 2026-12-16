/**
 * The huddle of one app instance (a browser tab, the iPhone app): one call at a time, kept outside React so it lives
 * while the person moves through the app, and the invitation to a huddle the person may join. Shared by the web and the
 * iPhone app; each gives its WebRTC, its API calls and its remembered devices.
 */
import type { Huddle, HuddleList } from './generated/types.gen'
import { HuddleCall, type HuddleApi, type HuddleCallState, type HuddlePlatform } from './huddle'

export interface ActiveCall {
  workspaceId: string
  call: HuddleCall
  state: HuddleCallState
}

/** A huddle the person may join: a DM's huddle that just started, or the one a notification named. */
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

export type HuddleEvent = { type: 'huddle.updated'; huddle: Huddle } | { type: 'huddle.ended'; huddle_id: string; conversation_id: string }

export function isHuddleEvent(event: unknown): event is HuddleEvent {
  const type = (event as { type?: unknown } | null)?.type
  return type === 'huddle.updated' || type === 'huddle.ended'
}

/** The list of live huddles after an event of the live socket's `huddle` topic. */
export function withHuddleEvent(list: HuddleList, event: HuddleEvent): HuddleList {
  const huddleId = event.type === 'huddle.updated' ? event.huddle.id : event.huddle_id
  const others = list.items.filter((huddle) => huddle.id !== huddleId)
  return { ...list, items: event.type === 'huddle.updated' ? [...others, event.huddle] : others }
}

/**
 * Whether a new huddle asks the person in: somebody else started it, in a DM of the person, and it is new to this app.
 * A channel's huddle only marks the channel.
 */
export function invitesTo(known: readonly Huddle[], event: HuddleEvent, userId: string, conversation: { kind: string; memberIds: readonly string[] } | undefined): boolean {
  if (event.type !== 'huddle.updated' || known.some((huddle) => huddle.id === event.huddle.id)) return false
  const { huddle } = event
  if (huddle.started_by === userId || huddle.participants.some((participant) => participant.user_id === userId)) return false
  return conversation?.kind === 'dm' && conversation.memberIds.includes(userId)
}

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
    async join(workspaceId: string, conversationId: string, userId: string): Promise<void> {
      const previous = running()
      if (previous?.workspaceId === workspaceId && previous.state.conversationId === conversationId) return
      if (snapshot.active) await leave()
      const call = new HuddleCall({ api: options.api(workspaceId), platform: options.platform, conversationId, userId, ...options.devices?.() })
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
      snapshot.active?.call.setVideo(expanded)
      set({ expanded })
    },
    invite(invite: HuddleInvite | null) {
      set({ invite })
    },
    /** An event of the `huddle` topic, for the call the app is in and for a waiting invitation. */
    sawEvent(workspaceId: string, event: HuddleEvent) {
      const active = snapshot.active
      if (active?.workspaceId === workspaceId) {
        if (event.type === 'huddle.updated') active.call.update(event.huddle)
        else active.call.ended(event.huddle_id)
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
