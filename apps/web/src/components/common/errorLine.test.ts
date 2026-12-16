import { describe, expect, test } from 'bun:test'
import { errorLine } from './errorLine'

describe('errorLine', () => {
  test('names the error and the components it was in, on one line', () => {
    const stack = '\n    at HuddleBar (https://orbit.test/assets/index.js:1:2)\n    at div\n    at HuddleDock (https://orbit.test/assets/index.js:3:4)'
    expect(errorLine(new TypeError("Cannot read properties of undefined (reading 'includes')"), stack)).toBe(
      "page error: TypeError: Cannot read properties of undefined (reading 'includes') in HuddleBar < div < HuddleDock",
    )
  })

  test('clips a long message and takes anything thrown', () => {
    expect(errorLine(new Error('x'.repeat(1000))).length).toBe('page error: Error: '.length + 300 - 'Error: '.length)
    expect(errorLine('plain')).toBe('page error: plain')
  })
})
