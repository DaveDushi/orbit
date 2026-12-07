/**
 * The host side of an MCP App (`io.modelcontextprotocol/ui`, spec 2026-01-26) in chat: JSON-RPC 2.0 over `postMessage`
 * with the app's frame. Shared by the web card (an iframe) and the iPhone card (a WebView, whose page messages reach
 * this through `mcpAppWebView` in apps/mobile). The frame is sandboxed without `allow-same-origin`, so its origin is opaque (`"null"`) and the
 * origin of a message proves nothing: only a message whose `source` is the frame's own window counts, and every other
 * message is dropped unread. The frame's window is the same object after a navigation, so the card also stops the
 * bridge when the frame loads a second document (`detach`).
 *
 * The app may: `ui/initialize`, `tools/call` (Orbit's server checks and approves it), `ui/open-link` (http and https
 * only), `ui/request-display-mode` (inline only), `ping`, and the notifications `initialized`, `size-changed` and
 * `notifications/message`. Everything else gets "method not found". Orbit sends nothing before `initialized`
 * (spec), then the tool's input and result once.
 */

import type { McpAppView } from './mcpApps'

export const PROTOCOL_VERSION = '2026-01-26'
/** The app's height in chat: between these, whatever it asks for. */
export const MIN_HEIGHT = 48
export const MAX_HEIGHT = 720

type Id = string | number
type Params = Record<string, unknown>

/** A refusal the app gets as a JSON-RPC error. */
export class BridgeError extends Error {
  readonly code: number

  constructor(code: number, message: string) {
    super(message)
    this.code = code
  }
}

export interface HostContext {
  theme: 'light' | 'dark'
  locale?: string
  timeZone?: string
  touch?: boolean
  hover?: boolean
  /** The spec's `platform`: the web and desktop apps say `web`, the iPhone app `mobile`. */
  platform?: 'web' | 'mobile'
}

export interface BridgeHost {
  view: McpAppView
  context: () => HostContext
  /** Through Orbit's server. Rejects with a `BridgeError` (refused, declined) or another error (failed). */
  callTool: (name: string, args: Params) => Promise<Params>
  openLink: (url: string) => void
  resize: (height: number) => void
}

/** The part of the frame the bridge needs (an `HTMLIFrameElement`, or a test double). */
export interface Frame {
  readonly contentWindow: { postMessage: (message: unknown, targetOrigin: string) => void } | null
}

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)
const isId = (value: unknown): value is Id => (typeof value === 'string' && value.length <= 200) || (typeof value === 'number' && Number.isFinite(value))

/** A JSON-RPC message from the app, checked; `null` for anything else. */
export function readMessage(data: unknown): { id?: Id; method?: string; params?: Params; result?: unknown; error?: unknown } | null {
  if (!isObject(data) || data.jsonrpc !== '2.0') return null
  const { id, method, params } = data
  if (id !== undefined && !isId(id)) return null
  if (method !== undefined && (typeof method !== 'string' || method.length === 0 || method.length > 100)) return null
  if (params !== undefined && !isObject(params)) return null
  if (method === undefined && id === undefined) return null
  return { id, method, params, result: data.result, error: data.error }
}

/** A link the host may open: http or https, absolute. */
export function openableUrl(value: unknown): string | null {
  if (typeof value !== 'string' || value.length > 2048) return null
  try {
    const url = new URL(value)
    return url.protocol === 'https:' || url.protocol === 'http:' ? url.href : null
  } catch {
    return null
  }
}

export function clampHeight(value: unknown): number | null {
  if (typeof value !== 'number' || !Number.isFinite(value)) return null
  return Math.round(Math.min(MAX_HEIGHT, Math.max(MIN_HEIGHT, value)))
}

/** `ui/initialize`'s result: what Orbit offers and its context. */
export function initializeResult(view: McpAppView, context: HostContext) {
  return {
    protocolVersion: PROTOCOL_VERSION,
    hostInfo: { name: 'Orbit', version: '1' },
    hostCapabilities: {
      openLinks: {},
      serverTools: {},
      logging: {},
      sandbox: { permissions: view.permissions, csp: view.csp },
    },
    hostContext: hostContext(view, context),
  }
}

