import { describe, expect, test } from 'bun:test'
import { dragToWheel, jpegDataUrl } from './cloud-browser'

describe('cloud browser on the phone', () => {
  test('a frame becomes a data URL with the same bytes', () => {
    const bytes = new Uint8Array(70_000).map((_, i) => i % 251)
    const url = jpegDataUrl(bytes.buffer)
    expect(url.startsWith('data:image/jpeg;base64,')).toBe(true)
    const decoded = Uint8Array.from(atob(url.slice('data:image/jpeg;base64,'.length)), (c) => c.charCodeAt(0))
    expect(decoded).toEqual(bytes)
  })

  test('dragging up scrolls the page down, in page pixels', () => {
    expect(dragToWheel(-100, 0, 0.5)).toEqual({ deltaX: 0, deltaY: 200 })
    expect(dragToWheel(40, -20, 1)).toEqual({ deltaX: 20, deltaY: -40 })
  })
})
