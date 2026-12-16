import { describe, expect, test } from 'bun:test'
import { isDoubleTap, zoomRect } from './zoom'

const size = { width: 400, height: 800 }

describe('zoomRect', () => {
  test('centers the zoomed part on the tap', () => {
    expect(zoomRect({ x: 200, y: 400 }, size, 2)).toEqual({ x: 100, y: 200, width: 200, height: 400 })
  })

  test('keeps the part inside the image near an edge', () => {
    expect(zoomRect({ x: 10, y: 790 }, size, 2.5)).toEqual({ x: 0, y: 480, width: 160, height: 320 })
  })

  test('scale 1 is the whole image, and the scale stays between 1 and 5', () => {
    expect(zoomRect({ x: 50, y: 50 }, size, 1)).toEqual({ x: 0, y: 0, ...size })
    expect(zoomRect({ x: 200, y: 400 }, size, 50).width).toBe(80)
  })
})

describe('isDoubleTap', () => {
  test('two taps close in time and place', () => {
    expect(isDoubleTap({ at: 1000, x: 100, y: 100 }, { at: 1200, x: 110, y: 95 })).toBe(true)
    expect(isDoubleTap({ at: 1000, x: 100, y: 100 }, { at: 1400, x: 100, y: 100 })).toBe(false)
    expect(isDoubleTap({ at: 1000, x: 100, y: 100 }, { at: 1100, x: 200, y: 100 })).toBe(false)
    expect(isDoubleTap(null, { at: 1000, x: 100, y: 100 })).toBe(false)
  })
})
