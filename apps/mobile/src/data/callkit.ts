/**
 * A huddle's ring as a phone call (CallKit, `modules/orbit-call`): the registration of the phone's PushKit token and
 * the decisions of `callkit.ts`. No React, so a Bun test checks them.
 */
import { registerPushVoipDevice, unregisterPushVoipDevice } from '@orbit/api/generated/sdk.gen'

import type { OrbitClient } from './orbit'

/** Registers the phone's PushKit token for the signed-in session: a ring then comes as a phone call. */
export async function registerVoip(client: OrbitClient, token: string): Promise<void> {
  await registerPushVoipDevice({ client, body: { token }, throwOnError: true })
}

/** Stops the calls to this phone for the account (the token goes in the body, so no access log keeps it). */
export async function unregisterVoip(client: OrbitClient, token: string): Promise<void> {
  await unregisterPushVoipDevice({ client, body: { token }, throwOnError: true })
}

/** Where an account keeps the token it registered: CallKit may be off on the next start (China, turned off). */
export const voipKey = (slot: string) => `orbit.voip.${slot}`

/**
 * What the account's registration must do: the token to register (CallKit on, notifications not turned off here) and
 * the one registered before that must go (a new token, or CallKit off: else the server would send VoIP pushes that
 * nothing reports, and iOS ends the app).
 */
export function voipChange({ enabled, off, token, remembered }: { enabled: boolean; off: boolean; token: string | null; remembered: string | null }): { register: string | null; unregister: string | null } {
  const register = enabled && !off ? token : null
  return { register, unregister: remembered && remembered !== register ? remembered : null }
}

/** The huddle of a call that CallKit shows as answered, and the app's call. */
export interface CallPlace {
  workspaceId: string
  conversationId: string
}

/**
 * The answered system call against the app's running call: `wait` until the app's call is in its huddle, `in` while
 * it is, `over` once the app left it (or never got in): the system's call must end then.
 */
export function systemCallStatus(call: CallPlace & { started: boolean }, running: CallPlace | null): 'wait' | 'in' | 'over' {
  const here = running !== null && running.workspaceId === call.workspaceId && running.conversationId === call.conversationId
  if (here) return 'in'
  return call.started ? 'over' : 'wait'
}
