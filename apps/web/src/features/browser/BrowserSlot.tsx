import { useEffect, useRef } from 'react'
import { cn } from 'cn'
import { desktopBrowser } from '@/lib/desktopApp'
import { orbitTheme, overlayCovers, slotArea } from './slotArea'

/**
 * The room Orbit keeps for the desktop app's browser panel (0.1.22): an empty box in the content area, whose place and
 * size go to the app on every change (window size, sidebar, zoom, theme), so the native panel lies exactly on it.
 * While one of Orbit's dialogs or menus opens over it, the panel steps aside.
 */
export function BrowserSlot({ className }: { className?: string }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = ref.current
    if (!el) return undefined
    let sent = ''
    let frame = 0
    const report = () => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(() => {
        const rect = el.getBoundingClientRect()
        const area = slotArea(rect, overlayCovers(rect))
        const theme = orbitTheme()
        const message = area ? { op: 'area' as const, ...area, dpr: window.devicePixelRatio || 1, theme } : { op: 'none' as const, theme }
        const text = JSON.stringify(message)
        if (text !== sent) {
          sent = text
          desktopBrowser(message)
        }
      })
    }
    report()
    const size = new ResizeObserver(report)
    size.observe(el)
    size.observe(document.documentElement)
    // the theme (light or dark) and Orbit's layers that open over the panel
    const theme = new MutationObserver(report)
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ['class', 'style'] })
    theme.observe(document.body, { childList: true, subtree: false, attributes: true, attributeFilter: ['data-state'] })
    window.addEventListener('resize', report)
    // a sidebar that slides moves the slot without a new size on every frame: measure until it ends
    document.addEventListener('transitionend', report, true)
    const tick = window.setInterval(report, 500)
    return () => {
      cancelAnimationFrame(frame)
      size.disconnect()
      theme.disconnect()
      window.removeEventListener('resize', report)
      document.removeEventListener('transitionend', report, true)
      window.clearInterval(tick)
      desktopBrowser({ op: 'none' })
    }
  }, [])
  return <div ref={ref} data-slot="browser-slot" aria-hidden="true" className={cn('min-h-0 min-w-0 bg-background', className)} />
}
