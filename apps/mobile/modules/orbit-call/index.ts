/**
 * A huddle's ring as a phone call on the iPhone: PushKit VoIP pushes and CallKit (`ios/OrbitCallCenter.swift`,
 * `.ai/huddles.md` "CallKit"). Null in builds before 2026-12-17, in the web preview and on Android: the ring then
 * comes as a normal push only.
 */
import { requireNativeView, requireOptionalNativeModule } from 'expo'
import type { ComponentType } from 'react'
import { Platform, type ViewProps } from 'react-native'

/** The huddle of a call on the system's call screen. */
export interface SystemCall {
  huddle_id: string
  workspace_id: string
  conversation_id: string
  /** The account the ring is for: a phone may hold several. */
  user_id: string
}

export type CallEvent =
  /** Accept on the system's screen (or the app's Join through CallKit): join the huddle. */
  | ({ type: 'answer' } & SystemCall)
  /** Decline on the system's screen: decline the invitation. */
  | ({ type: 'decline' } & SystemCall)
  /** End of an answered call on the system's screen, or the server ended it: leave the huddle. */
  | ({ type: 'end' } & SystemCall)
  | ({ type: 'mute'; muted: boolean } & SystemCall)
  /** CallKit activated or ended the call's audio session: WebRTC must be told. */
  | { type: 'audio'; active: boolean }
  /** PushKit's token, new or changed. */
  | { type: 'token'; token: string }
  /** "Call Rachel on Orbit": Siri opened the app to call the person; the account and workspace when Siri knew them. */
  | { type: 'siri_call'; person_id: string; user_id?: string; workspace_id?: string }

export interface CallState {
  /** CallKit and PushKit run (iOS, outside China). */
  enabled: boolean
  token?: string
  /** The answered call, if any. */
  call?: SystemCall
  audio_active: boolean
  /** The keychain can be read: false between a start on a locked phone and its first unlock. */
  unlocked: boolean
}

interface Subscription {
  remove(): void
}

/** Where a huddle's sound plays (`ios/OrbitAudioRoute.swift`). */
export interface AudioRoute {
  /** The loudspeaker is chosen (else the earpiece, or the connected device). */
  speaker: boolean
  output: 'speaker' | 'phone' | 'bluetooth' | 'headphones' | 'car' | 'other'
  /** The device's name, as "AirPods Pro". */
  name: string
}

interface OrbitCallModule {
  state(): Promise<CallState>
  /** Answers the ring of the huddle through CallKit; false when CallKit shows no such ring. */
  answer(huddleId: string): Promise<boolean>
  /** Ends (declines) the call of the huddle on the system's screen; false when there is none. */
  end(huddleId: string): Promise<boolean>
  setMuted(huddleId: string, muted: boolean): Promise<void>
  /** True in builds that keep the huddle's audio route (2026-12-18 and later). */
  audioRoute?: boolean
  /** A huddle connected (speaker absent: the loudspeaker unless a device is connected), the speaker button, or the end. */
  setAudioRoute(running: boolean, speaker?: boolean): Promise<AudioRoute>
  /** True in builds that play the caller's ringback (2026-12-29 and later). */
  ringback?: boolean
  /** True in builds that play the reconnect beeps (cue `reconnecting`, 2026-12-30 and later). */
  reconnectTone?: boolean
  /** The caller's side of a ring: "ringback" and "reconnecting" loop until `stopTone`, "connected" and "ended" play once; the call's route. */
  playTone(cue: 'ringback' | 'connected' | 'ended' | 'reconnecting', frequencies: number[], onMs: number, offMs: number): Promise<void>
  stopTone(): Promise<void>
  /** True in builds with Siri (the Siri and notification extensions, 2027-01 and later). */
  siri?: boolean
  /** Asks for Siri once; the status after ("authorized", "denied", "restricted", "notDetermined"). */
  requestSiri(): Promise<string>
  /** Siri learns the names of the people and channels the person writes to, the most important first. */
  setVocabulary(people: string[], channels: string[]): Promise<void>
  /** A message the person sent: to these people, or to the channel of this spoken name. */
  donateMessage(conversationId: string, recipients: { id: string; name: string }[], groupName: string | null): Promise<void>
  /** A call the person started. */
  donateCall(personId: string, name: string): Promise<void>
  addListener(event: 'onCall', listener: (event: CallEvent) => void): Subscription
  addListener(event: 'onUnlock', listener: () => void): Subscription
  addListener(event: 'onRoute', listener: (event: AudioRoute & { type: 'route' }) => void): Subscription
}

export const orbitCall: OrbitCallModule | null = Platform.OS === 'ios' ? requireOptionalNativeModule<OrbitCallModule>('OrbitCall') : null

/** The native audio route, in builds that have it. */
export const audioRoute = orbitCall?.audioRoute === true ? orbitCall : null

/** The native ringback of the caller, in builds that have it. */
export const ringbackTone = orbitCall?.ringback === true ? orbitCall : null

/** The system's route picker (iPhone, speaker, AirPods, car …) as a button; null in builds without it. */
export const RoutePicker: ComponentType<ViewProps & { color?: string; activeColor?: string }> | null = audioRoute ? requireNativeView('OrbitCall') : null

/** Resolves once the keychain can be read (at once when it can, or without the native module). */
export async function whenUnlocked(): Promise<void> {
  const native = orbitCall
  if (!native) return
  await new Promise<void>((resolve) => {
    const subscription = native.addListener('onUnlock', () => {
      subscription.remove()
      resolve()
    })
    native.state().then(
      (state) => {
        if (state.unlocked) {
          subscription.remove()
          resolve()
        }
      },
      () => {
        subscription.remove()
        resolve()
      },
    )
  })
}
