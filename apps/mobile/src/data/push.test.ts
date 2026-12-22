import { describe, expect, test } from 'bun:test'

import { appPathOf, clearedOf, isEmptyNotice, isOpenOnScreen, MAX_READ_TAGS, notificationUrl, notificationUserId, pushTarget, shouldRegister, shownOf, shownOnScreen, tagsToCheck, thisDeviceState, withTags, workspaceOf } from './push'

describe('appPathOf', () => {
  test('a chat notification opens its conversation, or the thread of a reply', () => {
    expect(appPathOf('/chat/0193a')).toBe('/chat/0193a')
    expect(appPathOf('/chat/0193a?thread=0193b')).toBe('/chat/thread/0193b')
  })

  test('a new huddle opens its conversation with the Join card', () => {
    expect(appPathOf('/chat/0193a?workspace=0193w&huddle=join')).toBe('/chat/0193a?huddle=join')
    expect(appPathOf('/chat/0193a?workspace=0193w&huddle=other')).toBe('/chat/0193a')
    // the banner of a huddle shows also while its conversation is open
    expect(isOpenOnScreen('/chat/0193a?workspace=0193w&huddle=join', '/chat/0193a')).toBe(false)
  })

  test('inbox and test notifications open their screens', () => {
    expect(appPathOf('/activity')).toBe('/activity')
    expect(appPathOf('/profile/notifications')).toBe('/settings/notifications')
  })

  test('anything else, or no url, opens Home', () => {
    expect(appPathOf('/settings/agentic')).toBe('/')
    expect(workspaceOf('/mail/t/0193c?workspace=w-9')).toBe('w-9')
    expect(appPathOf('https://evil.example/chat/1')).toBe('/')
    expect(appPathOf('/chat/../settings')).toBe('/')
    expect(appPathOf(undefined)).toBe('/')
  })

  test('a mail push opens its thread; another mail path its folder', () => {
    expect(appPathOf('/mail/t/0193b?workspace=w1')).toBe('/mail/0193b')
    expect(appPathOf('/mail/m1/spam/t/0193c')).toBe('/mail/0193c')
    expect(appPathOf('/mail/archive')).toBe('/mail?tab=archive')
    expect(appPathOf('/mail')).toBe('/mail')
  })
})

describe('this iPhone', () => {
  test('on only when iOS allows it and the person did not turn it off here', () => {
    expect(thisDeviceState({ ios: true, granted: true, canAskAgain: true, off: false })).toBe('on')
    expect(thisDeviceState({ ios: true, granted: true, canAskAgain: true, off: true })).toBe('off')
    expect(thisDeviceState({ ios: true, granted: false, canAskAgain: true, off: false })).toBe('off')
    expect(thisDeviceState({ ios: true, granted: false, canAskAgain: false, off: false })).toBe('blocked')
    expect(thisDeviceState({ ios: false, granted: true, canAskAgain: true, off: false })).toBe('unsupported')
  })

  test('a phone turned off here does not register again on the next start', () => {
    expect(shouldRegister({ off: true, granted: true, canAskAgain: true })).toBe(false)
    expect(shouldRegister({ off: false, granted: true, canAskAgain: false })).toBe(true)
    expect(shouldRegister({ off: false, granted: false, canAskAgain: true })).toBe(true)
    expect(shouldRegister({ off: false, granted: false, canAskAgain: false })).toBe(false)
  })
})

describe('notificationUrl', () => {
  test('a tap reads the url from the data, else from the APNs payload of the push', () => {
    // expo-notifications: `data` is the payload's `body` object (null when the server sent none)
    expect(notificationUrl({ url: '/chat/1' }, { type: 'push', payload: { url: '/activity' } })).toBe('/chat/1')
    expect(notificationUrl(null, { type: 'push', payload: { aps: {}, url: '/chat/1', tag: 'chat:1' } })).toBe('/chat/1')
    expect(appPathOf(notificationUrl(undefined, { type: 'push', payload: { url: '/chat/1?thread=2' } }))).toBe('/chat/thread/2')
    expect(notificationUrl(null, { type: 'timeInterval', payload: { url: '/chat/1' } })).toBeUndefined()
    expect(notificationUrl(null, null)).toBeUndefined()
  })
})

describe('workspaceOf and isOpenOnScreen', () => {
  test('a push names its workspace, and its banner hides only for the conversation or thread on screen', () => {
    expect(workspaceOf('/chat/1?thread=2&workspace=w-9')).toBe('w-9')
    expect(workspaceOf('/activity?workspace=w-9')).toBe('w-9')
    expect(workspaceOf('/chat/1')).toBeNull()
    expect(workspaceOf('/chat/1?workspace=../x')).toBeNull()
    expect(workspaceOf(undefined)).toBeNull()
    // The workspace does not change the screen it opens.
    expect(appPathOf('/chat/1?workspace=w')).toBe('/chat/1')
    expect(isOpenOnScreen('/chat/1?workspace=w', '/chat/1')).toBe(true)
    expect(isOpenOnScreen('/chat/1?thread=2&workspace=w', '/chat/thread/2')).toBe(true)
    expect(isOpenOnScreen('/chat/1?thread=2&workspace=w', '/chat/1')).toBe(false)
    expect(isOpenOnScreen('/chat/1', '/chat/3')).toBe(false)
    expect(isOpenOnScreen('/activity', '/activity')).toBe(false)
    expect(isOpenOnScreen('/chat/1', null)).toBe(false)
  })
})

