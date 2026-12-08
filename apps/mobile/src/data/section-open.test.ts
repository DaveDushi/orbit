import { expect, test } from 'bun:test'

import { storedOpen } from './section-open'

test('storedOpen reads what was written and falls back for anything else', () => {
  expect(storedOpen('1', false)).toBe(true)
  expect(storedOpen('0', true)).toBe(false)
  expect(storedOpen(null, true)).toBe(true)
  expect(storedOpen('yes', false)).toBe(false)
})
