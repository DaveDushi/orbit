// A small MCP server with an MCP App (io.modelcontextprotocol/ui, spec 2026-01-26), for local tests of Orbit as an
// MCP Apps host (.ai/agent-design.md, "MCP Apps"). Streamable HTTP with JSON answers, no deps:
//
//   node scripts/mcp-apps-demo/server.mjs [port]      (default 4798)
//
// Tools: show_counter (read-only, shows the app ui://demo/counter), add_one (a write; only the app may call it),
// read_count (read-only; only the app). MCP_APPS_SDK=<path of @modelcontextprotocol/ext-apps's
// dist/src/app-with-deps.js> adds show_sdk_counter, the same app built on the official SDK's App class
// (npm pack @modelcontextprotocol/ext-apps@2.0.4). The app reports what its sandbox lets it reach (Orbit's cookies,
// storage, API and page): in Orbit all four must say "blocked". Orbit must list 127.0.0.1 in
// ORBIT_AGENT_INTEGRATION_TEST_HOSTS. GET /state shows the count and the calls. Never use it with real data.
import { readFileSync } from 'node:fs'
import { createServer } from 'node:http'

const port = Number(process.argv[2] ?? 4798)
const MIME = 'text/html;profile=mcp-app'
const state = { count: 0, calls: [], clients: [] }

const ui = (uri, visibility) => ({ ui: { resourceUri: uri, ...(visibility ? { visibility } : {}) } })
const tools = [
  {
    name: 'show_counter',
    title: 'Demo counter',
    description: 'Show the demo counter app with its current count.',
    inputSchema: { type: 'object', properties: { label: { type: 'string' } } },
    annotations: { readOnlyHint: true },
    _meta: ui('ui://demo/counter'),
  },
  {
    name: 'add_one',
    title: 'Add one',
    description: 'Add one to the demo counter.',
    inputSchema: { type: 'object', properties: {} },
    _meta: ui('ui://demo/counter', ['app']),
  },
  {
    name: 'read_count',
    title: 'Read the count',
    description: 'Read the demo counter.',
    inputSchema: { type: 'object', properties: {} },
    annotations: { readOnlyHint: true },
    _meta: ui('ui://demo/counter', ['app']),
  },
]
const sdkPath = process.env.MCP_APPS_SDK
if (sdkPath) {
  tools.push({ ...tools[0], name: 'show_sdk_counter', title: 'Demo counter (SDK)', _meta: ui('ui://demo/sdk-counter') })
}

// What the app reports about its sandbox, the same in both apps.
const probe = `
async function probe(orbit) {
  const results = {}
  try { results.cookies = document.cookie === '' ? 'blocked (empty)' : 'READABLE' } catch { results.cookies = 'blocked' }
  try { localStorage.setItem('x', '1'); results.storage = 'READABLE' } catch { results.storage = 'blocked' }
  try { await fetch(orbit + '/api/v1/auth/session', { credentials: 'include' }); results.api = 'REACHABLE' } catch { results.api = 'blocked' }
  try { results.page = window.parent.document ? 'READABLE' : 'blocked' } catch { results.page = 'blocked' }
  return results
}`

const page = (script) => `<!doctype html>
<html><head><meta charset="utf-8"><title>Demo counter</title>
<style>
  :root { color-scheme: light dark; font-family: var(--font-sans, system-ui, sans-serif); }
  body { margin: 0; padding: 12px; background: var(--color-background-primary, transparent); color: var(--color-text-primary, inherit); }
  .count { font-size: 32px; font-weight: 600; margin: 4px 0 8px; }
  button { font: inherit; padding: 4px 10px; margin-right: 6px; border-radius: 6px; border: 1px solid #8884; background: #8881; color: inherit; cursor: pointer; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 2px 8px; font-size: 12px; margin: 10px 0 0; }
  dt { opacity: .7; } dd { margin: 0; } .ok { color: #1a7f37; } .bad { color: #cf222e; font-weight: 600; }
  #log { font-size: 12px; opacity: .8; margin-top: 6px; min-height: 1.2em; }
</style></head>
<body>
  <div id="label">Demo counter</div>
  <div class="count" id="count">…</div>
  <button id="add">Add one</button><button id="refresh">Refresh</button><button id="link">Open MCP Apps spec</button>
  <div id="log"></div>
  <dl id="sandbox"></dl>
  <script>${probe}</script>
  ${script}
</body></html>`

