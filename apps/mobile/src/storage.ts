import * as SecureStore from 'expo-secure-store'

/**
 * Keychain (iOS) / Keystore (Android). `storage.web.ts` replaces it in the web preview. Items open after the phone's
 * first unlock, also while it is locked: a call answered on the lock screen starts the app, which needs the account.
 */
export const storage = {
  get: (key: string) => SecureStore.getItemAsync(key),
  set: (key: string, value: string) => SecureStore.setItemAsync(key, value, { keychainAccessible: SecureStore.AFTER_FIRST_UNLOCK }),
  remove: (key: string) => SecureStore.deleteItemAsync(key),
}
