import { expect, test } from 'bun:test'
import { autoGrowMaxHeight } from './auto-grow'

test('ten lines on a tall window', () => {
  expect(autoGrowMaxHeight(844, 24, 16)).toBe(256)
})

test('40% of the window when the lines need more', () => {
  expect(autoGrowMaxHeight(500, 24, 16)).toBe(200)
  expect(autoGrowMaxHeight(844, 24, 16, 20)).toBe(338)
})

test('fewer lines', () => {
  expect(autoGrowMaxHeight(844, 20, 18, 6)).toBe(138)
})
