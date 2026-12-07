/**
 * The iPhone side of an MCP App's frame (the web `McpAppCard` iframe): rules for the WebView that loads the app's
 * document from Orbit (`…/mcp-apps/{view}/frame`, own CSP ending in `sandbox allow-scripts`, so an opaque origin) and
 * the page script that carries the spec's `postMessage` JSON-RPC between the page and `@orbit/api/mcpAppBridge`.
 *
 * In a WebView the app's document is the top page, so `window.parent` is the page itself: the app's
 * `window.parent.postMessage(…)` arrives at its own window. `PAGE_SCRIPT` runs before the app's scripts, takes every
 * message that the page sent itself (source = the page's window) away from the app's listeners and hands it to the
 * native side; a message from a frame inside the app stays the app's own business. The host's messages come back as a
 * `message` event whose source is the page's window, which is what the app expects from its parent.
 *
 * iOS only: WebKit tells which frame sent a message (`pageMessage`); Android's WebView does not, so a frame inside the
 * app could pass for the app there.
 */

/** Longer messages are dropped unread (the server takes at most 64 KiB of arguments). */
export const MAX_PAGE_MESSAGE = 256 * 1024

/** The host's entry in the page: one function the page script defines, not writable. */
const DELIVER = '__orbitMcpHost'

export const PAGE_SCRIPT = `(function () {
  if (window.top !== window) return;
  var handler = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.ReactNativeWebView;
  if (!handler) return;
  var stringify = JSON.stringify;
  var delivering = false;
  window.addEventListener('message', function (event) {
    if (delivering || event.source !== window) return;
    event.stopImmediatePropagation();
    try { handler.postMessage(stringify(event.data)) } catch (error) {}
  }, true);
  Object.defineProperty(window, '${DELIVER}', {
    value: function (message) {
      delivering = true;
      try { window.dispatchEvent(new MessageEvent('message', { data: message, source: window })) } finally { delivering = false }
    },
  });
})();
true;`

/** The JavaScript that gives one host message to the page (`injectJavaScript`). JSON is a valid JS expression. */
export function deliverScript(message: unknown): string {
  return `window.${DELIVER} && window.${DELIVER}(${JSON.stringify(message)});true;`
}

/** The frame route as an absolute URL on the session's server. */
export function absoluteFrameUrl(server: string, path: string): string | null {
  if (!path.startsWith('/api/')) return null
  try {
    return new URL(path, server.endsWith('/') ? server : `${server}/`).href
  } catch {
    return null
  }
}

export interface LoadRequest {
  url: string
  isTopFrame?: boolean
}

/**
 * Whether the WebView may load this request. The page loads the frame URL once; it never navigates (a reload, a link,
 * `location = …`, `window.open`): a page Orbit did not load must not get the bridge. Frames inside the app follow its
 * CSP (`frame-src`) and may only be https or `about:` documents, so no other scheme reaches the system (`tel:`, an
 * app's deep link).
 */
export function mayLoad(request: LoadRequest, frameUrl: string, loaded: boolean): boolean {
  if (request.isTopFrame !== false) return !loaded && request.url === frameUrl
  return request.url.startsWith('https://') || request.url === 'about:blank' || request.url === 'about:srcdoc'
}

/**
 * The JSON of a message from the page, or `null`: only from the app's own document (iOS gives the sending frame's
 * URL; a frame inside the app has another one), at most `MAX_PAGE_MESSAGE` long. The bridge checks the JSON-RPC shape.
 */
export function pageMessage(event: { data: unknown; url?: string }, frameUrl: string): unknown {
  if (event.url !== frameUrl || typeof event.data !== 'string' || event.data.length > MAX_PAGE_MESSAGE) return null
  try {
    return JSON.parse(event.data) as unknown
  } catch {
    return null
  }
}
