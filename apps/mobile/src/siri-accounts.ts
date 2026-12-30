/**
 * The accounts for the iPhone's Siri and notification extensions (`.ai/carplay.md`): a keychain item of the app
 * group that they read. `siri-accounts.web.ts` replaces this in the web preview; builds before the Siri build do
 * nothing here.
 */
import * as SecureStore from 'expo-secure-store'
import { Platform } from 'react-native'

import { orbitCall } from '../modules/orbit-call'
import type { Accounts } from './data/accounts'
import { APP_GROUP, SHARED_ACCOUNTS_KEY, sharedAccounts } from './data/siri'

const shared = { accessGroup: APP_GROUP, keychainAccessible: SecureStore.AFTER_FIRST_UNLOCK }

/**
 * Saves the accounts where the extensions read them (a keychain item of the app group), or removes the item when no
 * account is left. A build whose profile lacks the app group refuses the write: Siri then has no account.
 */
export async function shareAccounts(accounts: Accounts): Promise<void> {
  if (Platform.OS !== 'ios' || orbitCall?.siri !== true) return
  const value = sharedAccounts(accounts)
  if (value) await SecureStore.setItemAsync(SHARED_ACCOUNTS_KEY, JSON.stringify(value), shared)
  else await SecureStore.deleteItemAsync(SHARED_ACCOUNTS_KEY, shared)
}

