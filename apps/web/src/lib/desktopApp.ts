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
  /** "Save passwords in Orbit browser" (0.1.15+, Windows only; absent elsewhere). */
  savePasswords?: boolean
}

export type DesktopAction = 'autostart' | 'links' | 'agentBrowser' | 'togglePanel' | 'savePasswords' | 'clearPasswords' | 'update' | 'check' | 'server' | 'diagnostics' | 'quit'

type Bridge = {
  getState?: () => DesktopAppState | null
  action?: (name: DesktopAction, on?: boolean) => void
  openApp?: (key: string, name: string, url: string) => void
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
