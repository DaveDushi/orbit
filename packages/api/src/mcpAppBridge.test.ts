import { describe, expect, test } from 'bun:test'
import type { McpAppView } from './mcpApps'
import { BridgeError, clampHeight, createBridge, MAX_HEIGHT, openableUrl, PROTOCOL_VERSION, readMessage, type BridgeHost } from './mcpAppBridge'

const view: McpAppView = {
  id: 'v1',
  integration: { name: 'Demo' },
  tool: { name: 'show_counter', title: 'Demo counter' },
  input: { label: 'Hi' },
  result: { content: [{ type: 'text', text: 'The counter shows 0.' }], structuredContent: { count: 0 } },
  csp: { resourceDomains: ['https://cdn.example.com'] },
  permissions: {},
  prefers_border: true,
  frame_url: '/api/v1/workspaces/w/mcp-apps/v1/frame',
}

function setup(overrides: Partial<BridgeHost> = {}) {
  const sent: unknown[] = []
  const window = { postMessage: (message: unknown, origin: string) => sent.push({ message, origin }) }
  const calls: unknown[] = []
  const links: string[] = []
  const heights: number[] = []
  let theme: 'light' | 'dark' = 'dark'
  const bridge = createBridge(
    { contentWindow: window },
    {
      view,
      context: () => ({ theme }),
      callTool: async (name, args) => {
        calls.push({ name, args })
        return { content: [], structuredContent: { count: 1 } }
      },
      openLink: (url) => links.push(url),
      resize: (height) => heights.push(height),
      ...overrides,
    },
  )
  const fromApp = (data: unknown) => bridge.handle({ source: window, data })
  const messages = () => sent.map((item) => (item as { message: Record<string, unknown> }).message)
  const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
  return { bridge, window, sent, messages, calls, links, heights, fromApp, settle, setTheme: (next: 'light' | 'dark') => (theme = next) }
}

describe('readMessage', () => {
  test('takes JSON-RPC 2.0 requests, notifications and answers only', () => {
    expect(readMessage({ jsonrpc: '2.0', id: 1, method: 'ping' })).toMatchObject({ id: 1, method: 'ping' })
    expect(readMessage({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })).toMatchObject({ method: 'ui/notifications/initialized' })
    expect(readMessage({ jsonrpc: '2.0', id: 'a', result: {} })).toMatchObject({ id: 'a' })
    for (const bad of [null, 'text', [], { id: 1, method: 'ping' }, { jsonrpc: '1.0', id: 1, method: 'ping' }, { jsonrpc: '2.0' }, { jsonrpc: '2.0', id: {}, method: 'ping' }, { jsonrpc: '2.0', id: 1, method: '' }, { jsonrpc: '2.0', id: 1, method: 'x'.repeat(101) }, { jsonrpc: '2.0', id: 1, method: 'ping', params: [1] }]) {
      expect(readMessage(bad)).toBeNull()
    }
  })
})

