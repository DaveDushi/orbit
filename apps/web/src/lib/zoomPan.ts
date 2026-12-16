/**
 * Zoom and pan of an image in a viewer (`ZoomableImage`). Points are in px from the center of the stage; the image
 * is drawn centered with `translate(x, y) scale(zoom)` (origin at its center).
 */

export const MIN_ZOOM = 1
export const MAX_ZOOM = 5
/** A double click or double tap at 100% zooms to this. */
export const DOUBLE_TAP_ZOOM = 2.5
/** A one-finger move this far to the side (px) on an image at 100% goes to the previous or next image. */
export const SWIPE_DISTANCE = 60

export type Point = { x: number; y: number }
export type Size = { width: number; height: number }
export type ZoomView = { zoom: number; x: number; y: number }

export const RESET_VIEW: ZoomView = { zoom: 1, x: 0, y: 0 }

const clamp = (value: number, min: number, max: number) => Math.min(max, Math.max(min, value))

export const clampZoom = (zoom: number) => clamp(zoom, MIN_ZOOM, MAX_ZOOM)

/**
 * The view with the zoom in its limits and the pan kept so that the image covers the stage where it can: no empty
 * edge on a side where the zoomed image is larger than the stage, centered on a side where it is smaller.
 * `image` is the image's size at 100%.
 */
export function clampView(view: ZoomView, image: Size, stage: Size): ZoomView {
  const zoom = clampZoom(view.zoom)
  const maxX = Math.max(0, (image.width * zoom - stage.width) / 2)
  const maxY = Math.max(0, (image.height * zoom - stage.height) / 2)
  return { zoom, x: maxX === 0 ? 0 : clamp(view.x, -maxX, maxX), y: maxY === 0 ? 0 : clamp(view.y, -maxY, maxY) }
}

/**
 * The view at `zoom` where the image point under `from` is now under `to` (the same point for a wheel or a
 * double tap; a pinch also moves with the fingers). The zoom is clamped first, the pan is not: see `clampView`.
 */
export function zoomAround(view: ZoomView, zoom: number, from: Point, to: Point = from): ZoomView {
  const next = clampZoom(zoom)
  return {
    zoom: next,
    x: to.x - ((from.x - view.x) * next) / view.zoom,
    y: to.y - ((from.y - view.y) * next) / view.zoom,
  }
}

/** A double click or double tap: zoom in around the point, or back to 100% when zoomed. */
export function toggleZoom(view: ZoomView, at: Point): ZoomView {
  return view.zoom > MIN_ZOOM ? RESET_VIEW : zoomAround(view, DOUBLE_TAP_ZOOM, at)
}

/** The step of a finger's move on an image at 100%: -1 (to the right: previous), 1 (to the left: next) or 0. */
export function swipeStep(dx: number, dy: number): -1 | 0 | 1 {
  if (Math.abs(dx) < SWIPE_DISTANCE || Math.abs(dx) <= Math.abs(dy)) return 0
  return dx < 0 ? 1 : -1
}
