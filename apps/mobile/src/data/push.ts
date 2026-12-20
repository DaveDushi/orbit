/**
 * The iPhone's push notifications: the device registration calls and where a tapped notification goes. No React, so
 * a Bun test checks the same functions. The server sends through APNs (`server/internal/push/apns.go`).
 */
import { getPushBadge, registerPushDevice, unregisterPushDeviceByBody } from '@orbit/api/generated/sdk.gen'

import type { OrbitClient } from './orbit'
import { parsePullParam } from '@orbit/api/github'
import { mailRoute } from './mail'
import { pullRoute } from './pull-route'

/** Registers this phone's APNs token for the signed-in session; signing out (or the session ending) stops it. */
export async function registerDevice(client: OrbitClient, token: string, label: string): Promise<void> {
  await registerPushDevice({ client, body: { token, label }, throwOnError: true })
}

/** The token goes in the body, so no access log of the server or a proxy keeps it. */
export async function unregisterDevice(client: OrbitClient, token: string): Promise<void> {
  await unregisterPushDeviceByBody({ client, body: { token }, throwOnError: true })
}

/** The number on the app icon: unread chat (as the Chat tab counts it) and unread inbox, in every workspace. */
export async function appBadge(client: OrbitClient): Promise<number> {
  return (await getPushBadge({ client, throwOnError: true })).data.count
}

/**
 * The app screen for a notification's `url` (a path of the web app): a conversation, a thread reply in it, a mail
 * thread, or the Activity list; anything else opens Home.
 */
export function appPathOf(url: unknown): string {
  if (typeof url !== 'string' || !url.startsWith('/')) return '/'
  const [path = '', query = ''] = url.split('?')
  const chat = /^\/chat\/([\w-]+)$/.exec(path)
  if (chat) {
    const params = new URLSearchParams(query)
    const thread = params.get('thread')
    if (thread && /^[\w-]+$/.test(thread)) return `/chat/thread/${thread}`
    // a new huddle: the conversation opens with its Join card
    return params.get('huddle') === 'join' ? `/chat/${chat[1]}?huddle=join` : `/chat/${chat[1]}`
  }
  if (path === '/activity') {
    // a pull request notice (`?pr=owner/repo/n`) opens the pull request over the current tab
    const pull = parsePullParam(new URLSearchParams(query).get('pr'))
    return pull ? pullRoute(pull) : '/activity'
  }
  // a mail push (`/mail/t/<thread>`) opens the thread; another mail path its folder
  if (path === '/mail' || path.startsWith('/mail/')) return mailRoute(path.split('/').slice(2).filter(Boolean).map(decodeURIComponent))
  if (path === '/profile/notifications') return '/settings/notifications'
  if (path === '/profile/github') return '/settings/github-account'
  // a status change of the user's own suggestion
  if (path === '/profile/suggestions') return '/settings/suggestions'
  // a member's suggestion that waits for an installation admin's approval
  if (path === '/admin/feedback') return '/settings/admin/feedback'
  return '/'
}

/** The workspace a notification's `url` names (`?workspace=`): a tap switches to it first. */
export function workspaceOf(url: unknown): string | null {
  if (typeof url !== 'string' || !url.startsWith('/')) return null
  const id = new URLSearchParams(url.split('?')[1] ?? '').get('workspace')
  return id && /^[\w-]+$/.test(id) ? id : null
}

/**
 * Whether a push that arrives while the app is open is about the conversation or thread on screen (`pathname`): its
 * banner is not shown then, as the message shows in the list.
 */
export function isOpenOnScreen(url: unknown, pathname: string | null): boolean {
  const path = appPathOf(url)
  return pathname !== null && path.startsWith('/chat/') && path === pathname
}

/**
 * Whether a push has no title and no text: the server's badge-only push (the icon's number after a read). It only sets
 * the badge; iOS showed it in the open app as an empty banner.
 */
export function isEmptyNotice(content: { title?: string | null; body?: string | null }): boolean {
  return !content.title?.trim() && !content.body?.trim()
}

/**
 * The `url` of a tapped notification. `expo-notifications` gives a remote push's data from its `body` object only;
 * a server that sends `url` at the top level of the APNs payload (Orbit before it sent `body` too) is read from the
 * push trigger's `payload`.
 */
export function notificationUrl(data: unknown, trigger: unknown): unknown {
  const url = (data as { url?: unknown } | null | undefined)?.url
  if (url !== undefined) return url
  const push = trigger as { type?: unknown; payload?: { url?: unknown } } | null | undefined
  return push?.type === 'push' ? push.payload?.url : undefined
}

/**
 * The user a tapped notification is for (Orbit sends `user_id` in `body` and at the top level), or `null` from a
 * server that sends none.
 */
export function notificationUserId(data: unknown, trigger: unknown): string | null {
  const push = trigger as { type?: unknown; payload?: { user_id?: unknown } } | null | undefined
  const value = (data as { user_id?: unknown } | null | undefined)?.user_id ?? (push?.type === 'push' ? push.payload?.user_id : undefined)
  return typeof value === 'string' && value.length > 0 ? value : null
}

/**
 * What a tap does with a phone of several accounts: opens here (the open account's, or a server that sends no user),
 * switches to the saved account it is for (whose screens then open it), or drops it: it is for no account saved on
 * this phone, or the switch to its account did not open it (`switched`).
 */
export function pushTarget(userId: string | null, openUserId: string, accounts: readonly { userId?: string }[], switched: boolean): { kind: 'here' } | { kind: 'switch'; index: number } | { kind: 'drop' } {
  if (!userId || userId === openUserId) return { kind: 'here' }
  const index = accounts.findIndex((account) => account.userId === userId)
  return index < 0 || switched ? { kind: 'drop' } : { kind: 'switch', index }
}

/** The person turned notifications off on this phone (Settings → Notifications); the app then does not register it. */
export const PUSH_OFF_KEY = 'orbit.push.off'

export type ThisDevice = 'unsupported' | 'blocked' | 'on' | 'off'

/**
 * This phone's row in Notifications: `blocked` when iOS refuses and will not ask again (only the iOS Settings app can
 * allow it), `on` when iOS allows it and the person did not turn it off here, else `off`.
 */
export function thisDeviceState({ ios, granted, canAskAgain, off }: { ios: boolean; granted: boolean; canAskAgain: boolean; off: boolean }): ThisDevice {
  if (!ios) return 'unsupported'
  if (!granted && !canAskAgain) return 'blocked'
  return granted && !off ? 'on' : 'off'
}

/** Registration runs on each start only while iOS allows it, or may still ask, and the person did not turn it off. */
export const shouldRegister = ({ off, granted, canAskAgain }: { off: boolean; granted: boolean; canAskAgain: boolean }) => !off && (granted || canAskAgain)
