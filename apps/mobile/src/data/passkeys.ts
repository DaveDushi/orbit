import Constants from 'expo-constants'
import { Platform } from 'react-native'
import * as Passkeys from 'react-native-passkeys'

import { finishPasskeyLogin, finishPasskeyRegistration, startPasskeyLogin, startPasskeyRegistration } from '@orbit/api/generated/sdk.gen'
import type { PasskeyChallenge, PasskeyRecord } from '@orbit/api/generated/types.gen'

import { type OrbitClient, type SignIn, signedIn } from './orbit'
import { passkeysWorkOn, publicKeyOf } from './passkey-host'

/** The app can use passkeys of this server: iOS with a passkey-capable device, and a host in the app's associated domains. */
export function appPasskeysWork(server: string): boolean {
  if (Platform.OS !== 'ios' || !passkeysWorkOn(server, Constants.expoConfig?.ios?.associatedDomains)) return false
  try {
    return Passkeys.isSupported()
  } catch {
    return false
  }
}

function credential(value: object | null): { [key: string]: unknown } {
  if (!value) throw new Error('No passkey was returned.')
  return value as { [key: string]: unknown }
}

/** Signs in with a passkey of the account: the system passkey sheet, then the server's session token. */
export async function signInWithPasskey(client: OrbitClient): Promise<SignIn> {
  const { data: start } = await startPasskeyLogin({ client, throwOnError: true })
  const assertion = await Passkeys.get(publicKeyOf<Parameters<typeof Passkeys.get>[0]>(start.options))
  const { data } = await finishPasskeyLogin({ client, body: { challenge_token: start.challenge_token, credential: credential(assertion) }, throwOnError: true })
  return signedIn(data)
}

/** Step one of adding a passkey: the server checks the password and sends the creation options. */
export async function startAddingPasskey(client: OrbitClient, password: string): Promise<PasskeyChallenge> {
  return (await startPasskeyRegistration({ client, body: { password }, throwOnError: true })).data
}

/** Step two: the system passkey sheet saves the passkey, then the server stores it under the name. */
export async function finishAddingPasskey(client: OrbitClient, challenge: PasskeyChallenge, name: string): Promise<PasskeyRecord> {
  const created = await Passkeys.create(publicKeyOf<Parameters<typeof Passkeys.create>[0]>(challenge.options))
  const { data } = await finishPasskeyRegistration({ client, body: { challenge_token: challenge.challenge_token, name, credential: credential(created) }, throwOnError: true })
  return data
}

/** A starting name for a passkey made on this device. */
export const defaultPasskeyName = () => (Platform.OS === 'ios' && Platform.isPad ? 'iPad' : 'iPhone')
