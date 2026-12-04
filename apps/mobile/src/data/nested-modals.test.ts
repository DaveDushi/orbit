import { expect, test } from 'bun:test'
import { nestedModalChange, outerModalVisible } from './nested-modals'

test('the drawer stays until the workspace sheet opened from it has gone', () => {
  // the sheet shows over the drawer
  let nested = nestedModalChange(new Set(), 'switcher', true)
  // a workspace is picked: the drawer closes faster (150 ms) than the sheet (180 ms + the iOS dismissal)
  expect(outerModalVisible(false, nested)).toBe(true)
  nested = nestedModalChange(nested, 'switcher', false)
  expect(outerModalVisible(false, nested)).toBe(false)
})

test('repeated or late reports do not keep the drawer up', () => {
  const none: ReadonlySet<string> = new Set()
  let nested = nestedModalChange(none, 'a', true)
  expect(nestedModalChange(nested, 'a', true)).toBe(nested)
  nested = nestedModalChange(nested, 'b', true)
  nested = nestedModalChange(nested, 'a', false)
  // the unmount after onDismiss reports `a` again
  nested = nestedModalChange(nested, 'a', false)
  expect(outerModalVisible(false, nested)).toBe(true)
  nested = nestedModalChange(nested, 'b', false)
  expect(nested.size).toBe(0)
  expect(outerModalVisible(true, nested)).toBe(true)
})
