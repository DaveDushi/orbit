/**
 * The huddle this app is in (audio only on the iPhone in this version). The call engine and the store are shared with
 * the web (`@orbit/api/huddle`, `@orbit/api/huddleStore`); this file gives them `react-native-webrtc` and the audio
 * route.
 *
 * The native code ships with the first build after 2026-12-16: older builds and Expo Go lack it, and there the huddle
 * button does not show. The module loads on the first join, not at the start of the app.
 */
import type { HuddlePlatform } from '@orbit/api/huddle'
import type { RingbackPlayer } from '@orbit/api/huddleRing'
import { createHuddleStore, type HuddleSnapshot, type HuddleStore } from '@orbit/api/huddleStore'
import { EMPTY_VOICE } from '@orbit/api/huddleVoice'
import { useSyncExternalStore } from 'react'
import { NativeModules, Platform } from 'react-native'

import { type AudioRoute, audioRoute, ringbackTone } from '../modules/orbit-call'
import { onAccountChange } from './data/account-reset'
import { huddleApi } from './data/huddles'
import type { OrbitClient } from './data/orbit'
import { expoAudio, playbackMode } from './hooks/voice-note'

type WebRTC = typeof import('react-native-webrtc')

/** Whether this build can take part in a huddle. The web preview uses the browser's WebRTC. */
export const huddlesSupported = (): boolean =>
  Platform.OS === 'web' ? typeof RTCPeerConnection === 'function' : (NativeModules as { WebRTCModule?: unknown }).WebRTCModule != null

function platform(): HuddlePlatform {
  if (Platform.OS === 'web') {
    return {
      createPeerConnection: (config) => new RTCPeerConnection(config),
      getUserMedia: (constraints) => navigator.mediaDevices.getUserMedia(constraints),
    }
  }
  const webrtc = require('react-native-webrtc') as WebRTC
  return {
    // The library's classes follow the browser's API; their TypeScript types are its own.
    createPeerConnection: (config) => new webrtc.RTCPeerConnection(config) as unknown as RTCPeerConnection,
    getUserMedia: (constraints) => webrtc.mediaDevices.getUserMedia(constraints as never) as unknown as Promise<MediaStream>,
  }
}

/**
 * Where the call's sound plays (`.ai/huddles.md`, "Audio route"): the loudspeaker by default, as in a group call,
 * unless headphones, a Bluetooth device or a car are connected; the speaker button switches to the earpiece. Builds
 * from 2026-12-18 keep it natively (`OrbitAudioRoute`: WebRTC and CallKit set the audio session again during a call,
 * and the system call screen's speaker button changes it too); older builds only set the audio mode once.
 */
let route: AudioRoute = { speaker: true, output: 'speaker', name: '' }
const routeListeners = new Set<() => void>()

function routed(next: AudioRoute) {
  if (next.speaker === route.speaker && next.output === route.output && next.name === route.name) return
  route = { speaker: next.speaker, output: next.output, name: next.name }
  for (const listener of routeListeners) listener()
}

audioRoute?.addListener('onRoute', routed)

/** The call's audio mode: it records and plays in the background, on the chosen output (older builds). */
function audioMode() {
  return expoAudio
    ?.setAudioModeAsync({ playsInSilentMode: true, allowsRecording: true, shouldRouteThroughEarpiece: !route.speaker, shouldPlayInBackground: true, allowsBackgroundRecording: true, interruptionMode: 'doNotMix' })
    .catch(() => {})
}

/** The call connected (`running`) or ended. */
async function callAudio(running: boolean) {
  if (!running) {
    await audioRoute?.setAudioRoute(false).catch(() => undefined)
    await playbackMode()
    return
  }
  if (!audioRoute) routed({ speaker: true, output: 'speaker', name: '' })
  await audioMode()
  const now = await audioRoute?.setAudioRoute(true).catch(() => null)
  if (now) routed(now)
}

export function setSpeaker(on: boolean) {
  if (!audioRoute) {
    routed({ speaker: on, output: on ? 'speaker' : 'phone', name: '' })
    void audioMode()
    return
  }
  void audioRoute.setAudioRoute(true, on).then(routed, () => undefined)
}

