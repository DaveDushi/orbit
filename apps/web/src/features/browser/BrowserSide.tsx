import { type CSSProperties, useCallback, useState } from 'react'
import { Global } from 'reicon-react'
import { Tip } from '@/components/common/Tip'
import { ResizeHandle } from '@/features/chat/components/sidebar/ResizeHandle'
import { BrowserSlot } from './BrowserSlot'
import { showBrowserBeside, useBrowserReplaced } from './sidePanes'
import { SIDE_SHARE_KEY, sideRange, sideShare, sideWidth, storedSideShare } from './sideLayout'

/**
 * The desktop app's browser beside the page (side mode): the slot its panel lies on, with a handle on its left edge.
 * Dragging sets the width (the panel follows the slot live); a double-click goes back to half. The width is a share of
 * the content area, remembered on this device. The handle stays left of the slot: the native panel covers the slot.
 */
export function BrowserSide() {
  const [area, setArea] = useState(0)
  const [share, setShare] = useState(storedSideShare)
  // the content row that the page and the browser share
  const measure = useCallback((node: HTMLDivElement | null) => {
    const row = node?.parentElement
    if (!row) return undefined
    setArea(row.getBoundingClientRect().width)
    const observer = new ResizeObserver(([entry]) => setArea(entry.contentRect.width))
    observer.observe(row)
    return () => observer.disconnect()
  }, [])
  const width = area > 0 ? sideWidth(area, share) : null
  const resize = (px: number) => {
    if (area <= 0) return
    const next = sideShare(area, px)
    setShare(next)
    window.localStorage.setItem(SIDE_SHARE_KEY, String(next))
  }
  return (
    <div
      ref={measure}
      data-slot="browser-side"
      className="relative flex w-[var(--browser-width,50%)] shrink-0 border-l border-border max-[899px]:w-full"
      style={width ? ({ '--browser-width': `${width}px` } as CSSProperties) : undefined}
    >
      {width ? (
        <ResizeHandle edge="left" width={width} range={sideRange(area)} label="Resize the browser" onResize={resize} className="after:left-[6px] data-[edge=left]:-left-2" />
      ) : null}
      <BrowserSlot className="flex-1" />
    </div>
  )
}

/**
 * While a side pane (a thread, Comments, the Ask panel) took the browser's place beside the page: a small tab on the
 * right edge of the content area brings the browser back in one click (it closes that pane).
 */
export function ShowBrowserTab() {
  if (!useBrowserReplaced()) return null
  return (
    <Tip label="Show the browser (Ctrl+Shift+B)" side="left">
      <button
        type="button"
        data-slot="show-browser-tab"
        aria-label="Show the browser"
        className="absolute top-1/2 right-0 z-20 flex h-14 w-6 -translate-y-1/2 items-center justify-center rounded-l-md border border-r-0 border-border bg-card text-muted-foreground shadow-sm outline-none hover:text-foreground focus-visible:outline-1 focus-visible:outline-solid focus-visible:outline-primary max-[899px]:hidden"
        onClick={showBrowserBeside}
      >
        <Global className="size-4" aria-hidden="true" />
      </button>
    </Tip>
  )
}
