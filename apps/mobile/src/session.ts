import { accessChanges, type Accounts, NO_ACCOUNTS, parseAccounts, serializeAccounts, storedSlots, tokenChanges } from './data/accounts'
import { shareAccounts } from './siri-accounts'
import { storage } from './storage'

export type { StoredSession } from './data/accounts'

/** The accounts without their secrets; each token is under `orbit.token.<slot>`, a Cloudflare Access service token
 * (JSON) under `orbit.access.<slot>`. */
const KEY = 'orbit.accounts'
const tokenKey = (slot: string) => `orbit.token.${slot}`
const accessKey = (slot: string) => `orbit.access.${slot}`
// what versions before accounts saved: moved once, then removed
const LEGACY_SESSION_KEY = 'orbit.session'
const LEGACY_WORKSPACE_KEY = 'orbit.workspace'
// set once the account items were saved again with the after-first-unlock rule (`storage.ts`)
const UNLOCK_RULE_KEY = 'orbit.keychain.after-first-unlock'

export async function loadAccounts(): Promise<Accounts> {
  const raw = await storage.get(KEY)
  if (raw) {
    const slots = storedSlots(raw)
    const read = (key: (slot: string) => string) => Promise.all(slots.map(async (slot) => [slot, await storage.get(key(slot)).catch(() => null)] as const)).then(Object.fromEntries)
    const [tokens, access] = await Promise.all([read(tokenKey), read(accessKey)])
    void keepAfterFirstUnlock(slots)
    const accounts = parseAccounts(raw, tokens, null, null, undefined, access)
    // also for accounts saved before the Siri build
    void shareAccounts(accounts).catch(() => undefined)
    return accounts
  }
  const [legacySession, legacyWorkspace] = await Promise.all([storage.get(LEGACY_SESSION_KEY), storage.get(LEGACY_WORKSPACE_KEY)])
  const accounts = parseAccounts(null, {}, legacySession, legacyWorkspace)
  if (accounts.list.length > 0) {
    await saveAccounts(NO_ACCOUNTS, accounts)
    await Promise.all([storage.remove(LEGACY_SESSION_KEY), storage.remove(LEGACY_WORKSPACE_KEY)])
  }
  return accounts
}

/**
 * Builds before 2026-12-17 saved the accounts so that they open only while the phone is unlocked; saved again, they
 * open after the first unlock too (a call answered on the lock screen). Once. Each item is read just before it is
 * saved again, so a change of the accounts made meanwhile is not undone.
 */
async function keepAfterFirstUnlock(slots: readonly string[]) {
  try {
    if ((await storage.get(UNLOCK_RULE_KEY)) === '1') return
    for (const key of [...slots.flatMap((slot) => [tokenKey(slot), accessKey(slot)]), KEY]) {
      const value = await storage.get(key)
      if (value) await storage.set(key, value)
    }
    await storage.set(UNLOCK_RULE_KEY, '1')
  } catch {
    // the next start tries again
  }
}

/** Stores `after` over `before`: a removed account's secrets go first, new ones are stored before the list names them. */
export async function saveAccounts(before: Accounts, after: Accounts) {
  const tokens = tokenChanges(before, after)
  const access = accessChanges(before, after)
  await Promise.all([...tokens.remove.map((slot) => storage.remove(tokenKey(slot))), ...access.remove.map((slot) => storage.remove(accessKey(slot)))])
  await Promise.all([...tokens.set.map(([slot, token]) => storage.set(tokenKey(slot), token)), ...access.set.map(([slot, value]) => storage.set(accessKey(slot), value))])
  await storage.set(KEY, serializeAccounts(after))
  await shareAccounts(after).catch(() => undefined)
}

const SERVER_KEY = 'orbit.server'

/** The server of an account that ended, so the sign-in screen offers it again. */
export const rememberServer = (server: string) => storage.set(SERVER_KEY, server).catch(() => undefined)

/** The server of the last account that ended, or `null`. */
export const loadLastServer = () => storage.get(SERVER_KEY).catch(() => null)