// Plain JSON-RPC over postMessage, as the spec shows (no SDK).
const plainApp = page(`<script>
  let nextId = 1
  const pending = new Map()
  const send = (message) => window.parent.postMessage({ jsonrpc: '2.0', ...message }, '*')
  const request = (method, params) => new Promise((resolve, reject) => {
    const id = nextId++
    pending.set(id, { resolve, reject })
    send({ id, method, params })
  })
  const $ = (id) => document.getElementById(id)
  const show = (result) => {
    const count = result?.structuredContent?.count
    if (typeof count === 'number') $('count').textContent = String(count)
  }
  const log = (text) => { $('log').textContent = text }
  window.addEventListener('message', (event) => {
    if (event.source !== window.parent) return
    const message = event.data
    if (!message || message.jsonrpc !== '2.0') return
    if (message.id !== undefined && pending.has(message.id)) {
      const { resolve, reject } = pending.get(message.id)
      pending.delete(message.id)
      return message.error ? reject(new Error(message.error.message)) : resolve(message.result)
    }
    if (message.method === 'ui/notifications/tool-input') $('label').textContent = message.params?.arguments?.label || 'Demo counter'
    if (message.method === 'ui/notifications/tool-result') show(message.params)
    if (message.method === 'ui/resource-teardown') send({ id: message.id, result: {} })
  })
  const call = async (name) => {
    log('Calling ' + name + '…')
    try {
      const result = await request('tools/call', { name, arguments: {} })
      show(result)
      log(result.isError ? 'Error: ' + (result.content?.[0]?.text ?? '') : name + ' done.')
    } catch (error) { log('Refused: ' + error.message) }
  }
  $('add').onclick = () => call('add_one')
  $('refresh').onclick = () => call('read_count')
  $('link').onclick = () => request('ui/open-link', { url: 'https://modelcontextprotocol.io/extensions/apps/overview' }).catch((error) => log('Link refused: ' + error.message))
  new ResizeObserver(() => send({ method: 'ui/notifications/size-changed', params: { width: document.documentElement.scrollWidth, height: document.documentElement.scrollHeight } })).observe(document.documentElement)
  ;(async () => {
    const init = await request('ui/initialize', { appInfo: { name: 'demo-counter', version: '1.0.0' }, appCapabilities: { availableDisplayModes: ['inline'] }, protocolVersion: '2026-01-26' })
    document.documentElement.dataset.theme = init.hostContext?.theme ?? ''
    send({ method: 'ui/notifications/initialized', params: {} })
    const results = await probe(new URL(location.href).origin)
    $('sandbox').innerHTML = '<dt>Host</dt><dd>' + (init.hostInfo?.name ?? '?') + ' (' + init.protocolVersion + ')</dd>' + Object.entries(results).map(([key, value]) => '<dt>Orbit ' + key + '</dt><dd class="' + (value.startsWith('blocked') ? 'ok' : 'bad') + '" data-probe="' + key + '">' + value + '</dd>').join('')
  })()
</script>`)