/** The output of the call now, for the speaker button. */
export function useAudioRoute(): AudioRoute {
  return useSyncExternalStore(
    (listener) => {
      routeListeners.add(listener)
      return () => routeListeners.delete(listener)
    },
    () => route,
  )
}

/**
 * The caller's ringback (`@orbit/api/huddleRing`): native, so it plays through the call's audio session and route
 * (earpiece or loudspeaker as the speaker button says, also with the ringer switch on silent, as a phone call's tone).
 * Builds before 2026-12-29 show "Calling…" without a sound. The same player plays the reconnect cue
 * (`@orbit/api/huddleReconnect`); builds before 2026-12-30 do not know its beeps and show "Reconnecting…" only (they
 * still chirp at the recovery and beep when the call drops).
 */
function nativeRingback(): RingbackPlayer | undefined {
  const tone = ringbackTone
  if (!tone) return undefined
  return {
    play: (cue, pattern) => {
      if (cue === 'reconnecting' && tone.reconnectTone !== true) return
      void tone.playTone(cue, [...pattern.frequencies], pattern.onMs, pattern.offMs).catch(() => {})
    },
    stop: () => void tone.stopTone().catch(() => {}),
  }
}

/** The device's language tag (`en-US`), for the ringback the person knows. */
const locale = (): string | undefined => {
  try {
    return Intl.DateTimeFormat().resolvedOptions().locale
  } catch {
    return undefined
  }
}

let store: HuddleStore | null = null
let client: OrbitClient | null = null
let connected = false
const storeListeners = new Set<() => void>()
const idle: HuddleSnapshot = { active: null, invite: null, expanded: false, outgoing: null, reconnect: null, voice: EMPTY_VOICE }

/** The store of the signed-in account; made on first use, so the native module loads only then. */
export function huddles(of: OrbitClient): HuddleStore {
  if (store && client === of) return store
  client = of
  store = createHuddleStore({ platform: platform(), api: (workspaceId) => huddleApi(of, workspaceId), ringback: nativeRingback(), locale })
  store.subscribe(() => {
    // The audio route follows the call: set when it connects, kept while it reconnects, given back to the voice notes
    // when it ends.
    const status = store?.running()?.state.status
    const now = status === 'connected' || (connected && status === 'reconnecting')
    if (now !== connected) {
      connected = now
      void callAudio(now)
    }
    for (const listener of storeListeners) listener()
  })
  for (const listener of storeListeners) listener()
  return store
}

/** The app's call and invitation; nothing until the first join or invitation made the store. */
export function useHuddleCall(): HuddleSnapshot {
  return useSyncExternalStore(
    (listener) => {
      storeListeners.add(listener)
      return () => storeListeners.delete(listener)
    },
    () => store?.getSnapshot() ?? idle,
  )
}

/** Somebody the person asked into their huddle declined: a short line in the bar, gone after 6 seconds. */
let declined: string | null = null
const declinedListeners = new Set<() => void>()
let declinedTimer: ReturnType<typeof setTimeout> | undefined

export function noteDeclined(huddleId: string, name: string) {
  // A call that waits for its answer says "Rachel declined" itself (`outgoing`).
  if (store?.running()?.state.huddle?.id !== huddleId || store.getSnapshot().outgoing) return
  declined = `${name} declined the huddle`
  for (const listener of declinedListeners) listener()
  clearTimeout(declinedTimer)
  declinedTimer = setTimeout(() => {
    declined = null
    for (const listener of declinedListeners) listener()
  }, 6000)
}

export function useDeclinedNote(): string | null {
  return useSyncExternalStore(
    (listener) => {
      declinedListeners.add(listener)
      return () => declinedListeners.delete(listener)
    },
    () => declined,
  )
}

/** The store, when one exists: for events of the live socket, which must not make one. */
export const currentHuddles = (): HuddleStore | null => store

// Another account opens: the call of the one before ends, and its store goes.
onAccountChange(() => {
  void store?.leave()
  store = null
  client = null
  declined = null
  for (const listener of storeListeners) listener()
})
