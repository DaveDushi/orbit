/**
 * The accounts saved on this device: one session per Orbit server and user, and the one that is open. Pure, so the
 * rules are tested without the keychain (`session.ts` stores it). Each account's token has a keychain key of its own
 * (named by its `slot`), and so has a Cloudflare Access service token; the list itself holds no secret.
 */
/** A Cloudflare Access service token: the app sends it on every request to a server behind Cloudflare Access. */
export interface ProxyAccess {
  clientId: string
  clientSecret: string
}

export interface StoredSession {
  server: string
  token: string
  /** Kept in the keychain like the token, never in the list. */
  access?: ProxyAccess
  /** Names the account's token in the keychain and its cache file: random, made when the account is saved. */
  slot: string
  /** Missing only on a session saved before accounts existed, until the server confirms it. */
  userId?: string
  name?: string
  email?: string
  /** The workspace the user chose last in this account. */
  workspaceId?: string
}

export interface Accounts {
  list: StoredSession[]
  /** `accountKey` of the open account; `null` when none is open (signed out, or the open one ended). */
  active: string | null
}

export const NO_ACCOUNTS: Accounts = { list: [], active: null }

export const accountKey = (account: Pick<StoredSession, 'server' | 'userId'>) => `${account.server} ${account.userId ?? ''}`

export const activeAccount = (accounts: Accounts) => accounts.list.find((account) => accountKey(account) === accounts.active) ?? null

