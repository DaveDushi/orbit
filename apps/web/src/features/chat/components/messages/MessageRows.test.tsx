import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { render } from '@testing-library/react'
import type { Message } from '../../api/types'
import { MessageRowBoundary } from './MessageRows'

const message = (id: string) => ({ id }) as Message

// The Connect card of a catalog entry with no asks threw this before `catalogAbilities` (2026-12-29).
function Broken(): never {
  throw new TypeError("Cannot read properties of undefined (reading 'charAt')")
}

let quiet: ReturnType<typeof spyOn>
beforeEach(() => {
  quiet = spyOn(console, 'error').mockImplementation(() => {})
})
afterEach(() => quiet.mockRestore())

test('a message that throws shows one line, and the other messages stay', () => {
  const view = render(
    <div>
      <MessageRowBoundary message={message('a')}>
        <p>first message</p>
      </MessageRowBoundary>
      <MessageRowBoundary message={message('b')}>
        <Broken />
      </MessageRowBoundary>
    </div>,
  )
  expect(view.getByText('first message')).toBeTruthy()
  const line = view.getByText('This message could not be shown.')
  expect(line.getAttribute('data-message-id')).toBe('b')
  expect(view.queryByText('Something went wrong')).toBeNull()
})

test('a new message object tries again', () => {
  const view = render(
    <MessageRowBoundary message={message('b')}>
      <Broken />
    </MessageRowBoundary>,
  )
  expect(view.getByText('This message could not be shown.')).toBeTruthy()
  view.rerender(
    <MessageRowBoundary message={message('b')}>
      <p>fixed message</p>
    </MessageRowBoundary>,
  )
  expect(view.getByText('fixed message')).toBeTruthy()
})
