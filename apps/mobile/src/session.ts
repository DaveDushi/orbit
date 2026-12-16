import { type Accounts, NO_ACCOUNTS, parseAccounts, serializeAccounts, storedSlots, tokenChanges } from './data/accounts'
import { storage } from './storage'

export type { StoredSession } from './data/accounts'

/** The accounts without their tokens; each token is under `orbit.token.<slot>`. */
const KEY = 'orbit.accounts'
const tokenKey = (slot: string) => `orbit.token.${slot}`
// what versions before accounts saved: moved once, then removed
const LEGACY_SESSION_KEY = 'orbit.session'
const LEGACY_WORKSPACE_KEY = 'orbit.workspace'

export async function loadAccounts(): Promise<Accounts> {
  const raw = await storage.get(KEY)
  if (raw) {
    const tokens = Object.fromEntries(await Promise.all(storedSlots(raw).map(async (slot) => [slot, await storage.get(tokenKey(slot)).catch(() => null)] as const)))
    return parseAccounts(raw, tokens, null, null)
  }
  const [legacySession, legacyWorkspace] = await Promise.all([storage.get(LEGACY_SESSION_KEY), storage.get(LEGACY_WORKSPACE_KEY)])
  const accounts = parseAccounts(null, {}, legacySession, legacyWorkspace)
  if (accounts.list.length > 0) {
    await saveAccounts(NO_ACCOUNTS, accounts)
    await Promise.all([storage.remove(LEGACY_SESSION_KEY), storage.remove(LEGACY_WORKSPACE_KEY)])
  }
  return accounts
}

/** Stores `after` over `before`: a removed account's token goes first, a new one is stored before the list names it. */
export async function saveAccounts(before: Accounts, after: Accounts) {
  const { set, remove } = tokenChanges(before, after)
  await Promise.all(remove.map((slot) => storage.remove(tokenKey(slot))))
  await Promise.all(set.map(([slot, token]) => storage.set(tokenKey(slot), token)))
  await storage.set(KEY, serializeAccounts(after))
}

const SERVER_KEY = 'orbit.server'

/** The server of an account that ended, so the sign-in screen offers it again. */
export const rememberServer = (server: string) => storage.set(SERVER_KEY, server).catch(() => undefined)

/** The server of the last account that ended, or `null`. */
export const loadLastServer = () => storage.get(SERVER_KEY).catch(() => null)