describe('the bridge', () => {
  test('answers only its own frame: another window, a missing source or a forged origin is ignored', async () => {
    const { bridge, sent, settle } = setup()
    bridge.handle({ source: { postMessage: () => {} }, data: { jsonrpc: '2.0', id: 1, method: 'ping' } })
    bridge.handle({ source: null, data: { jsonrpc: '2.0', id: 2, method: 'ping' } })
    bridge.handle({ source: globalThis, data: { jsonrpc: '2.0', id: 3, method: 'ping' } })
    await settle()
    expect(sent).toHaveLength(0)
  })

  test('initializes with the spec version, the tool and the sandbox, and sends nothing before initialized', async () => {
    const { fromApp, messages, settle } = setup()
    fromApp({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: { protocolVersion: PROTOCOL_VERSION, appInfo: { name: 'a', version: '1' }, appCapabilities: {} } })
    await settle()
    const [init] = messages()
    expect(init).toMatchObject({
      jsonrpc: '2.0',
      id: 1,
      result: {
        protocolVersion: '2026-01-26',
        hostInfo: { name: 'Orbit' },
        hostCapabilities: { openLinks: {}, serverTools: {}, sandbox: { csp: { resourceDomains: ['https://cdn.example.com'] } } },
        hostContext: { theme: 'dark', displayMode: 'inline', platform: 'web', toolInfo: { tool: { name: 'show_counter' } } },
      },
    })
    expect(messages()).toHaveLength(1)
    // the iPhone app says so
    const phone = setup({ context: () => ({ theme: 'light', platform: 'mobile', touch: true, hover: false }) })
    phone.fromApp({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: {} })
    await phone.settle()
    expect(phone.messages()[0]).toMatchObject({ result: { hostContext: { platform: 'mobile', deviceCapabilities: { touch: true, hover: false } } } })
    fromApp({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    fromApp({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    expect(messages().slice(1)).toEqual([
      { jsonrpc: '2.0', method: 'ui/notifications/tool-input', params: { arguments: { label: 'Hi' } } },
      { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: view.result },
    ])
  })

  test('refuses tools/call before initialized, and passes it to Orbit after', async () => {
    const { fromApp, messages, calls, settle } = setup()
    fromApp({ jsonrpc: '2.0', id: 7, method: 'tools/call', params: { name: 'add_one', arguments: {} } })
    await settle()
    expect(messages()[0]).toMatchObject({ id: 7, error: { code: -32002 } })
    fromApp({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    fromApp({ jsonrpc: '2.0', id: 8, method: 'tools/call', params: { name: 'add_one', arguments: { n: 1 } } })
    fromApp({ jsonrpc: '2.0', id: 9, method: 'tools/call', params: { name: 42 } })
    fromApp({ jsonrpc: '2.0', id: 10, method: 'tools/call', params: { name: 'add_one', arguments: [1] } })
    await settle()
    expect(calls).toEqual([{ name: 'add_one', args: { n: 1 } }])
    expect(messages().find((message) => message.id === 8)).toMatchObject({ result: { structuredContent: { count: 1 } } })
    expect(messages().find((message) => message.id === 9)).toMatchObject({ error: { code: -32602 } })
    expect(messages().find((message) => message.id === 10)).toMatchObject({ error: { code: -32602 } })
  })

  test('a refused or declined call is a JSON-RPC error with its reason', async () => {
    const { fromApp, messages, settle } = setup({
      callTool: async () => {
        throw new BridgeError(-32000, 'The person declined this action.')
      },
    })
    fromApp({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    fromApp({ jsonrpc: '2.0', id: 'w', method: 'tools/call', params: { name: 'add_one' } })
    await settle()
    expect(messages().at(-1)).toEqual({ jsonrpc: '2.0', id: 'w', error: { code: -32000, message: 'The person declined this action.' } })
  })

  test('opens only http and https links, and clamps the height', async () => {
    const { fromApp, messages, links, heights, settle } = setup()
    fromApp({ jsonrpc: '2.0', id: 1, method: 'ui/open-link', params: { url: 'https://example.com/a' } })
    fromApp({ jsonrpc: '2.0', id: 2, method: 'ui/open-link', params: { url: 'javascript:alert(1)' } })
    fromApp({ jsonrpc: '2.0', id: 3, method: 'ui/open-link', params: { url: '/api/v1/me' } })
    fromApp({ jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { width: 10, height: 99999 } })
    fromApp({ jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: 'tall' } })
    await settle()
    expect(links).toEqual(['https://example.com/a'])
    expect(messages().filter((message) => 'error' in message).map((message) => message.id)).toEqual([2, 3])
    expect(heights).toEqual([MAX_HEIGHT])
  })

  test('answers unknown methods and unsupported host features with "method not found"', async () => {
    const { fromApp, messages, settle } = setup()
    for (const [id, method] of [[1, 'ui/message'], [2, 'ui/update-model-context'], [3, 'resources/read'], [4, 'sampling/createMessage']] as const) fromApp({ jsonrpc: '2.0', id, method, params: {} })
    await settle()
    expect(messages().map((message) => (message.error as { code: number }).code)).toEqual([-32601, -32601, -32601, -32601])
  })

  test('after detach (the frame navigated away) nothing is read or sent', async () => {
    const { bridge, fromApp, sent, settle } = setup()
    fromApp({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    const before = sent.length
    bridge.detach()
    fromApp({ jsonrpc: '2.0', id: 1, method: 'ping' })
    bridge.contextChanged()
    await settle()
    expect(sent).toHaveLength(before)
  })

  test('tells an initialized app about a new theme and its teardown', async () => {
    const { bridge, fromApp, messages, setTheme } = setup()
    bridge.contextChanged()
    expect(messages()).toHaveLength(0)
    fromApp({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    setTheme('light')
    bridge.contextChanged()
    bridge.contextChanged()
    expect(messages().filter((message) => message.method === 'ui/notifications/host-context-changed')).toHaveLength(1)
    expect(messages().at(-1)).toMatchObject({ params: { theme: 'light' } })
    bridge.teardown('removed')
    expect(messages().at(-1)).toMatchObject({ method: 'ui/resource-teardown', params: { reason: 'removed' } })
  })

  test('helpers', () => {
    expect(openableUrl('http://example.com')).toBe('http://example.com/')
    expect(openableUrl('data:text/html,x')).toBeNull()
    expect(clampHeight(1)).toBe(48)
    expect(clampHeight(Number.NaN)).toBeNull()
  })
})
