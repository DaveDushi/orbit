/** Below this width a toast's text wraps into a tall column. */
const MIN_WIDTH = 320

/**
 * Shows the "New version available" toast once the page is wide enough. Sonner measures a toast's height once, when
 * it appears, and uses that height whenever the toasts expand on hover: shown while the page was squeezed (the Orbit
 * desktop app squeezed it to 1 px while its window was minimized, before 0.1.17), the toast grew to 400 px on hover.
 */
export function showWhenWide(win: Pick<Window, 'innerWidth' | 'addEventListener' | 'removeEventListener'>, show: () => void) {
  if (win.innerWidth >= MIN_WIDTH) return show()
  const retry = () => {
    if (win.innerWidth < MIN_WIDTH) return
    win.removeEventListener('resize', retry)
    show()
  }
  win.addEventListener('resize', retry)
}
