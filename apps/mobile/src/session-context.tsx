import { QueryClient } from '@tanstack/react-query'
import { createContext, type ReactNode, use, useEffect, useRef, useState } from 'react'

import { resetAccountState } from './data/account-reset'
import { accountKey, type Accounts, activeAccount, addAccount, newSlot, NO_ACCOUNTS, removeAccount, type StoredSession, updateAccount } from './data/accounts'
import { createClient, currentUser, type OrbitClient, signOut as endSession, type User } from './data/orbit'
import { CACHE_MAX_AGE } from './data/persist'
import { retryQuery } from './data/query-retry'
import { launchErrorEndsSession } from './data/session-launch'
import { unregisterPush } from './push'
import { unregisterCalls } from './callkit'
import { whenUnlocked } from '../modules/orbit-call'
import { forgetCache, forgetLegacyCache } from './query-cache'
import { loadAccounts, rememberServer, saveAccounts } from './session'

export type SessionState =
  | { status: 'loading' }
  | { status: 'signed_out'; error?: string }
  /** The saved session could not be checked (offline, a 5xx): it is kept, and `retry` checks it again. */
  | { status: 'offline'; session: StoredSession; error: string }
  /** `queries` is the account's own cache: data of one account never shows in another. */
  | { status: 'signed_in'; session: StoredSession; user: User; client: OrbitClient; queries: QueryClient }

/** A new sign-in: the slot is made when the account is saved. */
export type NewSession = Pick<StoredSession, 'server' | 'token' | 'access'>

interface SessionContextValue {
  state: SessionState
  /** Every account saved on this device, the open one too. */
  accounts: StoredSession[]
  /** Saves the account and opens it; another open account stays saved. */
  signIn: (session: NewSession, user: User) => Promise<void>
  /** Ends the open account's session and removes only it; the next saved account opens, if there is one. */
  signOut: () => Promise<void>
  /** Opens another saved account. */
  switchAccount: (key: string) => Promise<void>
  /** Checks the saved session again after `offline`. */
  retry: () => Promise<void>
  /** The signed-in user after a profile change. */
  setUser: (user: User) => void
  /** Remembers the workspace the user chose in the open account. */
  setWorkspace: (id: string) => void
}

const SessionContext = createContext<SessionContextValue | null>(null)

export const errorMessage = (error: unknown) => (error instanceof Error ? error.message : String(error))

// Live sockets keep the data fresh; a refetch on every mount would only repeat it. A list stays in memory as long as
// it stays on disk (`PersistedCache`), so going back to a screen shows it at once and refreshes it in place.
export const newQueryClient = () => new QueryClient({ defaultOptions: { queries: { staleTime: 30_000, gcTime: CACHE_MAX_AGE, retry: retryQuery } } })

const withUser = (session: StoredSession, user: User): StoredSession => ({ ...session, userId: user.id, name: user.display_name, email: user.email })

