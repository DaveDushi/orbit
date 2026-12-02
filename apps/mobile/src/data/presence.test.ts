import { expect, test } from 'bun:test'

import { presenceFromHello, withPresenceEvent } from './presence'

test('the hello list and presence frames set who shows as online; offline removes a member', () => {
  const hello = presenceFromHello([
    { user_id: 'ada', status: 'online', emoji: null },
    { user_id: 'donna', status: 'online' },
    { user_id: 'bob', status: 'dnd' },
    { user_id: 'odd', status: 'invisible' },
    'garbage',
  ])
  expect([...hello]).toEqual([
    ['ada', 'online'],
    ['donna', 'online'],
    ['bob', 'dnd'],
  ])
  // an agent out of usage goes offline, and comes back after a run that succeeds
  const limited = withPresenceEvent(hello, { type: 'presence', user_id: 'donna', status: 'offline' })
  expect(limited.has('donna')).toBe(false)
  expect(withPresenceEvent(limited, { type: 'presence', user_id: 'donna', status: 'online' }).get('donna')).toBe('online')
  expect(withPresenceEvent(hello, { type: 'presence', user_id: 'ada', status: 'idle' }).get('ada')).toBe('idle')
  // the own tabs' "read your status again" frame changes nothing
  expect(withPresenceEvent(hello, { type: 'self' })).toBe(hello)
  expect(presenceFromHello(undefined).size).toBe(0)
})
