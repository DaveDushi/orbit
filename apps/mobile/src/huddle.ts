/**
 * The huddle this app is in (audio only on the iPhone in this version). The call engine and the store are shared with
 * the web (`@orbit/api/huddle`, `@orbit/api/huddleStore`); this file gives them `react-native-webrtc` and the audio
 * route.
 *
 * The native code ships with the first build after 2026-12-16: older builds and Expo Go lack it, and there the huddle
 * button does not show. The module loads on the first join, not at the start of the app.
 */
import type { HuddlePlatform } from '@orbit/api/huddle'
import { createHuddleStore, type HuddleSnapshot, type HuddleStore } from '@orbit/api/huddleStore'
import { useSyncExternalStore } from 'react'
import { NativeModules, Platform } from 'react-native'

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

/** The loudspeaker is the default, as in a group call; off is the earpiece. Headphones take the sound in both cases. */
let speaker = true
const speakerListeners = new Set<() => void>()

function route() {
  // After WebRTC started its audio: the call plays on the chosen output and goes on in the background.
  return expoAudio
    ?.setAudioModeAsync({ playsInSilentMode: true, allowsRecording: true, shouldRouteThroughEarpiece: !speaker, shouldPlayInBackground: true, allowsBackgroundRecording: true, interruptionMode: 'doNotMix' })
    .catch(() => {})
}

export function setSpeaker(on: boolean) {
  speaker = on
  for (const listener of speakerListeners) listener()
  void route()
}

export function useSpeaker(): boolean {
  return useSyncExternalStore(
    (listener) => {
      speakerListeners.add(listener)
      return () => speakerListeners.delete(listener)
    },
    () => speaker,
  )
}

let store: HuddleStore | null = null
let client: OrbitClient | null = null
let connected = false
const storeListeners = new Set<() => void>()
const idle: HuddleSnapshot = { active: null, invite: null, expanded: false }

/** The store of the signed-in account; made on first use, so the native module loads only then. */
export function huddles(of: OrbitClient): HuddleStore {
  if (store && client === of) return store
  client = of
  store = createHuddleStore({ platform: platform(), api: (workspaceId) => huddleApi(of, workspaceId) })
  store.subscribe(() => {
    // The audio route follows the call: set when it connects, given back to the voice notes when it ends.
    const now = store?.running()?.state.status === 'connected'
    if (now !== connected) {
      connected = now
      void (now ? route() : playbackMode())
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
  if (store?.running()?.state.huddle?.id !== huddleId) return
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