export function SessionProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<SessionState>({ status: 'loading' })
  const [accounts, setAccounts] = useState<Accounts>(NO_ACCOUNTS)
  /** The saved accounts as of now: a change saves on top of the last one, not of a render's copy. */
  const saved = useRef<Accounts>(NO_ACCOUNTS)
  /** The keychain writes, one after the other, each from the list before it. */
  const writing = useRef<Promise<void>>(Promise.resolve())
  /** The session the current client belongs to: a late 401 from a session that already ended must not end the next one. */
  const current = useRef<StoredSession | null>(null)

  const change = (next: (accounts: Accounts) => Accounts) => {
    const before = saved.current
    const after = next(before)
    saved.current = after
    setAccounts(after)
    writing.current = writing.current.catch(() => undefined).then(() => saveAccounts(before, after))
    return writing.current
  }

  /** Removes the open account from this phone: its token, its cache on disk; the sign-in screen offers its server. */
  const forget = async () => {
    const session = activeAccount(saved.current)
    if (!session) return
    await change((accounts) => removeAccount(accounts, accountKey(session))).catch(() => undefined)
    await forgetCache(session.slot)
    await rememberServer(session.server)
  }

  /** The open session was revoked or expired: it is removed, and the sign-in screen lists the other saved accounts. */
  const expire = async () => {
    current.current = null
    resetAccountState()
    setState({ status: 'signed_out', error: 'Your session ended. Sign in again.' })
    await forget()
  }

  /** One client and one query cache per opened session. A 401 means the session was revoked or expired. */
  const open = (session: StoredSession) => {
    current.current = session
    // before the account's screens render: nothing of the account before shows in them
    resetAccountState()
    const queries = newQueryClient()
    const client = createClient(session.server, () => session.token, {
      access: session.access,
      onUnauthorized: () => {
        if (current.current === session) void expire()
      },
      // a write the workspace's subscription refused: fetch the billing state again, so the banner shows at once
      onPaymentRequired: () => void queries.invalidateQueries({ queryKey: ['billing'] }),
    })
    return { client, queries }
  }

  /** Opens a saved session if the server still accepts it. A 401 already signed out through the client. */
  const resume = async (session: StoredSession) => {
    const { client, queries } = open(session)
    try {
      const user = await currentUser(client)
      if (current.current !== session) return
      const next = withUser(session, user)
      // a session saved before accounts existed learns its user here; the name follows profile changes
      await change((accounts) => updateAccount(accounts, accountKey(session), next)).catch(() => undefined)
      setState({ status: 'signed_in', session: next, user, client, queries })
    } catch (error) {
      if (!launchErrorEndsSession(error) && current.current === session) setState({ status: 'offline', session, error: errorMessage(error) })
    }
  }

  useEffect(() => {
    void forgetLegacyCache()
    void (async () => {
      // A call answered on a locked phone can start the app before its keychain opens (items saved before the
      // after-first-unlock rule): the accounts are read once it opens, never taken as signed out.
      saved.current = await loadAccounts()
        .catch(async () => {
          await whenUnlocked()
          return loadAccounts()
        })
        .catch(() => NO_ACCOUNTS)
      setAccounts(saved.current)
      const session = activeAccount(saved.current)
      if (!session) return setState({ status: 'signed_out' })
      await resume(session)
    })()
  }, [])

  // The memory cache of an account that closed goes once its screens have gone.
  const queries = state.status === 'signed_in' ? state.queries : null
  const shown = useRef<QueryClient | null>(null)
  useEffect(() => {
    const left = shown.current
    shown.current = queries
    if (left && left !== queries) left.clear()
  }, [queries])

  const retry = async () => {
    if (state.status === 'offline') await resume(state.session)
  }

  const signIn = async (session: NewSession, user: User) => {
    const account = withUser({ ...session, slot: newSlot() }, user)
    await change((accounts) => addAccount(accounts, account))
    // the same user again keeps its slot
    const opened = activeAccount(saved.current) ?? account
    setState({ status: 'signed_in', session: opened, user, ...open(opened) })
  }

  const switchAccount = async (key: string) => {
    const target = saved.current.list.find((account) => accountKey(account) === key)
    if (!target) return
    current.current = null
    setState({ status: 'loading' })
    await change((accounts) => ({ ...accounts, active: key })).catch(() => undefined)
    await resume(target)
  }

  const signOut = async () => {
    current.current = null
    if (state.status === 'signed_in') {
      // while the session still works: the phone gets no more pushes for it
      await unregisterPush(state.client)
      await unregisterCalls(state.client, state.session.slot)
      await endSession(state.client).catch(() => undefined)
    }
    await forget()
    const next = saved.current.list[0]
    if (next) return switchAccount(accountKey(next))
    resetAccountState()
    setState({ status: 'signed_out' })
  }

  const setUser = (user: User) => setState((current) => (current.status === 'signed_in' ? { ...current, user } : current))

  const setWorkspace = (id: string) => {
    const key = saved.current.active
    if (key) void change((accounts) => updateAccount(accounts, key, { workspaceId: id })).catch(() => undefined)
  }

  return <SessionContext value={{ state, accounts: accounts.list, signIn, signOut, switchAccount, retry, setUser, setWorkspace }}>{children}</SessionContext>
}

export function useSession(): SessionContextValue {
  const value = use(SessionContext)
  if (!value) throw new Error('useSession must be used inside <SessionProvider>')
  return value
}

/**
 * The signed-in client, user and sign-out, also with no workspace (`useOrbit()` needs one): the account screens that
 * work without a workspace, such as deleting the account, use this.
 */
export function useSignedIn() {
  const { state, signOut } = useSession()
  if (state.status !== 'signed_in') throw new Error('useSignedIn needs a signed-in session')
  return { client: state.client, user: state.user, signOut }
}
