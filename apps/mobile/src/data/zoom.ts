/** Zoom of an image in the full-screen viewer (`ZoomableImage`), as on the web: 100% to 500%, a double tap to 250%. */

export const MAX_ZOOM = 5
export const DOUBLE_TAP_ZOOM = 2.5
/** Two taps this close in time (ms) and place (pt) are a double tap. */
export const DOUBLE_TAP_MS = 300
const DOUBLE_TAP_SLOP = 30

export type Tap = { at: number; x: number; y: number }
type Size = { width: number; height: number }
export type Rect = { x: number; y: number; width: number; height: number }

const clamp = (value: number, min: number, max: number) => Math.min(max, Math.max(min, value))

export function isDoubleTap(previous: Tap | null, tap: Tap): boolean {
  return previous !== null && tap.at - previous.at < DOUBLE_TAP_MS && Math.hypot(tap.x - previous.x, tap.y - previous.y) < DOUBLE_TAP_SLOP
}

/**
 * The part of the image (in its coordinates at 100%) to show at `scale`, centered on the tap where the image allows:
 * the rect for iOS `zoomToRect`. At scale 1 it is the whole image (back to 100%).
 */
export function zoomRect(tap: { x: number; y: number }, size: Size, scale: number): Rect {
  const width = size.width / clamp(scale, 1, MAX_ZOOM)
  const height = size.height / clamp(scale, 1, MAX_ZOOM)
  return {
    x: clamp(tap.x - width / 2, 0, size.width - width),
    y: clamp(tap.y - height / 2, 0, size.height - height),
    width,
    height,
  }
}