function hostContext(view: McpAppView, context: HostContext) {
  return {
    toolInfo: { tool: view.tool },
    theme: context.theme,
    displayMode: 'inline',
    availableDisplayModes: ['inline'],
    containerDimensions: { maxHeight: MAX_HEIGHT },
    locale: context.locale,
    timeZone: context.timeZone,
    userAgent: 'Orbit',
    platform: context.platform ?? 'web',
    deviceCapabilities: { touch: context.touch ?? false, hover: context.hover ?? true },
  }
}

export interface Bridge {
  /** Give every `message` event of the window to this. */
  handle: (event: { source: unknown; data: unknown }) => void
  /** The theme or another part of the context changed. */
  contextChanged: () => void
  /** Before the card goes: tells an initialized app (no wait). */
  teardown: (reason: string) => void
  /** Stops for good: nothing is read or sent after this. */
  detach: () => void
}

export function createBridge(frame: Frame, host: BridgeHost): Bridge {
  let initialized = false
  let detached = false
  let hostRequests = 0
  let lastContext = JSON.stringify(host.context())

  const post = (message: Params) => {
    // The frame's origin is opaque, so no other target origin can reach it. `detach` stops this when the frame
    // navigates away.
    if (!detached) frame.contentWindow?.postMessage({ jsonrpc: '2.0', ...message }, '*')
  }
  const reply = (id: Id, result: unknown) => post({ id, result })
  const fail = (id: Id, code: number, message: string) => post({ id, error: { code, message } })

  async function request(id: Id, method: string, params: Params) {
    switch (method) {
      case 'ui/initialize':
        return reply(id, initializeResult(host.view, host.context()))
      case 'ping':
        return reply(id, {})
      case 'ui/request-display-mode':
        return reply(id, { mode: 'inline' })
      case 'ui/open-link': {
        const url = openableUrl(params.url)
        if (!url) return fail(id, -32602, 'Invalid URL')
        host.openLink(url)
        return reply(id, {})
      }
      case 'tools/call': {
        if (!initialized) return fail(id, -32002, 'Not initialized')
        const name = params.name
        const args = params.arguments ?? {}
        if (typeof name !== 'string' || name.length === 0 || name.length > 128 || !isObject(args)) return fail(id, -32602, 'Invalid params')
        try {
          return reply(id, await host.callTool(name, args))
        } catch (error) {
          if (error instanceof BridgeError) return fail(id, error.code, error.message)
          return fail(id, -32603, error instanceof Error ? error.message : 'The call failed')
        }
      }
      default:
        return fail(id, -32601, 'Method not found')
    }
  }

  function notification(method: string, params: Params) {
    if (method === 'ui/notifications/initialized') {
      if (initialized) return
      initialized = true
      post({ method: 'ui/notifications/tool-input', params: { arguments: host.view.input } })
      post({ method: 'ui/notifications/tool-result', params: host.view.result })
      return
    }
    if (method === 'ui/notifications/size-changed') {
      const height = clampHeight(params.height)
      if (height !== null) host.resize(height)
    }
    // `notifications/message` (the app's log) and anything else: nothing to do.
  }

  return {
    handle(event) {
      if (detached || !frame.contentWindow || event.source !== frame.contentWindow) return
      const message = readMessage(event.data)
      if (!message) return
      if (message.method === undefined) return // an answer to the host's teardown: nothing waits for it
      if (message.id !== undefined) void request(message.id, message.method, message.params ?? {})
      else notification(message.method, message.params ?? {})
    },
    contextChanged() {
      const context = host.context()
      const next = JSON.stringify(context)
      if (!initialized || next === lastContext) return
      lastContext = next
      post({ method: 'ui/notifications/host-context-changed', params: hostContext(host.view, context) })
    },
    teardown(reason) {
      if (initialized) post({ id: `orbit-teardown-${++hostRequests}`, method: 'ui/resource-teardown', params: { reason } })
      detached = true
    },
    detach() {
      detached = true
    },
  }
}
