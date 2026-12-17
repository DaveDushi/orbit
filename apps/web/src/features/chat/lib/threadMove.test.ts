import { describe, expect, test } from 'bun:test'
import type { Message } from '../api/types'
import { testMessage } from './testMessage'
import { canMoveMessage, mayMoveTo, movingMessages, threadTargets } from './threadMove'

function message(id: string, authorId: string, extra: Partial<Message> = {}): Message {
  return testMessage({ id, authorId, conversationId: 'c', body: 'text', ...extra })
}

describe('move into thread rules', () => {
  test('only normal main-list messages without replies move', () => {
    expect(canMoveMessage(message('1', 'a'))).toBe(true)
    expect(canMoveMessage(message('1', 'a', { replyCount: 2 }))).toBe(false)
    expect(canMoveMessage(message('1', 'a', { threadRootId: 'r', alsoInChannel: true }))).toBe(false)
    expect(canMoveMessage(message('1', 'a', { kind: 'pin' }))).toBe(false)
    expect(canMoveMessage(message('1', 'a', { blocks: [] }))).toBe(false)
    expect(canMoveMessage(message('1', 'a', { body: '📝 **Huddle notes** https://x/chat/huddle-notes/1' }))).toBe(false)
    expect(canMoveMessage(message('1', 'a', { sendState: 'sending' }))).toBe(false)
  })

  test('the moved messages’ author, the target’s author or a manager may move', () => {
    const scott = message('2', 'scott')
    const mine = message('1', 'me')
    expect(mayMoveTo([scott], mine, 'me', false)).toBe(true)
    expect(mayMoveTo([mine], scott, 'me', false)).toBe(true)
    expect(mayMoveTo([scott], message('3', 'eve'), 'me', false)).toBe(false)
    expect(mayMoveTo([scott], message('3', 'eve'), 'me', true)).toBe(true)
    // never into its own thread
    expect(mayMoveTo([mine], mine, 'me', true)).toBe(false)
  })

  test('a selected message moves the selection, oldest first', () => {
    const a = message('a', 'me')
    const b = message('b', 'me')
    const other = message('c', 'me')
    expect(movingMessages(b, [b, a]).map((m) => m.id)).toEqual(['a', 'b'])
    expect(movingMessages(other, [a, b]).map((m) => m.id)).toEqual(['c'])
  })

  test('targets are the newest allowed messages, without the moved ones', () => {
    const list = [message('1', 'me'), message('2', 'eve'), message('3', 'me'), message('4', 'scott', { kind: 'join' })]
    expect(threadTargets(list, [list[2]], 'me', false).map((m) => m.id)).toEqual(['2', '1'])
    expect(threadTargets(list, [list[1]], 'me', false).map((m) => m.id)).toEqual(['3', '1'])
  })
})
