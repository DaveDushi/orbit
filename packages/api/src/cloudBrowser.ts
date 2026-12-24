/**
 * The person's cloud browser (server/internal/cloudbrowser, .ai/cloud-browser.md): one Chromium per person on the
 * Orbit server, used and watched from the web, the desktop app and the iPhone, and used by agents when the desktop
 * app is closed. Not in the OpenAPI contract. The live view is a WebSocket (`/api/v1/cloud-browser/live`): binary
 * messages are JPEG frames of the page (viewport CSS size in `state.viewport`), text messages are JSON (`state`
 * from the browser, `control` from Orbit, `stopped`, `error`). The client sends input as JSON text (`liveInput`).
 * With `?thumb=1` it is the thumbnail under the agent's message: only frames, at most one every 2 s, no input.
 * The agent's questions (a new site, the run, a download) are normal approval cards in the chat.
 */
import type { Client } from './generated/client/index'

export type CloudPreference = 'desktop_first' | 'cloud_only' | 'desktop_only'

export interface CloudTab {
  id: string
  url: string
  title: string
  active: boolean
  /** The agent's tab: it works there while the owner uses their other tabs (2026-12-24). Older hosts: absent. */
  agent?: boolean
}

export interface CloudDialog {
  type: 'alert' | 'confirm' | 'prompt' | 'beforeunload'
  message: string
  default: string
}

/** The browser's state, from the host. */
export interface CloudState {
  type: 'state'
  url: string
  title: string
  loading: boolean
  tabs: CloudTab[]
  dialog: CloudDialog | null
  agent: boolean
  viewport: { width: number; height: number }
  /** The kind of the page's focused field (never its value); '' when none. Older hosts: absent. */
  focus?: FieldKind
}

/** What kind of field has the focus on the page: the phone opens the matching keyboard. */
export type FieldKind = '' | 'text' | 'password' | 'new-password' | 'username' | 'email' | 'tel' | 'url' | 'number' | 'search' | 'code'

const AUTO_COMPLETE = { password: 'current-password', 'new-password': 'new-password', username: 'username', email: 'email', tel: 'tel', url: 'url', code: 'one-time-code' } as const
const CONTENT_TYPE = { password: 'password', 'new-password': 'newPassword', username: 'username', email: 'emailAddress', tel: 'telephoneNumber', url: 'URL', code: 'oneTimeCode' } as const
const KEYBOARD = { email: 'email-address', tel: 'phone-pad', url: 'url', number: 'number-pad', code: 'number-pad' } as const
const INPUT_MODE = { email: 'email', tel: 'tel', url: 'url', number: 'numeric', code: 'numeric', search: 'search' } as const
const pick = <T extends object>(map: T, kind: FieldKind): T[keyof T] | undefined => (kind in map ? map[kind as keyof T] : undefined)

/** How the phone's typing field looks for the page's focused field (iOS: secure entry and Password AutoFill). */
export function fieldKeyboard(focus: FieldKind | undefined) {
  const kind: FieldKind = focus ?? ''
  const secure = kind === 'password' || kind === 'new-password'
  return {
    kind,
    secure,
    autoComplete: pick(AUTO_COMPLETE, kind) ?? 'off',
    textContentType: pick(CONTENT_TYPE, kind) ?? 'none',
    keyboardType: pick(KEYBOARD, kind) ?? 'default',
    inputMode: pick(INPUT_MODE, kind) ?? 'text',
    placeholder: secure ? 'Password (hidden): type or paste, Return sends' : kind === 'username' ? 'Username or email' : kind === 'code' ? 'Code' : 'Tap here to type on the page',
  } as const
}

/** Orbit's control state: who works in the browser, Take over, a human check. */
export interface CloudControl {
  type: 'control'
  agent: { agent: string; agent_id?: string; step: string; conversation_id: string; workspace_id: string } | null
  taken_over: boolean
  /** 'captcha' or 'code' while the agent waits for the person; '' otherwise. */
  needs_you: '' | 'captcha' | 'code'
}

export interface CloudBrowserView {
  /** The server has a browser host. */
  installed: boolean
  available: boolean
  /** Why not, when not available. */
  reason: string
  preference: CloudPreference
  running: boolean
  profile_bytes: number
  memory_bytes?: number
  state?: CloudState | null
  control: CloudControl
  host_error?: string
}

