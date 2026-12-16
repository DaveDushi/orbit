import { describe, expect, test } from 'bun:test'
import { clampView, clampZoom, MAX_ZOOM, RESET_VIEW, swipeStep, toggleZoom, zoomAround } from './zoomPan'

const image = { width: 400, height: 300 }
const stage = { width: 800, height: 600 }

describe('clampZoom', () => {
  test('keeps the zoom between 100% and 500%', () => {
    expect(clampZoom(0.2)).toBe(1)
    expect(clampZoom(3)).toBe(3)
    expect(clampZoom(12)).toBe(MAX_ZOOM)
  })
})

describe('clampView', () => {
  test('centers an image that is smaller than the stage', () => {
    expect(clampView({ zoom: 1.5, x: 120, y: -80 }, image, stage)).toEqual({ zoom: 1.5, x: 0, y: 0 })
  })

  test('stops the pan at the image edges', () => {
    // at 4x the image is 1600 x 1200: 400 px to each side and 300 px up and down
    expect(clampView({ zoom: 4, x: 900, y: -900 }, image, stage)).toEqual({ zoom: 4, x: 400, y: -300 })
    expect(clampView({ zoom: 4, x: -100, y: 50 }, image, stage)).toEqual({ zoom: 4, x: -100, y: 50 })
  })

  test('clamps the zoom too', () => {
    expect(clampView({ zoom: 9, x: 0, y: 0 }, image, stage).zoom).toBe(MAX_ZOOM)
    expect(clampView({ zoom: 0.3, x: 50, y: 50 }, image, stage)).toEqual(RESET_VIEW)
  })
})

describe('zoomAround', () => {
  test('keeps the image point under the pointer', () => {
    const at = { x: 100, y: 50 }
    const view = zoomAround(RESET_VIEW, 2, at)
    expect(view).toEqual({ zoom: 2, x: -100, y: -50 })
    // the image point under `at` (100, 50 at 100%) is still under it: x + 100 * 2 = 100
    expect(view.x + 100 * view.zoom).toBe(at.x)
  })

  test('follows the fingers of a pinch', () => {
    expect(zoomAround(RESET_VIEW, 2, { x: 0, y: 0 }, { x: 30, y: -20 })).toEqual({ zoom: 2, x: 30, y: -20 })
  })

  test('stops at the zoom limits', () => {
    expect(zoomAround({ zoom: 4, x: 0, y: 0 }, 20, { x: 10, y: 0 }).zoom).toBe(MAX_ZOOM)
    expect(zoomAround({ zoom: 2, x: 40, y: 0 }, 0.1, { x: 0, y: 0 })).toEqual({ zoom: 1, x: 20, y: 0 })
  })
})

describe('toggleZoom', () => {
  test('zooms in around the point at 100%, and back to 100% when zoomed', () => {
    const zoomed = toggleZoom(RESET_VIEW, { x: 40, y: 0 })
    expect(zoomed.zoom).toBe(2.5)
    expect(zoomed.x).toBe(-60)
    expect(toggleZoom(zoomed, { x: 0, y: 0 })).toEqual(RESET_VIEW)
  })
})

describe('swipeStep', () => {
  test('a long move to the side steps, a short or upright one does not', () => {
    expect(swipeStep(-80, 10)).toBe(1)
    expect(swipeStep(80, 10)).toBe(-1)
    expect(swipeStep(40, 0)).toBe(0)
    expect(swipeStep(70, 90)).toBe(0)
  })
})
