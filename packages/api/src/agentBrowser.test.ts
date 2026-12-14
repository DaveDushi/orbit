import { describe, expect, test } from 'bun:test'
import { browserFrameOf, browserSite, frameIsFor, frameView, usedBrowser } from './agentBrowser'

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
    expect(browserSite('not a url')).toBe('')
    expect(browserSite('chrome-error://chromewebdata/')).toBe('')
    expect(usedBrowser([{ tool: 'search_tasks' }, { tool: 'browser_click' }])).toBe(true)
    expect(usedBrowser([{ tool: 'search_tasks' }])).toBe(false)
  })
})

describe('what the preview shows', () => {
  const frame = (more: Record<string, unknown>) => browserFrameOf({ type: 'frame', conversation_id: 'c1', ...more })!
  test("WebView2's error page is a page that could not load, never chromewebdata", () => {
    expect(frameView(frame({ url: 'chrome-error://chromewebdata/', title: 'etm.easytomanage.com' }))).toEqual({ site: '', title: 'Page could not load', failedLoad: true })
    expect(frameView(frame({ url: 'https://etm.easytomanage.com/', title: 'Page could not load' }))).toEqual({ site: 'etm.easytomanage.com', title: 'Page could not load', failedLoad: true })
  })
  test('a loaded page shows its title, else its site', () => {
    expect(frameView(frame({ url: 'https://www.example.com/a', title: ' Example ' }))).toEqual({ site: 'example.com', title: 'Example', failedLoad: false })
    expect(frameView(frame({ url: 'https://example.com/', title: '' })).title).toBe('example.com')
    expect(frameView(frame({ url: '', title: '' })).title).toBe('Browser')
  })
})

