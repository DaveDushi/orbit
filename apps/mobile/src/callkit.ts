/**
 * A huddle's ring as a phone call on the iPhone (`.ai/huddles.md`, "CallKit"). The native module reports each VoIP
 * push to CallKit; this file does the rest in the signed-in app: it registers the phone's PushKit token for the
 * account, joins the huddle when the call is accepted on the system's screen (also on the lock screen), declines it,
 * maps the system's mute and end to the huddle, ends the system's call when the app leaves the huddle, and tells
 * WebRTC when CallKit activates the call's audio session. Without the native module (older builds, China, the web
 * preview) it does nothing and the ring stays a normal push.
 */
import { useEffect, useRef } from 'react'
import { NativeModules } from 'react-native'

import { orbitCall, type CallEvent, type SystemCall } from '../modules/orbit-call'
import { pushTarget, PUSH_OFF_KEY } from './data/push'
import { accountKey } from './data/accounts'
import { registerVoip, systemCallStatus, unregisterVoip, voipChange, voipKey } from './data/callkit'
import { openDm } from './data/chat-api'
import { declineHuddle } from './data/huddles'
import { type SiriCall, siriCallOf } from './data/siri'
import type { OrbitClient } from './data/orbit'
import { huddles, useHuddleCall } from './huddle'
import { useOrbit } from './orbit-context'
import { useSession } from './session-context'
import { storage } from './storage'

/** The answered system call and whether the app's call got into its huddle. */
let systemCall: (SystemCall & { started: boolean }) | null = null

/** An answer for another account on this phone: that account's screens join once the switch is done. */
let waiting: SystemCall | null = null

/** A call from Siri for another account on this phone: that account's screens ring once the switch is done. */
let waitingSiri: SiriCall | null = null

/** The token the open account registered, so sign-out can remove it. */
let registered: { client: OrbitClient; token: string } | null = null

/** Registers or removes the phone's PushKit token for the account (`voipChange`). */
export async function syncVoip(client: OrbitClient, slot: string, token?: string): Promise<void> {
  const native = orbitCall
  if (!native) return
  const [state, off, remembered] = await Promise.all([native.state(), storage.get(PUSH_OFF_KEY), storage.get(voipKey(slot)).catch(() => null)])
  const change = voipChange({ enabled: state.enabled, off: off === '1', token: token ?? state.token ?? null, remembered })
  if (change.unregister) {
    await unregisterVoip(client, change.unregister).catch(() => undefined)
    await storage.remove(voipKey(slot)).catch(() => undefined)
    registered = null
  }
  if (change.register) {
    await registerVoip(client, change.register)
    await storage.set(voipKey(slot), change.register)
    registered = { client, token: change.register }
  }
}

/** Stops the calls to this phone; called before sign-out, while the session still works. */
export async function unregisterCalls(client: OrbitClient, slot: string) {
  const token = registered?.client === client ? registered.token : await storage.get(voipKey(slot)).catch(() => null)
  registered = null
  await storage.remove(voipKey(slot)).catch(() => undefined)
  if (token) await unregisterVoip(client, token).catch(() => undefined)
}

/** The app's Join on a ring that the system's screen shows too: answered there, so the call is the system's. */
export async function answerThroughCallKit(huddleId: string): Promise<boolean> {
  return (await orbitCall?.answer(huddleId).catch(() => false)) ?? false
}

/** The app's Decline on such a ring: the system's call ends, and its `decline` event declines on the server. */
export async function declineThroughCallKit(huddleId: string): Promise<boolean> {
  return (await orbitCall?.end(huddleId).catch(() => false)) ?? false
}

/** Tells WebRTC that CallKit activated (or ended) the call's audio session. */
function audioSession(active: boolean) {
  if (!(NativeModules as { WebRTCModule?: unknown }).WebRTCModule) return
  const { RTCAudioSession } = require('react-native-webrtc') as typeof import('react-native-webrtc')
  if (active) RTCAudioSession.audioSessionDidActivate()
  else RTCAudioSession.audioSessionDidDeactivate()
}

