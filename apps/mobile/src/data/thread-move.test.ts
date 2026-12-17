import { describe, expect, test } from 'bun:test'

import type { MessageRecord } from './orbit'
import { canMoveMessage, mayMoveTo, threadTargets } from './thread-move'

const message = (id: string, author: string, extra: Partial<MessageRecord> = {}) =>
  ({ id, author_id: author, kind: 'message', deleted: false, blocks: null, body: 'text', thread_root_id: null, also_in_channel: false, reply_count: 0, bot: null, ...extra }) as MessageRecord

describe('move into thread', () => {
  test('only normal main-list messages without replies move', () => {
    expect(canMoveMessage(message('1', 'a'))).toBe(true)
    expect(canMoveMessage(message('1', 'a', { reply_count: 1 }))).toBe(false)
    expect(canMoveMessage(message('1', 'a', { thread_root_id: 'r' }))).toBe(false)
    expect(canMoveMessage(message('1', 'a', { kind: 'join' }))).toBe(false)
    expect(canMoveMessage(message('1', 'a', { body: '📝 **Huddle notes** link' }))).toBe(false)
  })

  test('the authors of the two messages or a manager may move', () => {
    expect(mayMoveTo([message('2', 'scott')], message('1', 'me'), 'me', false)).toBe(true)
    expect(mayMoveTo([message('2', 'me')], message('1', 'scott'), 'me', false)).toBe(true)
    expect(mayMoveTo([message('2', 'scott')], message('1', 'eve'), 'me', false)).toBe(false)
    expect(mayMoveTo([message('2', 'scott')], message('1', 'eve'), 'me', true)).toBe(true)
  })

  test('targets: newest first, never the moved message', () => {
    const loaded = [message('1', 'me'), message('2', 'eve'), message('3', 'me')]
    expect(threadTargets(loaded, [loaded[2]], 'me', false).map((item) => item.id)).toEqual(['2', '1'])
  })
})
