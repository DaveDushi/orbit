import { useEffect, useRef } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { desktopBrowser, useDesktopApp } from '@/lib/desktopApp'
import { browserOpened } from './sidePanes'
import { orbitTheme } from './slotArea'

/**
 * Keeps the route and the desktop browser panel's mode together (0.1.22): the panel turning to full mode (its ⤢
 * button, Ctrl+Shift+F, a link, an agent's question) opens `/browser`; the panel turning to the side while `/browser`
 * shows goes back to the last page, where the panel sits beside it. Only a change of the panel's state moves: the
 * person's own navigation never jumps back.
 */
export function useBrowserRoute() {
  const desktop = useDesktopApp()
  const navigate = useNavigate()
  const { pathname, search } = useLocation()
  const lastPage = useRef('/')
  useEffect(() => {
    if (pathname !== '/browser') lastPage.current = pathname + search
  }, [pathname, search])
  // the page keeps room for the panel from now on (none yet): the app stops placing it over the window
  const inPage = desktop?.browserArea === true
  useEffect(() => {
    if (inPage && !document.querySelector('[data-slot="browser-slot"]')) desktopBrowser({ op: 'none', theme: orbitTheme() })
  }, [inPage])
  const sideOpen = inPage && desktop?.panelOpen === true && desktop.panelMode !== 'full'
  const state = desktop?.browserArea ? `${desktop.panelOpen === true}:${desktop.panelMode ?? 'side'}` : ''
  const before = useRef(state)
  useEffect(() => {
    if (before.current === state) return
    before.current = state
    // the browser beside the page replaces the open side pane (`sidePanes.ts`)
    if (state.startsWith('true:')) browserOpened(state === 'true:side')
    if (state === 'true:full' && pathname !== '/browser') void navigate('/browser')
    else if (state === 'true:side' && pathname === '/browser') void navigate(lastPage.current)
  }, [state, pathname, navigate])
  /** The panel sits beside this page (side mode): the content area keeps its right part for it. */
  return { side: sideOpen && pathname !== '/browser' }
}
