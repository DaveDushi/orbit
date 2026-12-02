import { expect, test } from 'bun:test'

import { appHost } from './apps'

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
