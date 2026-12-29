import { useSyncExternalStore } from 'react'
import { type HuddlePlatform, SCREEN } from '@orbit/api/huddle'
import { createHuddleStore, type HuddleSnapshot } from '@orbit/api/huddleStore'
import { CONTRACT_ID } from '@/api/client'
import { desktopAppState, inDesktopApp } from '@/lib/desktopApp'
import { huddleApi } from './api'
import { createRingbackPlayer } from './ringtone'

export type { ActiveCall, HuddleInvite } from '@orbit/api/huddleStore'

/**
 * The huddle this browser tab is in. The store and the call engine are shared with the iPhone app
 * (`@orbit/api/huddleStore`, `@orbit/api/huddle`); this file gives them the browser's WebRTC and remembers the chosen
 * devices.
 */

/** The chosen devices, kept for the next huddle on this browser. */
export type DeviceKind = 'microphone' | 'camera' | 'speaker'
const deviceKey = (kind: DeviceKind) => `orbit:huddle:${kind}`

export function chosenDevice(kind: DeviceKind): string | undefined {
  try {
    return localStorage.getItem(deviceKey(kind)) ?? undefined
  } catch {
    return undefined
  }
}

/** Whether this browser can take part in a huddle at all. */
export const huddlesSupported = () => typeof RTCPeerConnection === 'function' && typeof navigator.mediaDevices?.getUserMedia === 'function'

const missingDevice = (error: unknown) => ['OverconstrainedError', 'NotFoundError'].includes((error as { name?: string } | null)?.name ?? '')

/** The constraints without the chosen device; `undefined` when they name none. */
function withoutDevice(constraints: boolean | MediaTrackConstraints | undefined): MediaTrackConstraints | undefined {
  if (typeof constraints !== 'object' || !('deviceId' in constraints)) return undefined
  const { deviceId: _chosen, ...rest } = constraints
  return rest
}

/** The Orbit desktop app on a Mac: WKWebView, where macOS decides what a page may capture. */
const macDesktopApp = () => inDesktopApp && desktopAppState()?.os === 'macos'

/**
 * Why the camera cannot be used here, or `null`. macOS stops an app that opens the camera without a usage text, and
 * the desktop app has that text from 0.1.25.
 */
export function cameraBlocked(): string | null {
  if (!macDesktopApp()) return null
  const [major = 0, minor = 0, patch = 0] = (desktopAppState()?.app ?? '').split('.').map((part) => Number.parseInt(part, 10) || 0)
  return major > 0 || minor > 1 || (minor === 1 && patch >= 25) ? null : 'Update the Orbit desktop app to use the camera in a huddle.'
}

// No width or height: the screen is captured at its own size, so text stays sharp.
const shareScreen = () => navigator.mediaDevices.getDisplayMedia({ video: { frameRate: { ideal: SCREEN.frameRate, max: SCREEN.frameRate } }, audio: false })

const platform: HuddlePlatform = {
  createPeerConnection: (config) => new RTCPeerConnection(config),
  getUserMedia: async (constraints) => {
    try {
      return await navigator.mediaDevices.getUserMedia(constraints)
    } catch (error) {
      // A remembered device that is not there any more: use the default one.
      const audio = withoutDevice(constraints.audio)
      const video = withoutDevice(constraints.video)
      if (!missingDevice(error) || (!audio && !video)) throw error
      return navigator.mediaDevices.getUserMedia({ ...constraints, ...(audio ? { audio } : {}), ...(video ? { video } : {}) })
    }
  },
  // Not in the Mac desktop app: WKWebView refuses a screen capture there, so the engine says "use a browser".
  get getDisplayMedia() {
    return typeof navigator.mediaDevices?.getDisplayMedia === 'function' && !macDesktopApp() ? shareScreen : undefined
  },
}

export const huddles = createHuddleStore({
  platform,
  api: huddleApi,
  devices: () => ({ microphoneId: chosenDevice('microphone'), cameraId: chosenDevice('camera') }),
  ringback: typeof window === 'undefined' ? undefined : createRingbackPlayer(),
  locale: () => (typeof navigator === 'undefined' ? undefined : navigator.language),
})

export function useHuddleCall(): HuddleSnapshot {
  return useSyncExternalStore(huddles.subscribe, huddles.getSnapshot)
}

const speakerListeners = new Set<() => void>()
/** The speaker the remote audio plays on; `undefined` is the system's default. */
export function useSpeaker(): string | undefined {
  return useSyncExternalStore(
    (listener) => {
      speakerListeners.add(listener)
      return () => speakerListeners.delete(listener)
    },
    () => chosenDevice('speaker'),
  )
}

/** Uses another microphone, camera or speaker now, and for the next huddles. `undefined`: the system's default. */
export function chooseDevice(kind: DeviceKind, deviceId: string | undefined) {
  try {
    if (deviceId) localStorage.setItem(deviceKey(kind), deviceId)
    else localStorage.removeItem(deviceKey(kind))
  } catch {
    // storage is off: the choice holds for this huddle
  }
  const call = huddles.running()?.call
  if (kind === 'microphone') void call?.setMicrophone(deviceId)
  else if (kind === 'camera') void call?.setCameraDevice(deviceId)
  else for (const listener of speakerListeners) listener()
}

// A closed tab or a reload: tell the server now, so the others do not see a ghost for 45 seconds.
if (typeof window !== 'undefined') {
  window.addEventListener('pagehide', () => {
    const active = huddles.running()
    const { huddle, participantId } = active?.state ?? {}
    if (!active || !huddle || !participantId) return
    void fetch(`/api/v1/workspaces/${active.workspaceId}/chat/huddles/${huddle.id}/leave`, {
      method: 'POST',
      keepalive: true,
      credentials: 'include',
      headers: { 'Content-Type': 'application/json', 'X-Orbit-Contract': CONTRACT_ID },
      body: JSON.stringify({ participant_id: participantId }),
    }).catch(() => {})
  })
}
