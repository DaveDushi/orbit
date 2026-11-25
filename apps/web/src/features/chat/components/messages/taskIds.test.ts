import { expect, test } from 'bun:test'
import { extractLinkUrls, standaloneLinkUrls } from './messageText'
import { linkTaskIds } from './taskIds'

const KEYS = ['ENG', 'OPS_2']

test('an identifier shares the link cards with the URL of its task', () => {
  const origin = 'https://orbit.test'
  const body = linkTaskIds('eng-12, https://orbit.test/tasks/ENG-12 and "ENG-13"', KEYS, origin)
  expect(extractLinkUrls(body)).toEqual(['https://orbit.test/tasks/ENG-12', 'https://orbit.test/tasks/ENG-13'])
  expect(standaloneLinkUrls(linkTaskIds('look\nENG-12\nENG-13 too', KEYS, origin))).toEqual(['https://orbit.test/tasks/ENG-12'])
  expect(linkTaskIds('no ids here', KEYS, origin)).toBe('no ids here')
})

test('a backslash before an identifier gives no card', () => {
  const origin = 'https://orbit.test'
  expect(linkTaskIds('\\ENG-1', KEYS, origin)).toBe('\\ENG-1')
  expect(extractLinkUrls(linkTaskIds('\\ENG-1 and ENG-2', KEYS, origin))).toEqual(['https://orbit.test/tasks/ENG-2'])
})
