import { afterEach, expect, test } from 'bun:test'
import { act, renderHook } from '@testing-library/react'
import { storedOpen, useSectionOpen } from './sectionOpen'

afterEach(() => window.localStorage.clear())

test('storedOpen reads what was written and falls back for anything else', () => {
  expect(storedOpen('1', false)).toBe(true)
  expect(storedOpen('0', true)).toBe(false)
  expect(storedOpen(null, true)).toBe(true)
  expect(storedOpen('yes', false)).toBe(false)
})

test('useSectionOpen remembers the state per card', () => {
  const first = renderHook(() => useSectionOpen('a', true))
  expect(first.result.current[0]).toBe(true)
  act(() => first.result.current[1](false))
  expect(first.result.current[0]).toBe(false)
  expect(renderHook(() => useSectionOpen('a', true)).result.current[0]).toBe(false)
  expect(renderHook(() => useSectionOpen('b', false)).result.current[0]).toBe(false)
})
