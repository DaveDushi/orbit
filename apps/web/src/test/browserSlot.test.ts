import { expect, test } from 'bun:test'
import { overlayCovers, slotArea } from '@/features/browser/slotArea'

// The room Orbit keeps for the desktop app's browser panel (0.1.22): its rectangle, or none while an Orbit layer
// (a dialog, a menu) opens over it, since the native panel would hide that layer.
const rect = (left: number, top: number, width: number, height: number) =>
  ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON() {} }) as DOMRect

test('the slot reports its rounded rectangle, nothing when it is empty or covered', () => {
  expect(slotArea(rect(260.333, 48, 1019.667, 752), false)).toEqual({ x: 260.33, y: 48, width: 1019.67, height: 752 })
  expect(slotArea(rect(0, 0, 0, 500), false)).toBeNull()
  expect(slotArea(rect(0, 0, 500, 500), true)).toBeNull()
})

test('a dialog or menu over the slot counts; one beside it does not', () => {
  document.body.innerHTML = '<div role="dialog" id="d"></div><div role="menu" id="m"></div>'
  const box = (id: string, r: DOMRect) => {
    ;(document.getElementById(id) as HTMLElement).getBoundingClientRect = () => r
  }
  box('d', rect(0, 0, 0, 0))
  box('m', rect(10, 700, 200, 80))
  expect(overlayCovers(rect(260, 48, 1000, 750))).toBe(false)
  box('m', rect(240, 700, 200, 80))
  expect(overlayCovers(rect(260, 48, 1000, 750))).toBe(true)
})
