import type { WidthRange } from '@/features/chat/components/sidebar/storedWidth'

/**
 * The browser beside a page (side mode): its width is a share of the content area, so it follows the window. Half
 * by default; at least 320 px, at most 70% (the page keeps the rest). Remembered per device.
 */
export const SIDE = { min: 320, maxShare: 0.7, share: 0.5 } as const
export const SIDE_SHARE_KEY = 'orbit:browser:side_share'

/** The widths the resize handle allows in a content area of `area` px; `initial` is half (the double-click). */
export function sideRange(area: number): WidthRange {
  const max = Math.max(SIDE.min, Math.floor(area * SIDE.maxShare))
  return { min: SIDE.min, max, initial: Math.round(area * SIDE.share) }
}

/** The browser's width in px for a remembered `share`, kept in the range. */
export function sideWidth(area: number, share: number): number {
  const range = sideRange(area)
  const wanted = Number.isFinite(share) && share > 0 ? area * share : range.initial
  return Math.round(Math.min(range.max, Math.max(range.min, wanted)))
}

/** The share to remember for a dragged width of `px` (kept in the range first). */
export function sideShare(area: number, px: number): number {
  if (area <= 0) return SIDE.share
  return sideWidth(area, px / area) / area
}

/** The remembered share, or half when none (or a bad value) is stored. */
export function storedSideShare(storage: Pick<Storage, 'getItem'> = window.localStorage): number {
  const value = Number(storage.getItem(SIDE_SHARE_KEY))
  return Number.isFinite(value) && value > 0 && value < 1 ? value : SIDE.share
}