export interface CloudSettings {
  enabled: boolean
  access: 'everyone' | 'admins' | 'list'
  allowed_user_ids: string[]
  max_concurrent: number
  idle_minutes: number
  memory_mb: number
}

export interface CloudAdminView {
  settings: CloudSettings
  installed: boolean
  host_error?: string
  /** The chosen people (access `list`), with their names. */
  allowed_users: { id: string; name: string; email: string }[]
  browsers: { user_id: string; name: string; email: string; started_at: number; active_at: number; memory_bytes: number; cpu_usec: number; agent: boolean }[]
}

export async function readCloudBrowser(client: Client): Promise<CloudBrowserView> {
  const { data } = await client.get({ url: '/api/v1/cloud-browser', throwOnError: true })
  return data as CloudBrowserView
}

export async function saveCloudPreference(client: Client, preference: CloudPreference): Promise<void> {
  await client.put({ url: '/api/v1/cloud-browser/preference', body: { preference }, throwOnError: true })
}

export async function startCloudBrowser(client: Client): Promise<void> {
  await client.post({ url: '/api/v1/cloud-browser/start', throwOnError: true })
}

export async function stopCloudBrowser(client: Client): Promise<void> {
  await client.post({ url: '/api/v1/cloud-browser/stop', throwOnError: true })
}

/** Stops the browser without saving and deletes its saved sign-ins, cookies, site data and downloads. */
export async function clearCloudBrowserData(client: Client): Promise<void> {
  await client.delete({ url: '/api/v1/cloud-browser/data', throwOnError: true })
}

export type CloudAction = 'take' | 'give' | 'stop' | 'done'

export async function cloudControl(client: Client, action: CloudAction): Promise<void> {
  await client.post({ url: '/api/v1/cloud-browser/control', body: { action }, throwOnError: true })
}

export async function readCloudAdmin(client: Client): Promise<CloudAdminView> {
  const { data } = await client.get({ url: '/api/v1/admin/settings/cloud-browser', throwOnError: true })
  return data as CloudAdminView
}

export async function saveCloudAdmin(client: Client, settings: CloudSettings): Promise<CloudAdminView> {
  const { data } = await client.put({ url: '/api/v1/admin/settings/cloud-browser', body: settings, throwOnError: true })
  return data as CloudAdminView
}

export const preferenceLabels: Record<CloudPreference, string> = {
  desktop_first: 'Desktop app first, then cloud browser',
  cloud_only: 'Cloud browser only',
  desktop_only: 'Desktop app only',
}

export function needsYouText(check: CloudControl['needs_you']): string {
  if (check === 'code') return 'Needs you: type the one-time code in the cloud browser, then tap Done.'
  if (check === 'captcha') return 'Needs you: solve the check in the cloud browser, then tap Done.'
  return ''
}

/**
 * An agent works in the tab in front of the live view: input there waits for Take over (Orbit drops it). The owner's
 * other tabs stay theirs while the agent works. An older host (no `agent` mark on tabs) holds the whole browser.
 */
export function agentHoldsFront(control: CloudControl | null, state: CloudState | null): boolean {
  if (!control?.agent || control.taken_over) return false
  const front = state?.tabs.find((tab) => tab.active)
  return front?.agent !== false
}

/** Take over: control, and the agent's tab in front (the owner may be in another tab). */
export function takeOverInputs(state: CloudState | null): object[] {
  const tab = state?.tabs.find((candidate) => candidate.agent && !candidate.active)
  return tab ? [liveInput.control('take'), liveInput.tab('switch', tab.id)] : [liveInput.control('take')]
}

/** A text message of the live socket, or null for anything else. */
export type LiveMessage = CloudState | CloudControl | { type: 'stopped'; reason: string } | { type: 'error'; text: string }

export function parseLiveMessage(data: string): LiveMessage | null {
  try {
    const message = JSON.parse(data) as { type?: unknown }
    return message && ['state', 'control', 'stopped', 'error'].includes(message.type as string) ? (message as LiveMessage) : null
  } catch {
    return null
  }
}

