import { useEffect, useLayoutEffect, useRef, useSyncExternalStore } from 'react'
import { type DesktopAppState, desktopAppState, desktopBrowser } from '@/lib/desktopApp'

/**
 * At most two parts side by side: the page and ONE side pane. The desktop app's browser beside the page is a side
 * pane, so is a chat pane (thread, members, …), a doc's Comments and the Ask panel. The newest wins:
 * - a side pane that opens while the browser is beside the page hides the browser (its tabs stay; an agent goes on).
 *   The sidebar then shows "Show the browser"; closing the last side pane brings the browser back by itself.
 * - the browser that comes back beside the page closes the open side panes.
 */

/** The browser shows beside the page now (side mode, open). */
export function browserBeside(state: DesktopAppState | null): boolean {
  return state?.browserArea === true && state.panelOpen === true && state.panelMode !== 'full'
}

/** The open side panes, each with its close function. */
const panes = new Map<symbol, { current: () => void }>()
/** A side pane hid the browser, which comes back when the panes close. */
let replaced = false
const listeners = new Set<() => void>()

function setReplaced(value: boolean) {
  if (replaced === value) return
  replaced = value
  for (const listener of listeners) listener()
}

function paneOpened() {
  if (!browserBeside(desktopAppState())) return
  setReplaced(true)
  desktopBrowser({ op: 'mode', mode: 'hide' })
}

function paneClosed() {
  // later: a pane that mounts again at once (a new route, React's dev double mount) keeps the browser hidden
  setTimeout(() => {
    if (panes.size > 0 || !replaced) return
    setReplaced(false)
    desktopBrowser({ op: 'mode', mode: 'side' })
  }, 0)
}

/** A side pane of the page: `open` while it shows, `close` closes it (the browser beside the page replaces it). */
export function useSidePane(open: boolean, close: () => void) {
  const latest = useRef(close)
  useLayoutEffect(() => {
    latest.current = close
  })
  useEffect(() => {
    if (!open) return undefined
    const id = Symbol('side pane')
    panes.set(id, latest)
    paneOpened()
    return () => {
      panes.delete(id)
      paneClosed()
    }
  }, [open])
}

/** The desktop app's panel opened (`side`: beside the page): nothing to bring back; beside the page, it replaces the panes. */
export function browserOpened(side: boolean) {
  setReplaced(false)
  if (!side) return
  for (const pane of [...panes.values()]) pane.current()
}

/** Shows the browser beside the page again; it closes the side pane that replaced it. */
export function showBrowserBeside() {
  desktopBrowser({ op: 'mode', mode: 'side' })
}

/** A side pane hides the browser now (the sidebar offers to show it again). */
export function useBrowserReplaced(): boolean {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    () => replaced,
    () => false,
  )
}
