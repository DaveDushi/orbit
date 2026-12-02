import { expect, test } from 'bun:test'

import { presenceFromHello, presenceOf, withPresenceSignal } from './chat-presence'

const now = Date.parse('2026-12-02T12:00:00.000Z')

test('the hello list holds who shows as online, idle or do not disturb; the rest are offline', () => {
  const map = presenceFromHello([
    { user_id: 'u1', status: 'online', emoji: null, text: null, expires_at: null },
    { user_id: 'u2', status: 'dnd', emoji: '🍜', text: 'Lunch', expires_at: '2026-12-02T13:00:00.000Z' },
    { user_id: 'u3', status: 'offline' },
    { status: 'online' },
    'garbage',
  ])
  expect([...map.keys()]).toEqual(['u1', 'u2'])
  expect(presenceOf(map, 'u1', now)).toEqual({ status: 'online', emoji: null, text: null })
  expect(presenceOf(map, 'u2', now)).toEqual({ status: 'dnd', emoji: '🍜', text: 'Lunch' })
  expect(presenceOf(map, 'u3', now).status).toBe('offline')
  expect(presenceOf(map, null, now).status).toBe('offline')
  expect(presenceFromHello(undefined).size).toBe(0)
})

test('a signal changes one member; offline takes them out; other signals keep the same map', () => {
  const start = presenceFromHello([{ user_id: 'u1', status: 'online' }])
  const idle = withPresenceSignal(start, { type: 'presence', user_id: 'u1', status: 'idle', emoji: null, text: null, expires_at: null })
  expect(presenceOf(idle, 'u1', now).status).toBe('idle')
  expect(presenceOf(start, 'u1', now).status).toBe('online')
  const joined = withPresenceSignal(idle, { type: 'presence', user_id: 'u2', status: 'online' })
  expect(presenceOf(joined, 'u2', now).status).toBe('online')
  const left = withPresenceSignal(joined, { type: 'presence', user_id: 'u1', status: 'offline' })
  expect(presenceOf(left, 'u1', now).status).toBe('offline')
  // nothing to change: the same map, so nobody renders again
  expect(withPresenceSignal(left, { type: 'presence', user_id: 'u9', status: 'offline' })).toBe(left)
  expect(withPresenceSignal(left, { type: 'self' })).toBe(left)
  expect(withPresenceSignal(left, null)).toBe(left)
})

test('a custom status ends at its time; the presence stays', () => {
  const map = presenceFromHello([{ user_id: 'u1', status: 'idle', emoji: '🌴', text: 'Away', expires_at: '2026-12-02T12:00:00.000Z' }])
  expect(presenceOf(map, 'u1', now)).toEqual({ status: 'idle', emoji: null, text: null })
  expect(presenceOf(map, 'u1', now - 1)).toEqual({ status: 'idle', emoji: '🌴', text: 'Away' })
})
