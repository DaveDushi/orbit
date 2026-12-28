import { expect, test } from 'bun:test'

import { hostOf, isPasskeyCancel, passkeyHosts, passkeysWorkOn, publicKeyOf } from './passkey-host'

const domains = ['applinks:orbit-app.example.com', 'webcredentials:Orbit-App.example.com', 'webcredentials:dev.example.com?mode=developer']

test('passkeys only on a server at a webcredentials domain of the app', () => {
  expect(passkeyHosts(domains)).toEqual(['orbit-app.example.com', 'dev.example.com'])
  expect(passkeysWorkOn('https://orbit-app.example.com', domains)).toBe(true)
  expect(passkeysWorkOn('HTTPS://ORBIT-APP.example.com:443/', domains)).toBe(true)
  // the web host behind a login gate has passkeys of its own, which the app cannot use
  expect(passkeysWorkOn('https://orbit.example.com', domains)).toBe(false)
  expect(passkeysWorkOn('https://orbit-app.example.com.evil.test', domains)).toBe(false)
  expect(passkeysWorkOn('', domains)).toBe(false)
  expect(passkeysWorkOn('https://orbit-app.example.com', undefined)).toBe(false)
  expect(hostOf(' orbit-app.example.com/path?x#y ')).toBe('orbit-app.example.com')
})

test('a closed passkey sheet is no error', () => {
  expect(isPasskeyCancel(Object.assign(new Error('User cancelled the passkey interaction'), { code: 'ERR_USER_CANCELLED' }))).toBe(true)
  expect(isPasskeyCancel(new Error('The passkey request failed'))).toBe(false)
  expect(isPasskeyCancel('cancel')).toBe(false)
})

test('the publicKey of the server options', () => {
  expect(publicKeyOf<{ challenge: string }>({ publicKey: { challenge: 'c' } })).toEqual({ challenge: 'c' })
  expect(() => publicKeyOf({})).toThrow()
})
