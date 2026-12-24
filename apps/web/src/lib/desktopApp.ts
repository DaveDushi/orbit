import { useSyncExternalStore } from 'react'

/** The Orbit desktop app's state, from its bridge script (`apps/desktop/crates/orbit-desktop/assets/bridge.js`, 0.1.8+). */
export interface DesktopAppState {
  app: string
  os: string
  autostart: boolean
  /** "Start with Windows", "Open at login" or "Start at login". */
  autostartLabel: string
  /** A newer version, or null. */
  update: string | null
  /** The update is downloading (Windows). */
  updating: boolean
  /** The app installs updates itself (Windows); else it opens the download. */
  install: boolean
  /** Links to other sites open in the app's own browser panel, not the default browser (0.1.12+; absent before). */
  links?: boolean
  /** "Let Orbit agents use this browser" (0.1.13+; absent before). */
  agentBrowser?: boolean
  /** Opens apps and bookmarks in its browser panel (0.1.14+; absent before). */
  apps?: boolean
  /** The browser panel shows (0.1.15+; absent before). */
  panelOpen?: boolean
  /** The agent that works in the browser panel now, or null (0.1.15+). */
  agentWorking?: string | null
  /** Links, agents' use of the browser and saved passwords are always on: no switches (0.1.23+). */
  browserAlwaysOn?: boolean
  /** "Save passwords in Orbit browser" (0.1.15+, Windows only; absent elsewhere). */
  savePasswords?: boolean
  /** The browser panel lives in Orbit's content area: the page keeps room for it and reports where (0.1.22+). */
  browserArea?: boolean
  /** Full (the `/browser` page) or the side of the content area (0.1.22+). */
  panelMode?: 'full' | 'side'
  /** The panel's tabs, for the sidebar and the `/browser` page (0.1.22+). */
  browserTabs?: DesktopBrowserTab[]
}

interface DesktopBrowserTab {
  id: number
  title: string
  url: string
  /** An agent's tab, and that agent's name and user id (desktop 0.1.30; older apps: absent). */
  agent: boolean
  agentName?: string
  agentId?: string
  /** The tab in front. */
  active: boolean
}

/** What the page tells the desktop app about its browser panel (0.1.22+, `bridge.js` `browser`). */
export type DesktopBrowserMessage =
  | { op: 'area'; x: number; y: number; width: number; height: number; dpr: number; theme: DesktopTheme }
  | { op: 'none'; theme?: DesktopTheme }
  | { op: 'mode'; mode: 'full' | 'side' | 'hide' }
  | { op: 'select'; id: number }
  /** A web address or a search, in a new tab in full mode. */
  | { op: 'open'; url: string }

/** Orbit's look for the panel's toolbar: CSS colours and the font. */
export interface DesktopTheme {
  dark: boolean
  background: string
  card: string
  foreground: string
  muted: string
  border: string
  accent: string
  font: string
}

export type DesktopAction = 'autostart' | 'links' | 'agentBrowser' | 'togglePanel' | 'savePasswords' | 'clearPasswords' | 'update' | 'check' | 'server' | 'diagnostics' | 'quit'

type Bridge = {
  getState?: () => DesktopAppState | null
  action?: (name: DesktopAction, on?: boolean) => void
  openApp?: (key: string, name: string, url: string) => void
  browser?: (message: DesktopBrowserMessage) => void
  log?: (text: string) => void
  huddle?: (view: DesktopHuddleView | null) => void
  onHuddle?: (handler: ((command: string) => void) | null) => void
  huddleMini?: (op: DesktopMiniOp, direction?: DesktopMiniEdge) => void
}

/** What the desktop app's huddle mini window shows (0.1.26+, `bridge.js` `huddle`). */
export interface DesktopHuddleView {
  title: string
  status: string
  muted: boolean
  camera: boolean
  people: { name: string; speaking: boolean; muted: boolean }[]
}

/** In the desktop app (any version). */
export const inDesktopApp = typeof window !== 'undefined' && '__orbitDesktop' in window

/** The bridge, read when asked (the desktop app adds it before the page's scripts run). */
function bridge(): Bridge | null {
  return typeof window !== 'undefined' ? ((window as { __orbitDesktop?: Bridge }).__orbitDesktop ?? null) : null
}

function subscribe(onChange: () => void) {
  window.addEventListener('orbit-desktop', onChange)
  return () => window.removeEventListener('orbit-desktop', onChange)
}

/** The app's state; null in a browser and in apps before 0.1.8 (they have the tray menu only). */
export function useDesktopApp(): DesktopAppState | null {
  return useSyncExternalStore(subscribe, () => bridge()?.getState?.() ?? null, () => null)
}

export function desktopAction(name: DesktopAction, on?: boolean) {
  bridge()?.action?.(name, on)
}

/** Opens an app or bookmark in the desktop app's browser panel: one tab per `key`, which stays open. */
export function desktopOpenApp(key: string, name: string, url: string) {
  bridge()?.openApp?.(key, name, url)
}

/** Tells the desktop app where its browser panel goes, its mode, or a tab to show (0.1.22+). */
export function desktopBrowser(message: DesktopBrowserMessage) {
  bridge()?.browser?.(message)
}

/** The app's state now, outside React (a page that leaves reads it in its cleanup). */
export function desktopAppState(): DesktopAppState | null {
  return bridge()?.getState?.() ?? null
}

/** A line in the desktop app's diagnostics log (0.1.6+); nothing in a browser. */
export function desktopLog(text: string) {
  bridge()?.log?.(text)
}

/**
 * The desktop app's huddle mini window (0.1.26+): `null` when this app has none. `show` sends the huddle (`null`: none);
 * `listen` takes the window's buttons ('mute', 'camera', 'leave') until it is called with `null`.
 */
export function desktopHuddleWindow(): { show: (view: DesktopHuddleView | null) => void; listen: (handler: ((command: string) => void) | null) => void } | null {
  const app = bridge()
  const { huddle, onHuddle } = app ?? {}
  if (!app || !huddle || !onHuddle) return null
  return { show: (view) => huddle(view), listen: (handler) => onHuddle(handler) }
}

export type DesktopMiniOp = 'ready' | 'show' | 'drag' | 'resize'
export type DesktopMiniEdge = 'n' | 'e' | 's' | 'w' | 'ne' | 'nw' | 'se' | 'sw'

/**
 * The desktop app's own huddle mini window (0.1.28+): `null` in a browser and in older apps. The app asks the page
 * for it with `orbit-huddle-mini` window events (`open`, `close`); the page opens it with
 * `window.open(DESKTOP_MINI_URL)` and draws into it. `op`: drawn (show it), back to Orbit, move the window, or resize
 * it from an edge.
 */
export function desktopHuddleMini(): { op: (op: DesktopMiniOp, direction?: DesktopMiniEdge) => void } | null {
  const huddleMini = bridge()?.huddleMini
  return huddleMini ? { op: (op, direction) => huddleMini(op, direction) } : null
}

/** The address the desktop app knows as its mini window (`apps/desktop/.../mini.rs` `URL`). */
export const DESKTOP_MINI_URL = 'about:blank#orbit-huddle-mini'