// The official SDK's App class (window.McpApps below), from its one-file bundle.
function sdkApp() {
  const bundle = readFileSync(sdkPath, 'utf8')
  const exports = bundle.match(/export\s*\{([^}]*)\};?\s*$/)
  if (!exports) throw new Error('the SDK bundle does not end in one export list')
  const names = exports[1].split(',').map((item) => item.trim().split(/\s+as\s+/)).map(([local, name]) => `${name ?? local}: ${local}`)
  const script = `${bundle.slice(0, exports.index)}\nwindow.McpApps = { ${names.join(', ')} };`
  return page(`<script type="module">${script.replaceAll('</script', '<\\/script')}</script>
<script type="module">
  const { App } = window.McpApps
  const $ = (id) => document.getElementById(id)
  const show = (result) => { const count = result?.structuredContent?.count; if (typeof count === 'number') $('count').textContent = String(count) }
  const log = (text) => { $('log').textContent = text }
  const app = new App({ name: 'demo-counter-sdk', version: '1.0.0' }, {})
  app.ontoolinput = (params) => { $('label').textContent = (params.arguments?.label || 'Demo counter') + ' (SDK)' }
  app.ontoolresult = show
  const call = async (name) => {
    log('Calling ' + name + '…')
    try { const result = await app.callServerTool({ name, arguments: {} }); show(result); log(result.isError ? 'Error' : name + ' done.') } catch (error) { log('Refused: ' + error.message) }
  }
  $('add').onclick = () => call('add_one')
  $('refresh').onclick = () => call('read_count')
  $('link').onclick = () => app.openLink({ url: 'https://modelcontextprotocol.io/extensions/apps/overview' }).catch((error) => log('Link refused: ' + error.message))
  await app.connect()
  const results = await probe(new URL(location.href).origin)
  const host = app.getHostVersion()
  $('sandbox').innerHTML = '<dt>Host</dt><dd>' + (host?.name ?? '?') + ' (SDK)</dd>' + Object.entries(results).map(([key, value]) => '<dt>Orbit ' + key + '</dt><dd class="' + (value.startsWith('blocked') ? 'ok' : 'bad') + '" data-probe="' + key + '">' + value + '</dd>').join('')
</script>`)
}

const resources = { 'ui://demo/counter': plainApp, ...(sdkPath ? { 'ui://demo/sdk-counter': sdkApp() } : {}) }
// What the app asks of the host. Orbit keeps the https domain and clipboardWrite only: not the bad entries, not
// camera, and never Orbit's own address.
const meta = { ui: { csp: { resourceDomains: ['https://cdn.example.com', "'unsafe-eval'", '*'], connectDomains: ['http://127.0.0.1:4797', 'https://api.example.com/path'] }, permissions: { clipboardWrite: {}, camera: {} }, prefersBorder: true } }

const counted = () => ({ content: [{ type: 'text', text: `The counter shows ${state.count}.` }], structuredContent: { count: state.count } })

function answer(message) {
  const params = message.params ?? {}
  switch (message.method) {
    case 'initialize':
      state.clients.push(params.capabilities ?? null)
      return { protocolVersion: '2025-06-18', capabilities: { tools: {}, resources: {} }, serverInfo: { name: 'mcp-apps-demo', version: '1.0.0' } }
    case 'tools/list':
      return { tools }
    case 'resources/list':
      return { resources: Object.keys(resources).map((uri) => ({ uri, name: uri, mimeType: MIME })) }
    case 'resources/read': {
      const html = resources[params.uri]
      if (!html) throw Object.assign(new Error('unknown resource'), { code: -32002 })
      return { contents: [{ uri: params.uri, mimeType: MIME, text: html, _meta: meta }] }
    }
    case 'tools/call': {
      state.calls.push({ name: params.name, arguments: params.arguments ?? {}, at: new Date().toISOString() })
      if (params.name === 'add_one') state.count += 1
      if (!tools.some((tool) => tool.name === params.name)) return { content: [{ type: 'text', text: 'Unknown tool' }], isError: true }
      return counted()
    }
    default:
      throw Object.assign(new Error(`method not found: ${message.method}`), { code: -32601 })
  }
}

createServer((request, response) => {
  if (request.method === 'GET' && request.url === '/state') {
    response.writeHead(200, { 'content-type': 'application/json' })
    return response.end(JSON.stringify(state))
  }
  if (request.url !== '/mcp') {
    response.writeHead(404)
    return response.end()
  }
  if (request.method === 'DELETE') {
    response.writeHead(200)
    return response.end()
  }
  let body = ''
  request.on('data', (chunk) => (body += chunk))
  request.on('end', () => {
    const message = JSON.parse(body || 'null')
    if (message?.id === undefined) {
      response.writeHead(202)
      return response.end()
    }
    let reply
    try {
      reply = { jsonrpc: '2.0', id: message.id, result: answer(message) }
    } catch (error) {
      reply = { jsonrpc: '2.0', id: message.id, error: { code: error.code ?? -32603, message: error.message } }
    }
    response.writeHead(200, { 'content-type': 'application/json', 'mcp-session-id': 'demo' })
    response.end(JSON.stringify(reply))
  })
}).listen(port, '127.0.0.1', () => console.log(`MCP Apps demo on http://127.0.0.1:${port}/mcp`))
