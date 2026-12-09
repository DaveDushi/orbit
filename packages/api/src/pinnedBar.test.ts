import { expect, test } from 'bun:test'
import { nextPinId, parseClosedPins, pinAfterChange, pinnedBarVisible, shownPinId } from './pinnedBar'

test('the bar shows with pins, hides after close, and comes back only for a new pin', () => {
  expect(pinnedBarVisible([], null)).toBe(false)
  expect(pinnedBarVisible(['b', 'a'], null)).toBe(true)
  // closed with b and a pinned
  expect(pinnedBarVisible(['b', 'a'], ['b', 'a'])).toBe(false)
  // an unpin keeps it closed
  expect(pinnedBarVisible(['a'], ['b', 'a'])).toBe(false)
  // a new pin (also of an older message) brings it back
  expect(pinnedBarVisible(['b', 'x', 'a'], ['b', 'a'])).toBe(true)
  // a pin that was unpinned and pinned again is not new
  expect(pinnedBarVisible(['b', 'a'], ['b', 'a', 'c'])).toBe(false)
  expect(pinnedBarVisible([], [])).toBe(false)
})

test('the stored list is read only when it is a list of ids', () => {
  expect(parseClosedPins(null)).toBeNull()
  expect(parseClosedPins('')).toBeNull()
  expect(parseClosedPins('{not json')).toBeNull()
  expect(parseClosedPins('{"a":1}')).toBeNull()
  expect(parseClosedPins('["a",2]')).toBeNull()
  expect(parseClosedPins('["a","b"]')).toEqual(['a', 'b'])
  expect(parseClosedPins('[]')).toEqual([])
})

test('the preview walks through the pins and starts again at the newest', () => {
  const pins = ['c', 'b', 'a']
  expect(shownPinId(pins, null)).toBe('c')
  expect(shownPinId(pins, 'b')).toBe('b')
  // an unpinned pin gives its place to the newest
  expect(shownPinId(pins, 'gone')).toBe('c')
  expect(shownPinId([], 'a')).toBeNull()
  expect(nextPinId(pins, null)).toBe('b')
  expect(nextPinId(pins, 'b')).toBe('a')
  expect(nextPinId(pins, 'a')).toBe('c')
  expect(nextPinId(['c'], 'c')).toBe('c')
  expect(nextPinId([], null)).toBeNull()
})

test('a new pin is shown at once; an unpin or the first load keeps the shown pin', () => {
  expect(pinAfterChange(['c', 'a'], ['c', 'b', 'a'], 'a')).toBe('b')
  expect(pinAfterChange(['c', 'b', 'a'], ['c', 'a'], 'a')).toBe('a')
  expect(pinAfterChange(['c', 'a'], ['c', 'a'], null)).toBeNull()
})