/** `orbit.example.com`: the server without its scheme, as the account rows show it. */
export const serverHost = (server: string) => server.replace(/^https?:\/\//, '')

/** Letters and digits only: a slot is part of a keychain key and of a file name. */
const SLOT = /^[a-z0-9]{8,40}$/

export const newSlot = () => `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 12)}`.replace(/[^a-z0-9]/g, '')

/** The headers of the service token; none without one. `X-Orbit-No-Redirect` makes the server send a Drive file's
 * bytes itself: iOS keeps these headers on a redirect, and a 307 to the bucket would hand the token to its host. */
export const proxyHeaders = (access: ProxyAccess | undefined): Record<string, string> =>
  access ? { 'CF-Access-Client-Id': access.clientId, 'CF-Access-Client-Secret': access.clientSecret, 'X-Orbit-No-Redirect': '1' } : {}

/** Whether `url` is on the server's origin; an address that cannot be read is not. */
export function sameOrigin(url: string, server: string): boolean {
  try {
    return new URL(url).origin === new URL(server).origin
  } catch {
    return false
  }
}

/** The headers of a request that the app sends to the account's server by hand (files, images, sockets). */
export const sessionHeaders = (session: Pick<StoredSession, 'token' | 'access'>): Record<string, string> => ({ Authorization: `Bearer ${session.token}`, ...proxyHeaders(session.access) })

const isAccess = (value: unknown): value is ProxyAccess =>
  typeof value === 'object' && value !== null && typeof (value as ProxyAccess).clientId === 'string' && typeof (value as ProxyAccess).clientSecret === 'string'

/** A stored service token (JSON), or `undefined` when there is none or it cannot be read. */
export function parseAccess(raw: string | null | undefined): ProxyAccess | undefined {
  if (!raw) return undefined
  try {
    const value: unknown = JSON.parse(raw)
    return isAccess(value) ? { clientId: value.clientId, clientSecret: value.clientSecret } : undefined
  } catch {
    return undefined
  }
}

type SavedAccount = Omit<StoredSession, 'token' | 'access'>

const isSaved = (value: unknown): value is SavedAccount =>
  typeof value === 'object' && value !== null && typeof (value as SavedAccount).server === 'string' && typeof (value as SavedAccount).slot === 'string' && SLOT.test((value as SavedAccount).slot)

function savedList(raw: string | null): { list: SavedAccount[]; active: unknown } | null {
  if (!raw) return null
  try {
    const value = JSON.parse(raw) as { list?: unknown; active?: unknown }
    return { list: Array.isArray(value.list) ? value.list.filter(isSaved) : [], active: value.active }
  } catch {
    return { list: [], active: null }
  }
}

/** The slots the stored list names, so their tokens can be read before `parseAccounts`. */
export const storedSlots = (raw: string | null) => savedList(raw)?.list.map((account) => account.slot) ?? []

/** The list as it is stored: every account without its token and service token. */
export const serializeAccounts = (accounts: Accounts) =>
  JSON.stringify({ list: accounts.list.map(({ token: _token, access: _access, ...account }) => account), active: accounts.active })

/**
 * The stored accounts with their tokens (`tokens` by slot), or the one session (and workspace) an older version saved.
 * An account whose token is missing is left out. Bad data reads as no accounts. `access` holds the stored service
 * tokens by slot (see `parseAccess`).
 */
export function parseAccounts(
  raw: string | null,
  tokens: Record<string, string | null | undefined>,
  legacySession: string | null,
  legacyWorkspace: string | null,
  slot = newSlot(),
  access: Record<string, string | null | undefined> = {},
): Accounts {
  const saved = savedList(raw)
  if (saved) {
    const list: StoredSession[] = []
    for (const account of saved.list) {
      const token = tokens[account.slot]
      const proxy = parseAccess(access[account.slot])
      if (typeof token === 'string' && token.length > 0) list.push({ ...account, token, ...(proxy ? { access: proxy } : {}) })
    }
    const active = typeof saved.active === 'string' && list.some((account) => accountKey(account) === saved.active) ? saved.active : null
    return { list, active }
  }
  if (!legacySession) return NO_ACCOUNTS
  try {
    const session = JSON.parse(legacySession) as { server?: unknown; token?: unknown } | null
    if (typeof session?.server !== 'string' || typeof session.token !== 'string') return NO_ACCOUNTS
    const account: StoredSession = { server: session.server, token: session.token, slot, ...(legacyWorkspace ? { workspaceId: legacyWorkspace } : {}) }
    return { list: [account], active: accountKey(account) }
  } catch {
    return NO_ACCOUNTS
  }
}

/**
 * Saves a signed-in account and opens it. Signing in again to the same user on the same server replaces the old
 * session, and keeps its slot (its cache).
 */
export function addAccount(accounts: Accounts, account: StoredSession): Accounts {
  const key = accountKey(account)
  const old = accounts.list.find((item) => accountKey(item) === key)
  const list = accounts.list.filter((item) => item !== old)
  return { list: [...list, old ? { ...account, slot: old.slot } : account], active: key }
}

/** Removes an account; when it was the open one, none is open. */
export function removeAccount(accounts: Accounts, key: string): Accounts {
  return { list: accounts.list.filter((item) => accountKey(item) !== key), active: accounts.active === key ? null : accounts.active }
}

/**
 * Changes one account in place (the user's name after a check, the chosen workspace). A change of the key (a session
 * from an older version learns its user) also moves the open account.
 */
export function updateAccount(accounts: Accounts, key: string, change: Partial<Omit<StoredSession, 'slot'>>): Accounts {
  const current = accounts.list.find((item) => accountKey(item) === key)
  if (!current) return accounts
  const next = { ...current, ...change }
  const nextKey = accountKey(next)
  // the same user was also saved under its full key: keep one entry (its token goes with `tokenChanges`)
  const list = accounts.list.filter((item) => accountKey(item) !== nextKey || item === current).map((item) => (item === current ? next : item))
  return { list, active: accounts.active === key ? nextKey : accounts.active }
}

/** The keychain writes from one list to the next: the tokens to store (new or changed), and the slots to delete. */
export function tokenChanges(before: Accounts, after: Accounts): { set: [slot: string, token: string][]; remove: string[] } {
  const was = new Map(before.list.map((account) => [account.slot, account.token]))
  const now = new Set(after.list.map((account) => account.slot))
  return {
    set: after.list.filter((account) => was.get(account.slot) !== account.token).map((account) => [account.slot, account.token]),
    remove: [...was.keys()].filter((slot) => !now.has(slot)),
  }
}

/**
 * The keychain writes of the service tokens from one list to the next: the ones to store (JSON, new or changed), and
 * the slots whose service token goes (the account went, or signed in again without one).
 */
export function accessChanges(before: Accounts, after: Accounts): { set: [slot: string, access: string][]; remove: string[] } {
  const stored = (account: StoredSession) => (account.access ? JSON.stringify({ clientId: account.access.clientId, clientSecret: account.access.clientSecret }) : null)
  const was = new Map(before.list.map((account) => [account.slot, stored(account)]))
  const now = new Map(after.list.map((account) => [account.slot, stored(account)]))
  return {
    set: [...now].filter((entry): entry is [string, string] => entry[1] !== null && was.get(entry[0]) !== entry[1]),
    remove: [...was].filter(([slot, value]) => value !== null && !now.get(slot)).map(([slot]) => slot),
  }
}
