import { expect, test } from 'bun:test'
import { showWhenWide } from './newVersionToast'

test('the toast waits until the page is wide enough to measure it right', () => {
  const listeners: (() => void)[] = []
  const win = {
    innerWidth: 1,
    addEventListener: (_: string, listener: () => void) => listeners.push(listener),
    removeEventListener: (_: string, listener: () => void) => listeners.splice(listeners.indexOf(listener), 1),
  }
  let shown = 0
  showWhenWide(win as never, () => shown++)
  expect(shown).toBe(0)
  win.innerWidth = 200
  listeners[0]()
  expect(shown).toBe(0)
  win.innerWidth = 1280
  listeners[0]()
  expect(shown).toBe(1)
  expect(listeners).toHaveLength(0)
  showWhenWide(win as never, () => shown++)
  expect(shown).toBe(2)
})
