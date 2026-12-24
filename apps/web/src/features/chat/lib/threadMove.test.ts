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

  test('an agent’s answer moves once its run ended', () => {
    const activity = (status: string) => [{ type: 'agent_activity', status, started_at: 1, steps: [] }] as unknown as Message['blocks']
    expect(canMoveMessage(message('1', 'agent', { blocks: activity('done') }))).toBe(true)
    expect(canMoveMessage(message('1', 'agent', { blocks: activity('failed') }))).toBe(true)
    expect(canMoveMessage(message('1', 'agent', { blocks: activity('working') }))).toBe(false)
    expect(mayMoveTo([message('2', 'eve')], message('1', 'agent', { blocks: activity('working') }))).toBe(false)
  })

  test('anyone’s message moves under anyone’s, never into its own thread', () => {
    const scott = message('2', 'scott')
    const eve = message('1', 'eve')
    expect(mayMoveTo([scott], eve)).toBe(true)
    expect(mayMoveTo([eve], scott)).toBe(true)
    expect(mayMoveTo([eve], eve)).toBe(false)
    expect(mayMoveTo([eve], message('3', 'scott', { threadRootId: '1', alsoInChannel: true }))).toBe(false)
  })

  test('a selected message moves the selection, oldest first', () => {
    const a = message('a', 'me')
    const b = message('b', 'me')
    const other = message('c', 'me')
    expect(movingMessages(b, [b, a]).map((m) => m.id)).toEqual(['a', 'b'])
    expect(movingMessages(other, [a, b]).map((m) => m.id)).toEqual(['c'])
  })

  test('targets are the newest normal messages, without the moved ones', () => {
    const list = [message('1', 'me'), message('2', 'eve'), message('3', 'scott'), message('4', 'scott', { kind: 'join' })]
    expect(threadTargets(list, [list[2]]).map((m) => m.id)).toEqual(['2', '1'])
    expect(threadTargets(list, [list[1]]).map((m) => m.id)).toEqual(['3', '1'])
  })
})
