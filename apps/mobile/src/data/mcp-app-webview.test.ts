import { expect, test } from 'bun:test'

import { absoluteFrameUrl, deliverScript, MAX_PAGE_MESSAGE, mayLoad, PAGE_SCRIPT, pageMessage } from './mcp-app-webview'

const FRAME = 'https://orbit.test/api/v1/workspaces/w/mcp-apps/v/frame'

test('the frame URL is absolute on the session server, and only an API path', () => {
  expect(absoluteFrameUrl('https://orbit.test', '/api/v1/workspaces/w/mcp-apps/v/frame')).toBe(FRAME)
  expect(absoluteFrameUrl('https://orbit.test/', '/api/v1/workspaces/w/mcp-apps/v/frame')).toBe(FRAME)
  expect(absoluteFrameUrl('https://orbit.test', '//evil.test/api/x')).toBeNull()
  expect(absoluteFrameUrl('https://orbit.test', 'https://evil.test/api/x')).toBeNull()
  expect(absoluteFrameUrl('not a url', '/api/x')).toBeNull()
})

test('the page loads the frame URL once and never navigates', () => {
  expect(mayLoad({ url: FRAME, isTopFrame: true }, FRAME, false)).toBe(true)
  // a reload, `location = …`, a link or window.open after the first load
  expect(mayLoad({ url: FRAME, isTopFrame: true }, FRAME, true)).toBe(false)
  expect(mayLoad({ url: 'https://evil.test/', isTopFrame: true }, FRAME, true)).toBe(false)
  expect(mayLoad({ url: 'https://evil.test/', isTopFrame: true }, FRAME, false)).toBe(false)
  // no isTopFrame: treated as the page
  expect(mayLoad({ url: 'https://evil.test/' }, FRAME, false)).toBe(false)
})

test('frames inside the app load https and about: documents only, never another scheme', () => {
  expect(mayLoad({ url: 'https://maps.example.com/embed', isTopFrame: false }, FRAME, true)).toBe(true)
  expect(mayLoad({ url: 'about:blank', isTopFrame: false }, FRAME, true)).toBe(true)
  for (const url of ['tel:123', 'mailto:a@b.c', 'orbit://chat/x', 'http://plain.test/', 'javascript:alert(1)', 'data:text/html,x']) {
    expect(mayLoad({ url, isTopFrame: false }, FRAME, true)).toBe(false)
  }
})

test('only messages from the app document count, as JSON, within the size limit', () => {
  const message = { jsonrpc: '2.0', id: 1, method: 'ping' }
  expect(pageMessage({ data: JSON.stringify(message), url: FRAME }, FRAME)).toEqual(message)
  // a frame inside the app
  expect(pageMessage({ data: JSON.stringify(message), url: 'https://maps.example.com/embed' }, FRAME)).toBeNull()
  expect(pageMessage({ data: JSON.stringify(message) }, FRAME)).toBeNull()
  expect(pageMessage({ data: '{not json', url: FRAME }, FRAME)).toBeNull()
  expect(pageMessage({ data: 42, url: FRAME }, FRAME)).toBeNull()
  expect(pageMessage({ data: `"${'x'.repeat(MAX_PAGE_MESSAGE)}"`, url: FRAME }, FRAME)).toBeNull()
})

/** A page with the script installed: what reached the native side, and what the app's own listener saw. */
function page(top = true) {
  const native: string[] = []
  const seen: { data: unknown; fromParent: boolean }[] = []
  const window = new EventTarget() as EventTarget & Record<string, unknown>
  window.top = top ? window : {}
  window.webkit = { messageHandlers: { ReactNativeWebView: { postMessage: (text: string) => native.push(text) } } }
  // `new MessageEvent` takes no plain object as `source` here, so the test's event class carries it as given
  class PageMessageEvent extends Event {
    data: unknown
    source: unknown
    constructor(type: string, init: { data?: unknown; source?: unknown }) {
      super(type)
      this.data = init.data
      this.source = init.source ?? null
    }
  }
  new Function('window', 'MessageEvent', PAGE_SCRIPT)(window, PageMessageEvent)
  // the app, as the SDK listens: from its parent, which is the page itself in a WebView
  window.addEventListener('message', (event) => seen.push({ data: (event as PageMessageEvent).data, fromParent: (event as PageMessageEvent).source === window }))
  const post = (data: unknown, source: unknown) => window.dispatchEvent(new PageMessageEvent('message', { data, source }))
  const deliver = (message: unknown) => new Function('window', 'MessageEvent', deliverScript(message))(window, PageMessageEvent)
  return { window, native, seen, post, deliver }
}

test("the app's own window.parent.postMessage goes to the host, not back to the app", () => {
  const { window, native, seen, post } = page()
  post({ jsonrpc: '2.0', id: 1, method: 'ui/initialize' }, window)
  expect(native).toEqual([JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'ui/initialize' })])
  expect(seen).toEqual([])
})

test("the host's message reaches the app as one from its parent, and does not echo to the host", () => {
  const { native, seen, deliver } = page()
  deliver({ jsonrpc: '2.0', id: 1, result: { text: '</script> ' } })
  expect(seen).toEqual([{ data: { jsonrpc: '2.0', id: 1, result: { text: '</script> ' } }, fromParent: true }])
  expect(native).toEqual([])
})

test("a frame inside the app talks to the app only, never to the host", () => {
  const { native, seen, post } = page()
  const inner = {}
  post({ jsonrpc: '2.0', id: 2, method: 'tools/call' }, inner)
  expect(native).toEqual([])
  expect(seen).toEqual([{ data: { jsonrpc: '2.0', id: 2, method: 'tools/call' }, fromParent: false }])
})

test('the script does nothing in a frame inside the app', () => {
  const { window, native, seen, post } = page(false)
  post({ jsonrpc: '2.0', id: 1, method: 'ping' }, window)
  expect(native).toEqual([])
  expect(seen.length).toBe(1)
  expect(window.__orbitMcpHost).toBeUndefined()
})
