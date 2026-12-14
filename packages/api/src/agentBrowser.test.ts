import { describe, expect, test } from 'bun:test'
import { browserFrameOf, browserSite, frameIsFor, usedBrowser } from './agentBrowser'

describe('agent browser frames', () => {
  test('only frames and ends are for the apps; commands are for the desktop app', () => {
    expect(browserFrameOf({ type: 'command', conversation_id: 'c1', tool: 'browser_open' })).toBeNull()
    expect(browserFrameOf(null)).toBeNull()
    expect(browserFrameOf({ type: 'frame' })).toBeNull()
    const frame = browserFrameOf({ type: 'frame', conversation_id: 'c1', url: 'https://www.example.com/a', image: 'data:image/jpeg;base64,AA' })
    expect(frame).toMatchObject({ type: 'frame', conversation_id: 'c1', root_message_id: '', step: '', status: 'ok' })
  })

  test('a frame belongs to the run of its conversation and thread', () => {
    const frame = browserFrameOf({ type: 'frame', conversation_id: 'c1', root_message_id: 'r1' })!
    expect(frameIsFor(frame, 'c1', 'r1')).toBe(true)
    expect(frameIsFor(frame, 'c1', null)).toBe(false)
    expect(frameIsFor(frame, 'c2', 'r1')).toBe(false)
    const dm = browserFrameOf({ type: 'frame', conversation_id: 'c1', root_message_id: '' })!
    expect(frameIsFor(dm, 'c1', null)).toBe(true)
    expect(frameIsFor(dm, 'c1', undefined)).toBe(true)
  })

  test('sites and browser steps', () => {
    expect(browserSite('https://www.example.com/a?b')).toBe('example.com')
    expect(browserSite('not a url')).toBe('not a url')
    expect(usedBrowser([{ tool: 'search_tasks' }, { tool: 'browser_click' }])).toBe(true)
    expect(usedBrowser([{ tool: 'search_tasks' }])).toBe(false)
  })
})