/** The calls of the system's screen in the signed-in app. */
export function useCallKit() {
  const { client, user, workspaceId } = useOrbit()
  const { state, accounts, switchAccount } = useSession()
  const slot = state.status === 'signed_in' ? state.session.slot : null
  // the saved accounts now, for an answer that is for another one
  const saved = useRef({ accounts, switchAccount })
  saved.current = { accounts, switchAccount }

  useEffect(() => {
    if (slot) syncVoip(client, slot).catch(() => undefined)
  }, [client, slot])

  useEffect(() => {
    const native = orbitCall
    if (!native || !slot) return
    const join = (call: SystemCall) => {
      systemCall = { ...call, started: false }
      huddles(client)
        .join(call.workspace_id, call.conversation_id, user.id, call.huddle_id)
        .catch(() => undefined)
        .finally(() => {
          // the join failed (the huddle ended, no access): the system's call ends
          const running = huddles(client).running()
          if (systemCall?.huddle_id === call.huddle_id && !running) {
            systemCall = null
            void native.end(call.huddle_id)
          }
        })
    }
    // "Call Rachel on Orbit": the huddle of the DM with the person, which rings them, as the DM's huddle button does
    const ring = (call: SiriCall) => {
      openDm(client, call.workspace_id, [call.person_id])
        .then(({ result }) => huddles(client).join(call.workspace_id, result.id, user.id))
        .catch(() => undefined)
    }
    const handle = (event: CallEvent) => {
      switch (event.type) {
        case 'siri_call': {
          const call = siriCallOf({ user_id: user.id, workspace_id: workspaceId, ...event })
          if (!call) return
          const { accounts, switchAccount } = saved.current
          const target = pushTarget(call.user_id, user.id, accounts, false)
          if (target.kind === 'drop') return
          if (target.kind === 'switch') {
            waitingSiri = call
            void switchAccount(accountKey(accounts[target.index]))
            return
          }
          ring(call)
          return
        }
        case 'token':
          syncVoip(client, slot, event.token).catch(() => undefined)
          return
        case 'audio':
          audioSession(event.active)
          return
        case 'answer': {
          const { accounts, switchAccount } = saved.current
          const target = pushTarget(event.user_id, user.id, accounts, false)
          if (target.kind === 'drop') {
            void native.end(event.huddle_id)
            return
          }
          if (target.kind === 'switch') {
            waiting = event
            void switchAccount(accountKey(accounts[target.index]))
            return
          }
          join(event)
          return
        }
        case 'decline':
          // a ring for another account times out on its server
          // this phone's token: the end of the call goes to the person's other phones only
          if (event.user_id === user.id) {
            void native
              .state()
              .then((now) => declineHuddle(client, event.workspace_id, event.huddle_id, now.token))
              .catch(() => undefined)
          }
          return
        case 'end':
          if (systemCall?.huddle_id === event.huddle_id) systemCall = null
          if (huddles(client).isIn(event.workspace_id, event.conversation_id)) void huddles(client).leave()
          return
        case 'mute': {
          const running = huddles(client).running()
          if (running && running.workspaceId === event.workspace_id && running.state.conversationId === event.conversation_id && running.state.muted !== event.muted) void running.call.setMuted(event.muted)
          return
        }
      }
    }
    const subscription = native.addListener('onCall', handle)
    // an answer that waited for this account's screens
    if (waiting?.user_id === user.id) {
      const call = waiting
      waiting = null
      join(call)
    }
    if (waitingSiri?.user_id === user.id) {
      const call = waitingSiri
      waitingSiri = null
      ring(call)
    }
    // the audio session that CallKit activated before the app listened (a call answered on the lock screen)
    native.state().then((now) => now.audio_active && audioSession(true), () => undefined)
    return () => subscription.remove()
  }, [client, slot, user.id, workspaceId])

  // The app's call ends or moves (Leave, the huddle ended, another huddle): the system's call ends. The app's mute
  // shows on the system's screen.
  const { active } = useHuddleCall()
  const running = active && active.state.status !== 'ended' ? { workspaceId: active.workspaceId, conversationId: active.state.conversationId } : null
  const muted = active?.state.muted ?? false
  useEffect(() => {
    const call = systemCall
    if (!call || !orbitCall) return
    const status = systemCallStatus({ workspaceId: call.workspace_id, conversationId: call.conversation_id, started: call.started }, running)
    if (status === 'in') {
      call.started = true
      void orbitCall.setMuted(call.huddle_id, muted)
    } else if (status === 'over') {
      systemCall = null
      void orbitCall.end(call.huddle_id)
    }
  }, [running?.workspaceId, running?.conversationId, muted])
}
