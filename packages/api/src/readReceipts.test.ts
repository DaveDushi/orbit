import { describe, expect, test } from 'bun:test'
import { applyReceiptSignal, isReceiptSignal, latestOwnMessageId, receiptText, receiptView, type ReceiptRecord, type Receipts } from './readReceipts'

const member = (user_id: string, delivered: string | null, seen: string | null): ReceiptRecord => ({
  user_id,
  delivered_message_id: delivered,
  delivered_at: delivered ? 1 : null,
  seen_message_id: seen,
  seen_at: seen ? 2 : null,
})
const receipts = (members: ReceiptRecord[], seen = true): Receipts => ({ conversation_id: 'c', enabled: true, seen, members })

describe('receiptView', () => {
  test('sent, delivered and seen in a DM', () => {
    expect(receiptView({ id: 'm2' }, receipts([member('ada', null, null)]))?.status).toBe('sent')
    expect(receiptView({ id: 'm2' }, receipts([member('ada', 'm2', null)]))?.status).toBe('delivered')
    expect(receiptView({ id: 'm2' }, receipts([member('ada', 'm3', null)]))?.status).toBe('delivered')
    expect(receiptView({ id: 'm2' }, receipts([member('ada', 'm1', 'm2')]))?.status).toBe('seen')
    expect(receiptView({ id: 'm3' }, receipts([member('ada', 'm2', 'm2')]))?.status).toBe('sent')
  })

  test('sending, failed and no receipts', () => {
    expect(receiptView({ id: 'tmp', sendState: 'sending' }, receipts([member('ada', null, null)]))?.status).toBe('sending')
    expect(receiptView({ id: 'tmp', sendState: 'failed' }, receipts([member('ada', null, null)]))).toBeNull()
    expect(receiptView({ id: 'm1' }, { conversation_id: 'c', enabled: false, seen: true, members: [] })).toBeNull()
    expect(receiptView({ id: 'm1' }, undefined)).toBeNull()
  })

  test('a group is seen when every member saw it, delivered when every member got it', () => {
    const group = receipts([member('ada', 'm1', 'm1'), member('bob', 'm1', null), member('cy', null, null)])
    expect(receiptView({ id: 'm1' }, group)).toEqual({ status: 'sent', seenBy: [{ userId: 'ada', at: 2 }], total: 3 })
    const delivered = receipts([member('ada', 'm1', 'm1'), member('bob', 'm1', null)])
    expect(receiptView({ id: 'm1' }, delivered)?.status).toBe('delivered')
    const seen = receipts([member('ada', null, 'm1'), member('bob', null, 'm2')])
    expect(receiptView({ id: 'm1' }, seen)?.status).toBe('seen')
  })

  test('a viewer with receipts off sees no Seen', () => {
    expect(receiptView({ id: 'm1' }, receipts([member('ada', 'm1', 'm1')], false))?.status).toBe('delivered')
  })
})

describe('applyReceiptSignal', () => {
  const signal = (receipt: ReceiptRecord, conversation_id = 'c') => ({ type: 'receipt' as const, conversation_id, receipt })

  test('moves positions forward only', () => {
    const before = receipts([member('ada', 'm2', 'm2')])
    const after = applyReceiptSignal(before, signal(member('ada', 'm1', 'm1')))
    expect(after?.members[0]).toMatchObject({ delivered_message_id: 'm2', seen_message_id: 'm2' })
    const newer = applyReceiptSignal(before, signal(member('ada', 'm3', 'm3')))
    expect(newer?.members[0]).toMatchObject({ delivered_message_id: 'm3', seen_message_id: 'm3' })
  })

  test('adds a new member, ignores another conversation, and a hidden seen clears it', () => {
    const before = receipts([member('ada', 'm1', 'm1')])
    expect(applyReceiptSignal(before, signal(member('bob', 'm1', null)))?.members).toHaveLength(2)
    expect(applyReceiptSignal(before, signal(member('ada', 'm5', 'm5'), 'other'))).toBe(before)
    expect(applyReceiptSignal(before, signal(member('ada', 'm2', null)))?.members[0].seen_message_id).toBeNull()
    expect(applyReceiptSignal(undefined, signal(member('ada', 'm2', null)))).toBeUndefined()
  })

  test('isReceiptSignal', () => {
    expect(isReceiptSignal(signal(member('ada', null, null)))).toBe(true)
    expect(isReceiptSignal({ type: 'typing' })).toBe(false)
    expect(isReceiptSignal(null)).toBe(false)
  })
})

test('latestOwnMessageId: only the latest own message, also when others wrote after it', () => {
  const mine = (message: { mine: boolean }) => message.mine
  expect(latestOwnMessageId([{ id: '1', mine: true }, { id: '2', mine: true }, { id: '3', mine: false }, { id: '4', mine: true }], mine)).toBe('4')
  expect(latestOwnMessageId([{ id: '1', mine: true }, { id: '2', mine: true }, { id: '3', mine: false }], mine)).toBe('2')
  expect(latestOwnMessageId([{ id: '1', mine: false }], mine)).toBeNull()
  expect(latestOwnMessageId([], mine)).toBeNull()
})

test('receiptText', () => {
  const name = (id: string) => id.toUpperCase()
  const time = (at: number) => `t${at}`
  expect(receiptText({ status: 'seen', seenBy: [{ userId: 'ada', at: 5 }], total: 1 }, name, time)).toBe('Seen t5')
  expect(receiptText({ status: 'delivered', seenBy: [], total: 1 }, name, time)).toBe('Delivered')
  expect(receiptText({ status: 'sent', seenBy: [{ userId: 'ada', at: 5 }], total: 3 }, name, time)).toBe('Sent. Seen by 1 of 3: ADA t5')
  expect(receiptText({ status: 'seen', seenBy: [{ userId: 'ada', at: 5 }, { userId: 'bob', at: null }], total: 2 }, name, time)).toBe(
    'Seen by everyone: ADA t5, BOB',
  )
})
