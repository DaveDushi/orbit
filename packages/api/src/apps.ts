/**
 * Custom web apps of a workspace. `/apps` is what this member may open; `/workspace-apps` is the setup for owners and
 * admins. Like the agent's integrations, these routes are not in the OpenAPI contract.
 */
import type { Client } from './generated/client/index'

export type AppOpenMode = 'embed' | 'new_tab'
export type AppRole = 'owner' | 'admin' | 'member'

/** One app as a member sees it. */
export interface WorkspaceApp {
  slug: string
  name: string
  icon: string
  url: string
  open_mode: AppOpenMode
  /** Whether the site lets Orbit show it in a frame, checked once by the server; `unknown` until then (the frame is tried). */
  frame?: AppFrame
}

export type AppFrame = 'allowed' | 'blocked' | 'unknown'

/** One of a person's own bookmarks in a workspace (only they see it). */
export interface Bookmark {
  id: string
  name: string
  icon: string
  url: string
  frame: AppFrame
}

/**
 * How an app or bookmark opens: in the Orbit desktop app's browser panel (its sign-ins stay in the panel's profile, no
 * frame limits), in Orbit's frame when the site allows it, else in a new tab (`blocked`: with a note that says why).
 */
export type OpenPlan = 'desktop' | 'frame' | 'tab' | 'blocked'

export function openPlan(item: { open_mode?: AppOpenMode; frame?: AppFrame }, desktop: boolean): OpenPlan {
  if (desktop) return 'desktop'
  if (item.open_mode === 'new_tab') return 'tab'
  return item.frame === 'blocked' ? 'blocked' : 'frame'
}

export interface AppSignIn {
  client_id: string
  redirect_uris: string[]
  issuer: string
  discovery_url: string
  /** The Auth URL to enter in the app: on the iPhone app's host when the server has one, since a login can guard the issuer. */
  authorization_url: string
}

export interface ManagedApp extends WorkspaceApp {
  id: string
  allowed_roles: AppRole[]
  sign_in: AppSignIn | null
  created_at: number
  updated_at: number
  /** Only in the answer that made the secret. Orbit cannot show it again. */
  client_secret?: string
}

export interface ManagedAppList {
  items: ManagedApp[]
  /** The server has `ORBIT_APP_KEY`, which sign-in needs. */
  can_sign_in: boolean
}

export interface ManagedAppInput {
  name?: string
  slug?: string
  icon?: string
  url?: string
  allowed_roles?: AppRole[]
  open_mode?: AppOpenMode
  /** Non-empty turns sign-in on, empty turns it off. */
  redirect_uris?: string[]
}

const apps = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/apps`
const managed = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/workspace-apps`
const json = { 'Content-Type': 'application/json' }

/** The address of the wrapper document that frames an app. */
export const appFrameUrl = (workspaceId: string, slug: string) => `${apps(workspaceId)}/${encodeURIComponent(slug)}/frame`

/**
 * The site an app shows, for the header and the Home card: the host with its port (`app.example.com`,
 * `localhost:3000`), without `www.`, in its ASCII form (an `xn--` name is not dressed as a look-alike). `null` for an
 * address that does not parse or is not http(s).
 */
export function appHost(url: string): string | null {
  try {
    const parsed = new URL(url)
    if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') return null
    return parsed.host.replace(/^www\./, '') || null
  } catch {
    return null
  }
}

export async function readApps(client: Client, workspaceId: string): Promise<WorkspaceApp[]> {
  const { data } = await client.get({ url: apps(workspaceId), throwOnError: true })
  return (data as { items: WorkspaceApp[] }).items
}

export async function readManagedApps(client: Client, workspaceId: string): Promise<ManagedAppList> {
  const { data } = await client.get({ url: managed(workspaceId), throwOnError: true })
  return data as ManagedAppList
}

export async function createManagedApp(client: Client, workspaceId: string, input: ManagedAppInput): Promise<ManagedApp> {
  const { data } = await client.post({ url: managed(workspaceId), body: input, headers: json, throwOnError: true })
  return data as ManagedApp
}

export async function updateManagedApp(client: Client, workspaceId: string, id: string, input: ManagedAppInput): Promise<ManagedApp> {
  const { data } = await client.patch({ url: `${managed(workspaceId)}/${id}`, body: input, headers: json, throwOnError: true })
  return data as ManagedApp
}

export async function deleteManagedApp(client: Client, workspaceId: string, id: string): Promise<void> {
  await client.delete({ url: `${managed(workspaceId)}/${id}`, throwOnError: true })
}

export async function rotateManagedAppSecret(client: Client, workspaceId: string, id: string): Promise<ManagedApp> {
  const { data } = await client.post({ url: `${managed(workspaceId)}/${id}/rotate-secret`, throwOnError: true })
  return data as ManagedApp
}

const bookmarks = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/bookmarks`

/** The address of the wrapper document that frames a bookmark. */
export const bookmarkFrameUrl = (workspaceId: string, id: string) => `${bookmarks(workspaceId)}/${encodeURIComponent(id)}/frame`

export async function readBookmarks(client: Client, workspaceId: string): Promise<Bookmark[]> {
  const { data } = await client.get({ url: bookmarks(workspaceId), throwOnError: true })
  return (data as { items: Bookmark[] }).items
}

export async function addBookmark(client: Client, workspaceId: string, input: { name: string; url: string; icon?: string }): Promise<Bookmark> {
  const { data } = await client.post({ url: bookmarks(workspaceId), body: input, headers: json, throwOnError: true })
  return data as Bookmark
}

export async function removeBookmark(client: Client, workspaceId: string, id: string): Promise<void> {
  await client.delete({ url: `${bookmarks(workspaceId)}/${encodeURIComponent(id)}`, throwOnError: true })
}
