import { describe, expect, test } from 'bun:test'

import { appRoute, linkTarget } from './app-links'

describe('appRoute', () => {
  test('web paths of the app areas open their screens', () => {
    expect(appRoute('/mail/t/01a28312-9666-760a-b5a6-a0124d0b366c')).toBe('/mail/01a28312-9666-760a-b5a6-a0124d0b366c')
    expect(appRoute('/chat/c1')).toBe('/chat/c1')
    expect(appRoute('/chat/c1/thread/m1')).toBe('/chat/thread/m1')
    expect(appRoute('/chat')).toBe('/chat')
    expect(appRoute('/chat/unreads')).toBe('/chat/unreads')
    expect(appRoute('/tasks/t1')).toBe('/tasks/t1')
    expect(appRoute('/tasks/ENG-12#comments')).toBe('/tasks/ENG-12')
    expect(appRoute('/views/v1/t1')).toBe('/tasks/t1')
    expect(appRoute('/views/v1')).toBe('/tasks/views/v1')
    expect(appRoute('/tasks/projects/p1/pulls')).toBe('/tasks/project/p1/pulls')
    expect(appRoute('/docs/d1')).toBe('/docs/d1')
    expect(appRoute('/docs/trash')).toBe('/docs/trash')
    expect(appRoute('/drive/f1')).toBe('/drive/f1')
    expect(appRoute('/drive')).toBe('/drive')
    expect(appRoute('/inbox')).toBe('/activity')
    expect(appRoute('/')).toBe('/')
  })

  test('a path the app has no screen for, or an unsafe one, is null', () => {
    expect(appRoute('/settings/agentic/workspace')).toBeNull()
    expect(appRoute('/docs/d1/form/v1')).toBeNull()
    expect(appRoute('/chat/../settings')).toBeNull()
    expect(appRoute('/mail/t/%E0%A4%A')).toBeNull()
    expect(appRoute('//evil.example/chat/1')).toBeNull()
    expect(appRoute('https://evil.example/chat/1')).toBeNull()
  })
})

describe('linkTarget', () => {
  const server = 'https://orbit.example.com'

  test('a link to this server opens its screen, or its web page when the app has none', () => {
    expect(linkTarget('/mail/t/th1', server)).toEqual({ kind: 'app', route: '/mail/th1' })
    expect(linkTarget('https://orbit.example.com/tasks/t1', server)).toEqual({ kind: 'app', route: '/tasks/t1' })
    expect(linkTarget('https://Orbit.Example.com', server)).toEqual({ kind: 'app', route: '/' })
    expect(linkTarget('/settings/agentic', server)).toEqual({ kind: 'web', url: 'https://orbit.example.com/settings/agentic' })
  })

  test('another server opens in the browser; another scheme is no link', () => {
    expect(linkTarget('https://orbit.example.com.evil.io/tasks/t1', server)).toEqual({ kind: 'web', url: 'https://orbit.example.com.evil.io/tasks/t1' })
    expect(linkTarget('https://example.org/x', server)).toEqual({ kind: 'web', url: 'https://example.org/x' })
    expect(linkTarget('//evil.example/x', server)).toBeNull()
    expect(linkTarget('javascript:alert(1)', server)).toBeNull()
    expect(linkTarget('data:text/html,x', server)).toBeNull()
  })
})
