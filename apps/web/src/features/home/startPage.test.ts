import { expect, test } from 'bun:test'
import { startPageOf } from './startPage'

test('the device choice wins over the saved start page, and a page the build cannot open is Home', () => {
  expect(startPageOf(null, undefined, ['home', 'tasks'])).toBe('home')
  expect(startPageOf(null, 'tasks', ['home', 'tasks'])).toBe('tasks')
  expect(startPageOf('home', 'tasks', ['home', 'tasks'])).toBe('home')
  expect(startPageOf(null, 'mail', ['home', 'tasks'])).toBe('home')
  expect(startPageOf(null, 'unknown_page', ['home', 'tasks'])).toBe('home')
})
