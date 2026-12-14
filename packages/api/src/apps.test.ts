import { describe, expect, test } from 'bun:test'

import { appHost, openPlan } from './apps'

test('the app host: host and port, no www., ASCII, only http(s)', () => {
  expect(appHost('https://app.example.com/a/b?c=1#d')).toBe('app.example.com')
  expect(appHost('https://www.example.com')).toBe('example.com')
  expect(appHost('http://localhost:3000/x')).toBe('localhost:3000')
  expect(appHost('https://example.com:443/')).toBe('example.com')
  expect(appHost('https://user:secret@app.example.com/')).toBe('app.example.com')
  expect(appHost('https://bücher.example/')).toBe('xn--bcher-kva.example')
  expect(appHost('https://[::1]:8080/')).toBe('[::1]:8080')
  expect(appHost('javascript:alert(1)')).toBeNull()
  expect(appHost('not a url')).toBeNull()
  expect(appHost('')).toBeNull()
})

describe('how an app or bookmark opens', () => {
  test('the desktop app opens everything in its browser panel', () => {
    expect(openPlan({ open_mode: 'embed', frame: 'blocked' }, true)).toBe('desktop')
    expect(openPlan({ open_mode: 'new_tab' }, true)).toBe('desktop')
  })
  test('a browser frames what may be framed, else a new tab', () => {
    expect(openPlan({ open_mode: 'embed', frame: 'allowed' }, false)).toBe('frame')
    expect(openPlan({ open_mode: 'embed', frame: 'unknown' }, false)).toBe('frame')
    expect(openPlan({ open_mode: 'embed' }, false)).toBe('frame')
    expect(openPlan({ frame: 'blocked' }, false)).toBe('blocked')
    expect(openPlan({ open_mode: 'new_tab', frame: 'allowed' }, false)).toBe('tab')
  })
})