export function stoppedText(reason: string): string {
  switch (reason) {
    case 'idle':
      return 'The cloud browser stopped after a while without use. Your sign-ins are saved.'
    case 'evicted':
      return 'The cloud browser stopped to make room for someone else. Your sign-ins are saved.'
    case 'cleared':
      return 'The cloud browser data was cleared.'
    case 'ended':
      return 'The cloud browser closed.'
    default:
      return 'The cloud browser stopped.'
  }
}

/** Where a point of the picture (in its shown box) is on the page, in the page's CSS pixels. */
export function pagePoint(x: number, y: number, box: { width: number; height: number }, viewport: { width: number; height: number }) {
  const px = box.width > 0 ? (x / box.width) * viewport.width : 0
  const py = box.height > 0 ? (y / box.height) * viewport.height : 0
  return { x: Math.round(Math.min(Math.max(px, 0), viewport.width)), y: Math.round(Math.min(Math.max(py, 0), viewport.height)) }
}

/** The DevTools modifier bits: Alt 1, Ctrl 2, Meta 4, Shift 8. */
export function modifierBits(event: { altKey?: boolean; ctrlKey?: boolean; metaKey?: boolean; shiftKey?: boolean }): number {
  return (event.altKey ? 1 : 0) | (event.ctrlKey ? 2 : 0) | (event.metaKey ? 4 : 0) | (event.shiftKey ? 8 : 0)
}

const KEY_CODES: Record<string, number> = {
  Backspace: 8, Tab: 9, Enter: 13, Escape: 27, ' ': 32, PageUp: 33, PageDown: 34, End: 35, Home: 36, ArrowLeft: 37, ArrowUp: 38,
  ArrowRight: 39, ArrowDown: 40, Delete: 46, F5: 116,
}

/** A key of the keyboard as the live socket sends it; null for keys the page never gets (modifiers alone). */
export function keyInput(type: 'down' | 'up', event: { key: string; code?: string; altKey?: boolean; ctrlKey?: boolean; metaKey?: boolean; shiftKey?: boolean }) {
  if (['Shift', 'Control', 'Alt', 'Meta', 'CapsLock', 'Dead', 'Unidentified'].includes(event.key)) return null
  const modifiers = modifierBits(event)
  const printable = event.key.length === 1
  const keyCode = KEY_CODES[event.key] ?? (printable ? event.key.toUpperCase().charCodeAt(0) : 0)
  // with Ctrl, Alt or Meta a key types nothing (shortcuts); Enter types a newline
  const text = modifiers & 7 ? '' : printable ? event.key : event.key === 'Enter' ? '\r' : ''
  return { t: 'key', type, key: event.key, code: event.code ?? '', keyCode, text, modifiers }
}

/** The live socket's input messages. */
export const liveInput = {
  mouse: (type: 'down' | 'up' | 'move', point: { x: number; y: number }, button: 'left' | 'right' | 'middle' | 'none' = 'left', clickCount = 1, modifiers = 0) =>
    ({ t: 'mouse', type, ...point, button, buttons: type === 'down' ? 1 : 0, clickCount, modifiers }),
  wheel: (point: { x: number; y: number }, deltaX: number, deltaY: number) => ({ t: 'mouse', type: 'wheel', ...point, button: 'none', deltaX, deltaY }),
  text: (text: string) => ({ t: 'text', text }),
  navigate: (url: string) => ({ t: 'nav', url }),
  back: () => ({ t: 'back' }),
  forward: () => ({ t: 'forward' }),
  reload: () => ({ t: 'reload' }),
  tab: (action: 'new' | 'switch' | 'close', id?: string) => ({ t: 'tab', action, id }),
  dialog: (accept: boolean, text = '') => ({ t: 'dialog', accept, text }),
  control: (action: CloudAction) => ({ t: 'control', action }),
}

/** The live socket's address on an Orbit server; `thumb`: the thumbnail's (frames only, one every 2 s). */
export function liveSocketUrl(origin: string, thumb = false): string {
  const url = new URL('/api/v1/cloud-browser/live', origin)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  if (thumb) url.search = 'thumb=1'
  return url.toString()
}
