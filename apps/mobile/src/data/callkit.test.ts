import { describe, expect, test } from 'bun:test'

import { systemCallStatus, voipChange } from './callkit'

describe('voipChange', () => {
  test('registers the token while CallKit is on and notifications are not turned off', () => {
    expect(voipChange({ enabled: true, off: false, token: 'a1', remembered: null })).toEqual({ register: 'a1', unregister: null })
    expect(voipChange({ enabled: true, off: false, token: 'a1', remembered: 'a1' })).toEqual({ register: 'a1', unregister: null })
  })

  test('a new token replaces the one registered before', () => {
    expect(voipChange({ enabled: true, off: false, token: 'b2', remembered: 'a1' })).toEqual({ register: 'b2', unregister: 'a1' })
  })

  test('CallKit off (China) or notifications turned off removes the old token, so no VoIP push finds an app without CallKit', () => {
    expect(voipChange({ enabled: false, off: false, token: null, remembered: 'a1' })).toEqual({ register: null, unregister: 'a1' })
    expect(voipChange({ enabled: true, off: true, token: 'a1', remembered: 'a1' })).toEqual({ register: null, unregister: 'a1' })
  })

  test('no token yet: nothing to register, the remembered one goes only when it is not the current one', () => {
    expect(voipChange({ enabled: true, off: false, token: null, remembered: null })).toEqual({ register: null, unregister: null })
  })
})

describe('systemCallStatus', () => {
  const call = { workspaceId: 'w', conversationId: 'c' }

  test('waits until the app joined the huddle of the answered call', () => {
    expect(systemCallStatus({ ...call, started: false }, null)).toBe('wait')
    expect(systemCallStatus({ ...call, started: false }, { workspaceId: 'w', conversationId: 'other' })).toBe('wait')
  })

  test('is in while the app is in that huddle', () => {
    expect(systemCallStatus({ ...call, started: false }, call)).toBe('in')
    expect(systemCallStatus({ ...call, started: true }, call)).toBe('in')
  })

  test('is over once the app left it or went to another huddle', () => {
    expect(systemCallStatus({ ...call, started: true }, null)).toBe('over')
    expect(systemCallStatus({ ...call, started: true }, { workspaceId: 'x', conversationId: 'c' })).toBe('over')
  })
})
