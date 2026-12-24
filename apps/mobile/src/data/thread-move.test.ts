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

  test('an agent’s answer moves once its run ended', () => {
    const activity = (status: string) => [{ type: 'agent_activity', status, started_at: 1, steps: [] }] as unknown as MessageRecord['blocks']
    expect(canMoveMessage(message('1', 'agent', { blocks: activity('done') }))).toBe(true)
    expect(canMoveMessage(message('1', 'agent', { blocks: activity('working') }))).toBe(false)
    expect(mayMoveTo([message('2', 'eve')], message('1', 'agent', { blocks: activity('working') }))).toBe(false)
  })

  test('anyone’s message moves under anyone’s, never into its own thread', () => {
    expect(mayMoveTo([message('2', 'scott')], message('1', 'eve'))).toBe(true)
    expect(mayMoveTo([message('1', 'eve')], message('1', 'eve'))).toBe(false)
  })

  test('targets: newest first, never the moved message', () => {
    const loaded = [message('1', 'me'), message('2', 'eve'), message('3', 'scott')]
    expect(threadTargets(loaded, [loaded[2]]).map((item) => item.id)).toEqual(['2', '1'])
  })
})
