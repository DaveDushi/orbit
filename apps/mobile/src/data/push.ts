/**
 * The iPhone's push notifications: the device registration calls and where a tapped notification goes. No React, so
 * a Bun test checks the same functions. The server sends through APNs (`server/internal/push/apns.go`).
 */
import { getPushBadge, readPushNotifications, registerPushDevice, unregisterPushDeviceByBody } from '@orbit/api/generated/sdk.gen'

import type { OrbitClient } from './orbit'
import { appRoute } from './app-links'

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
 * The tags of shown notifications whose content is read now (or answered, or gone): the app removes those
 * notifications (`server/internal/push/fork_cleared.go`).
 */
export async function readTags(client: OrbitClient, tags: string[]): Promise<string[]> {
  if (tags.length === 0) return []
  return (await readPushNotifications({ client, body: { tags }, throwOnError: true })).data.read
}

/** The most tags one check sends (the server's limit). */
export const MAX_READ_TAGS = 40

/** A notification that iOS shows in Notification Center, as the app reads it. */
export type Shown = { identifier: string; tag: string | null; userId: string | null }

/** What a presented notification is about: its `tag` (`chat:<conversation>`, `inbox:<id>`, `mail:<thread>`…) and its user. */
export function shownOf(notification: { request: { identifier: string; content: { data?: unknown }; trigger: unknown } }): Shown {
  const { identifier, content, trigger } = notification.request
  const push = trigger as { type?: unknown; payload?: { tag?: unknown } } | null | undefined
  const tag = (content.data as { tag?: unknown } | null | undefined)?.tag ?? (push?.type === 'push' ? push.payload?.tag : undefined)
  return { identifier, tag: typeof tag === 'string' && tag.length > 0 ? tag : null, userId: notificationUserId(content.data, trigger) }
}

/** The notifications of the open account (a server that sends no user counts as it); other accounts' stay. */
function mine(shown: readonly Shown[], userId: string): Shown[] {
  return shown.filter((notification) => notification.tag !== null && (notification.userId === null || notification.userId === userId))
}

/** The tags to ask the server about: the open account's, each once, at most `MAX_READ_TAGS`. */
export function tagsToCheck(shown: readonly Shown[], userId: string): string[] {
  return [...new Set(mine(shown, userId).map((notification) => notification.tag!))].slice(0, MAX_READ_TAGS)
}

/** The ids of the open account's notifications with one of these tags. */
export function withTags(shown: readonly Shown[], tags: readonly string[], userId: string): string[] {
  return mine(shown, userId)
    .filter((notification) => tags.includes(notification.tag!))
    .map((notification) => notification.identifier)
}

/**
 * The ids of the notifications about the screen that is open (`pathname`): a conversation (its messages and its
 * huddle), a thread, or a mail thread. The person sees it now, so they go before the server knows it is read.
 */
export function shownOnScreen(shown: readonly Shown[], pathname: string | null, userId: string): string[] {
  const conversation = /^\/chat\/([\w-]+)$/.exec(pathname ?? '')?.[1]
  const thread = /^\/chat\/thread\/([\w-]+)$/.exec(pathname ?? '')?.[1]
  const mail = /^\/mail\/([^/?]+)$/.exec(pathname ?? '')?.[1]
  const about = (tag: string) => {
    if (thread) return tag.startsWith('chat:') && tag.endsWith(`:${thread}`) && tag.split(':').length === 3
    if (conversation && conversation !== 'thread' && conversation !== 'unreads' && conversation !== 'threads') return tag === `chat:${conversation}` || tag === `huddle:${conversation}`
    if (mail) return tag === `mail:${safeDecode(mail)}`
    return false
  }
  return mine(shown, userId)
    .filter((notification) => about(notification.tag!))
    .map((notification) => notification.identifier)
}

function safeDecode(text: string): string {
  try {
    return decodeURIComponent(text)
  } catch {
    return text
  }
}

/**
 * The read tags of the server's background push (`ClearedPayload`): `{ cleared: [...], user_id }` beside `aps`, as
 * `expo-notifications` gives it to a background task (`data`). `null` for any other push.
 */
export function clearedOf(data: unknown): { userId: string; tags: string[] } | null {
  const payload = data as { cleared?: unknown; user_id?: unknown } | null | undefined
  if (!payload || !Array.isArray(payload.cleared) || typeof payload.user_id !== 'string' || payload.user_id.length === 0) return null
  const tags = payload.cleared.filter((tag): tag is string => typeof tag === 'string' && tag.length > 0)
  return { userId: payload.user_id, tags }
}

/**
 * The app screen for a notification's `url` (a path of the web app): a conversation, a thread reply in it, a mail
 * thread, a task, a doc, Activity…; anything else opens Home.
 */
export function appPathOf(url: unknown): string {
  return (typeof url === 'string' && appRoute(url)) || '/'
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
