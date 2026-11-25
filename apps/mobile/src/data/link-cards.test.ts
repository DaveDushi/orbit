import { expect, test } from 'bun:test'

import { extractLinkUrls, linkCards, linkTaskIds, orbitLinkTarget } from './link-cards'
import { markTaskIds, splitTaskIds } from './task-links'

const origin = 'https://orbit.test'

test('card URLs skip code and angle brackets, drop trailing punctuation, and stop at three', () => {
  expect(extractLinkUrls('see https://a.test/x. and `https://code.test` and <https://quiet.test>')).toEqual(['https://a.test/x'])
  expect(extractLinkUrls('https://a.test https://b.test https://a.test https://c.test https://d.test')).toEqual(['https://a.test', 'https://b.test', 'https://c.test'])
})

test('typed task identifiers become task URLs, not escaped ones or other words', () => {
  expect(linkTaskIds('fix eng-12 now, not \\ENG-13 or UTF-8', ['ENG'], origin)).toBe('fix https://orbit.test/tasks/ENG-12 now, not \\ENG-13 or UTF-8')
  expect(extractLinkUrls(linkTaskIds('ENG-12', ['ENG'], origin))).toEqual(['https://orbit.test/tasks/ENG-12'])
})

test('Orbit URLs of this server name a task, page or view; other URLs name nothing', () => {
  expect(orbitLinkTarget('https://orbit.test/tasks/ENG-12', origin)).toEqual({ kind: 'task', id: 'ENG-12' })
  expect(orbitLinkTarget('https://orbit.test/views/v1/ENG-3', origin)).toEqual({ kind: 'task', id: 'ENG-3' })
  expect(orbitLinkTarget('https://orbit.test/docs/p1', origin)).toEqual({ kind: 'page', id: 'p1' })
  expect(orbitLinkTarget('https://orbit.test/views/v1', origin)).toEqual({ kind: 'view', id: 'v1' })
  expect(orbitLinkTarget('https://orbit.test/docs/trash', origin)).toBeNull()
  expect(orbitLinkTarget('https://other.test/tasks/ENG-12', origin)).toBeNull()
})

test('cards: tasks, pages and other sites; no card for a view or another page of this server', () => {
  expect(linkCards('ENG-1 https://orbit.test/docs/p1 https://a.test/x', ['ENG'], origin, false)).toEqual([
    { url: 'https://orbit.test/tasks/ENG-1', target: { kind: 'task', id: 'ENG-1' } },
    { url: 'https://orbit.test/docs/p1', target: { kind: 'page', id: 'p1' } },
    { url: 'https://a.test/x', target: null },
  ])
  expect(linkCards('https://orbit.test/views/v1 https://orbit.test/settings', ['ENG'], origin, false)).toEqual([])
  // a guest sees no tasks or pages: only other sites
  expect(linkCards('ENG-1 https://orbit.test/docs/p1 https://a.test/x', ['ENG'], origin, true)).toEqual([{ url: 'https://a.test/x', target: null }])
})

test('a key of a project the reader cannot see stays plain text and gets no card, typed or as a URL', () => {
  // the reader sees ENG only; SEC is a project hidden from them
  const body = 'ENG-1 and SEC-9, also https://orbit.test/tasks/SEC-9 and https://orbit.test/views/v1/sec-9'
  expect(splitTaskIds(markTaskIds(body, ['ENG']))).toEqual([
    { text: 'ENG-1', task: true },
    { text: ' and SEC-9, also https://orbit.test/tasks/SEC-9 and https://orbit.test/views/v1/sec-9', task: false },
  ])
  expect(linkCards(body, ['ENG'], origin, false)).toEqual([{ url: 'https://orbit.test/tasks/ENG-1', target: { kind: 'task', id: 'ENG-1' } }])
})