describe('accounts', () => {
  test('reads the user a notification is for from body, then from the payload', () => {
    expect(notificationUserId({ url: '/chat/1', user_id: 'u1' }, null)).toBe('u1')
    expect(notificationUserId({}, { type: 'push', payload: { url: '/chat/1', user_id: 'u2' } })).toBe('u2')
    expect(notificationUserId({ url: '/activity' }, { type: 'push', payload: {} })).toBeNull()
    expect(notificationUserId({ user_id: 7 }, null)).toBeNull()
  })

  test('opens here, switches to the account it is for, or drops a push for no account on this phone', () => {
    const accounts = [{ userId: 'a' }, { userId: 'b' }]
    expect(pushTarget('a', 'a', accounts, false)).toEqual({ kind: 'here' })
    // a server that sends no user: the open account, as before accounts
    expect(pushTarget(null, 'a', accounts, false)).toEqual({ kind: 'here' })
    expect(pushTarget('b', 'a', accounts, false)).toEqual({ kind: 'switch', index: 1 })
    // signed out of that account on this phone: never shown in another
    expect(pushTarget('c', 'a', accounts, false)).toEqual({ kind: 'drop' })
    // the switch ended in another account (its session ended): dropped, not opened there
    expect(pushTarget('b', 'a', accounts, true)).toEqual({ kind: 'drop' })
  })
})

describe('isEmptyNotice', () => {
  test('a badge-only push has no title and no text: it never shows in the open app', () => {
    expect(isEmptyNotice({ title: null, body: null })).toBe(true)
    expect(isEmptyNotice({ title: ' ', body: '' })).toBe(true)
    expect(isEmptyNotice({ title: 'Donna', body: 'Done' })).toBe(false)
    expect(isEmptyNotice({ title: '', body: 'Done' })).toBe(false)
  })
})

describe('clearing read notifications', () => {
  const remote = (identifier: string, body: Record<string, unknown> | null, payload: Record<string, unknown> = {}) => ({
    request: { identifier, content: { data: body }, trigger: { type: 'push', payload } },
  })
  const shown = [
    shownOf(remote('a', { tag: 'chat:c1', user_id: 'u1' })),
    shownOf(remote('b', { tag: 'chat:c1', user_id: 'u1' })),
    shownOf(remote('c', { tag: 'chat:c1:r1', user_id: 'u1' })),
    shownOf(remote('d', { tag: 'huddle:c1', user_id: 'u1' })),
    shownOf(remote('e', { tag: 'mail:t 1', user_id: 'u1' })),
    // another account's on this phone
    shownOf(remote('f', { tag: 'chat:c1', user_id: 'u2' })),
    // an older server: the tag at the top level only, no user
    shownOf(remote('g', null, { tag: 'inbox:n1' })),
    // a local notification without a tag
    shownOf({ request: { identifier: 'h', content: { data: {} }, trigger: null } }),
  ]

  test('a notification gives its tag and user, from the body or the payload', () => {
    expect(shown[0]).toEqual({ identifier: 'a', tag: 'chat:c1', userId: 'u1' })
    expect(shown[6]).toEqual({ identifier: 'g', tag: 'inbox:n1', userId: null })
    expect(shown[7]).toEqual({ identifier: 'h', tag: null, userId: null })
  })

  test('the server is asked about the open account’s tags, each once', () => {
    expect(tagsToCheck(shown, 'u1')).toEqual(['chat:c1', 'chat:c1:r1', 'huddle:c1', 'mail:t 1', 'inbox:n1'])
    expect(tagsToCheck(shown, 'u2')).toEqual(['chat:c1', 'inbox:n1'])
    const many = Array.from({ length: 50 }, (_, n) => ({ identifier: `${n}`, tag: `inbox:${n}`, userId: 'u1' }))
    expect(tagsToCheck(many, 'u1')).toHaveLength(MAX_READ_TAGS)
  })

  test('read tags remove every notification with them, of that account only', () => {
    expect(withTags(shown, ['chat:c1', 'inbox:n1'], 'u1')).toEqual(['a', 'b', 'g'])
    expect(withTags(shown, ['chat:c1'], 'u2')).toEqual(['f'])
    expect(withTags(shown, [], 'u1')).toEqual([])
  })

  test('an open conversation, thread or mail thread removes its notifications', () => {
    // the conversation's messages and its huddle, not its threads
    expect(shownOnScreen(shown, '/chat/c1', 'u1')).toEqual(['a', 'b', 'd'])
    expect(shownOnScreen(shown, '/chat/thread/r1', 'u1')).toEqual(['c'])
    expect(shownOnScreen(shown, '/mail/t%201', 'u1')).toEqual(['e'])
    expect(shownOnScreen(shown, '/chat', 'u1')).toEqual([])
    expect(shownOnScreen(shown, '/chat/unreads', 'u1')).toEqual([])
    expect(shownOnScreen(shown, null, 'u1')).toEqual([])
  })

  test('the background push names an account and its read tags', () => {
    expect(clearedOf({ cleared: ['chat:c1', 3, ''], user_id: 'u1' })).toEqual({ userId: 'u1', tags: ['chat:c1'] })
    expect(clearedOf({ url: '/chat/c1', user_id: 'u1' })).toBeNull()
    expect(clearedOf({ cleared: ['chat:c1'] })).toBeNull()
    expect(clearedOf(null)).toBeNull()
  })
})
