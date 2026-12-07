// Browser proof of MCP Apps in chat (.ai/agent-design.md, "MCP Apps"): saves PNGs and fails on the first wrong result.
// Needs an empty Orbit on 127.0.0.1:4797 (ORBIT_AGENT_INTEGRATION_TEST_HOSTS=127.0.0.1, the agent sidecar with
// AGENT_MOCK=1) and scripts/mcp-apps-demo/server.mjs on 4798 with MCP_APPS_SDK set (the SDK app):
//   bun scripts/mcp-apps-demo/e2e.mjs <setup token> <output directory> <chromium executable>
import { randomBytes } from 'node:crypto'
import { writeFileSync } from 'node:fs'
import { chromium } from '../../node_modules/playwright-core/index.mjs'

const [token, out, executablePath] = process.argv.slice(2)
const ORBIT = 'http://127.0.0.1:4797'
const DEMO = 'http://127.0.0.1:4798'
const passwords = { owner: randomBytes(18).toString('base64url'), member: randomBytes(18).toString('base64url') }
const emails = { owner: 'admin@orbit-apps.test', member: 'member@orbit-apps.test' }

function check(ok, what) {
  if (!ok) throw new Error(`FAILED: ${what}`)
  console.log(`ok - ${what}`)
}

async function api(path, { method = 'GET', body, cookie, origin = ORBIT } = {}) {
  const response = await fetch(`${ORBIT}${path}`, {
    method,
    headers: { ...(origin ? { origin } : {}), 'content-type': 'application/json', ...(cookie ? { cookie } : {}) },
    body: body ? JSON.stringify(body) : undefined,
  })
  const text = await response.text()
  if (!response.ok) throw Object.assign(new Error(`${method} ${path}: ${response.status} ${text}`), { status: response.status })
  return { data: text ? JSON.parse(text) : null, cookie: response.headers.get('set-cookie')?.split(';')[0], headers: response.headers }
}
const demoState = async () => (await fetch(`${DEMO}/state`)).json()

// The workspace, its admin and a member.
const setup = await api('/api/v1/setup/complete', { method: 'POST', body: { token, email: emails.owner, display_name: 'Ada Admin', password: passwords.owner } })
const cookie = setup.cookie
const workspace = (await api('/api/v1/workspaces', { method: 'POST', cookie, body: { name: 'Wellrox' } })).data
const workspaceId = workspace.id ?? workspace.workspace?.id
const invitation = (await api(`/api/v1/workspaces/${workspaceId}/invitations`, { method: 'POST', cookie, body: { email: emails.member, role: 'member', delivery: 'manual' } })).data
await api('/api/v1/workspaces/invitations/accept', { method: 'POST', body: { token: new URL(invitation.url).searchParams.get('token'), email: emails.member, display_name: 'Mia Member', password: passwords.member } })
writeFileSync(`${out}/../logins.txt`, `admin ${emails.owner} ${passwords.owner}\nmember ${emails.member} ${passwords.member}\n`, { mode: 0o600 })

// The admin's ChatGPT connection (the mock model "signs in" after three seconds).
await api('/api/v1/agent/chatgpt/login', { method: 'POST', cookie })
for (let tries = 0; ; tries += 1) {
  const status = (await api('/api/v1/agent', { cookie })).data
  if (status.chatgpt?.connected) break
  if (tries > 30) throw new Error(`ChatGPT mock login did not finish: ${JSON.stringify(status)}`)
  await new Promise((resolve) => setTimeout(resolve, 500))
}
const agent = (await api('/api/v1/agent', { cookie })).data

// The demo server as an integration: Test reads its tools; all on, for everyone.
const integrations = `/api/v1/workspaces/${workspaceId}/agent-integrations`
const created = (await api(integrations, { method: 'POST', cookie, body: { kind: 'mcp', name: 'Demo Apps', url: `${DEMO}/mcp` } })).data
const tested = (await api(`${integrations}/${created.id}/test`, { method: 'POST', cookie })).data
check(tested.ok, `the test read the tools: ${tested.detail ?? ''}`)
const tools = tested.integration.tools
check(tools.find((tool) => tool.name === 'show_counter')?.app === true && tools.find((tool) => tool.name === 'add_one')?.app_only === true, 'the tool list marks the app tool and the app-only tools')
const initialize = (await demoState()).clients.at(-1)
check(JSON.stringify(initialize?.extensions?.['io.modelcontextprotocol/ui']?.mimeTypes) === '["text/html;profile=mcp-app"]', 'Orbit offers the MCP Apps extension in initialize')
await api(`${integrations}/${created.id}`, { method: 'PATCH', cookie, body: { enabled_tools: tools.map((tool) => tool.name), allowed_roles: ['owner', 'admin', 'member'] } })

const browser = await chromium.launch({ executablePath })
const context = await browser.newContext({ viewport: { width: 1400, height: 900 } })
const page = await context.newPage()
// Orbit's own errors after sign-in; the app frame's are its probe hitting the CSP on purpose.
const errors = []
let signedIn = false
page.on('console', (message) => signedIn && message.type() === 'error' && !message.location().url.includes('/mcp-apps/') && !/violates the following Content Security Policy|Refused to connect/.test(message.text()) && errors.push(message.text()))
const shot = (name, target = page) => target.screenshot({ path: `${out}/${name}.png` })
async function signIn(target, who) {
  await target.goto(`${ORBIT}/login`)
  await target.getByLabel('Email', { exact: true }).fill(emails[who])
  await target.getByLabel('Password', { exact: true }).fill(passwords[who])
  await target.getByRole('button', { name: 'Sign in', exact: true }).click()
  await target.waitForURL((url) => !url.pathname.startsWith('/login'))
}
await signIn(page, 'owner')
signedIn = true

await page.goto(`${ORBIT}/settings/agentic/workspace`)
const row = page.locator('[data-slot=integration-row]').filter({ hasText: 'Demo Apps' })
await row.getByRole('button', { name: 'Edit Demo Apps' }).click()
await row.getByText('App only').first().scrollIntoViewIfNeeded()
await shot('mcp-apps-1-tools')

// Donna (mock model) calls the app's tool in a thread.
const conversations = (await api(`/api/v1/workspaces/${workspaceId}/chat/conversations`, { cookie })).data
const general = conversations.find((conversation) => conversation.is_default).id
let nonce = 0
async function post(body, root) {
  nonce += 1
  const { data } = await api(`/api/v1/workspaces/${workspaceId}/chat/conversations/${general}/messages`, { method: 'POST', cookie, body: { body, thread_root_id: root ?? null, nonce: `e2e-${nonce}` } })
  return data.result.id
}

async function openApp(target, root, title) {
  await target.goto(`${ORBIT}/chat/${general}/thread/${root}`)
  const card = target.locator('[data-slot=mcp-app]').filter({ hasText: title }).last()
  await card.waitFor({ timeout: 60000 })
  const frame = card.frameLocator('iframe')
  await frame.locator('[data-probe=page]').waitFor({ timeout: 30000 })
  return { card, frame }
}

const root = await post(`<@${agent.bot_user_id}> use demo_apps__show_counter with {"label": "Team counter"}`)
const { card, frame } = await openApp(page, root, 'Demo counter')
check((await frame.locator('#label').textContent()) === 'Team counter', 'the app got the tool input')
check((await frame.locator('#count').textContent()) === '0', 'the app got the tool result')
for (const probe of ['cookies', 'storage', 'api', 'page']) {
  const value = await frame.locator(`[data-probe=${probe}]`).textContent()
  check(value.startsWith('blocked'), `the sandbox blocks Orbit ${probe} (${value})`)
}
check((await frame.locator('dd').first().textContent()).includes('Orbit (2026-01-26)'), 'the app sees the host Orbit and spec 2026-01-26')
const sandbox = await card.locator('iframe').getAttribute('sandbox')
check(sandbox === 'allow-scripts', `the frame is sandboxed without allow-same-origin (${sandbox})`)
await page.waitForTimeout(500)
await shot('mcp-apps-2-app-in-thread')

// A write from the app: Orbit asks the reader outside the frame.
await frame.getByRole('button', { name: 'Add one' }).click()
const dialog = page.getByRole('alertdialog')
await dialog.getByText('Allow this action?').waitFor()
check((await dialog.locator('[data-slot=mcp-app-action]').textContent()).includes('add_one'), 'the question shows the exact tool')
check((await demoState()).count === 0, 'nothing ran before the answer')
await shot('mcp-apps-3-approval')
await dialog.getByRole('button', { name: 'Allow once' }).click()
await frame.getByText('add_one done.').waitFor()
check((await frame.locator('#count').textContent()) === '1' && (await demoState()).count === 1, 'Allow once ran the write once')
await frame.getByRole('button', { name: 'Add one' }).click()
await dialog.getByRole('button', { name: 'Deny' }).click()
await frame.getByText('Refused: The person declined this action.').waitFor()
check((await demoState()).count === 1, 'Deny ran nothing')
// An app-only read runs at once.
await frame.getByRole('button', { name: 'Refresh' }).click()
await frame.getByText('read_count done.').waitFor()
await shot('mcp-apps-4-after-calls')

// ui/open-link opens a new tab with no opener.
const [popup] = await Promise.all([context.waitForEvent('page'), frame.getByRole('button', { name: 'Open MCP Apps spec' }).click()])
check(popup.url().startsWith('https://modelcontextprotocol.io/') || (await popup.evaluate(() => location.href)).startsWith('about:blank'), `the link opened (${popup.url()})`)
check((await popup.evaluate(() => window.opener)) === null, 'the new tab has no opener')
await popup.close()

// The frame URL opened as a page is still sandboxed by its own CSP: no cookies, opaque origin.
const view = (await api(`/api/v1/workspaces/${workspaceId}/mcp-apps/${await card.evaluate((element) => new URL(element.querySelector('iframe').src).pathname.split('/')[6])}`, { cookie })).data
const top = await context.newPage()
const response = await top.goto(`${ORBIT}${view.frame_url}`)
const csp = response.headers()['content-security-policy']
check(csp.includes('sandbox allow-scripts') && csp.includes(`frame-ancestors ${ORBIT}`) && !csp.includes("'self'"), `the frame's CSP: ${csp}`)
check(!csp.includes('127.0.0.1:4797 ') && !csp.includes("'unsafe-eval'") && csp.includes('script-src \'unsafe-inline\' https://cdn.example.com;'), 'declared domains are kept, bad ones and Orbit dropped')
check((await top.evaluate(() => window.origin)) === 'null', 'opened alone, the app document has an opaque origin')
await top.close()

// The same app built on the official SDK (App class of @modelcontextprotocol/ext-apps 2.0.4).
const sdkRoot = await post(`<@${agent.bot_user_id}> use demo_apps__show_sdk_counter with {"label": "SDK counter"}`)
const sdk = await openApp(page, sdkRoot, 'Demo counter (SDK)')
await sdk.frame.getByText('SDK counter (SDK)').waitFor()
check((await sdk.frame.locator('dd').first().textContent()).includes('Orbit (SDK)'), 'the SDK app connected to Orbit')
await sdk.frame.getByRole('button', { name: 'Add one' }).click()
await dialog.getByRole('button', { name: 'Allow once' }).click()
await sdk.frame.getByText('add_one done.').waitFor()
check((await sdk.frame.locator('#count').textContent()) === '2', 'the SDK app called the write through Orbit')
await page.waitForTimeout(400)
await shot('mcp-apps-5-sdk-app')

// A member of the channel sees the app and is asked for their own yes.
const memberContext = await browser.newContext({ viewport: { width: 1400, height: 900 } })
const memberPage = await memberContext.newPage()
await signIn(memberPage, 'member')
const memberApp = await openApp(memberPage, root, 'Demo counter')
await memberApp.frame.getByRole('button', { name: 'Add one' }).click()
await memberPage.getByRole('alertdialog').getByRole('button', { name: 'Allow once' }).click()
await memberApp.frame.getByText('add_one done.').waitFor()
check((await demoState()).count === 3, 'the member ran it with their own yes')
await memberContext.close()

// A person without a membership gets nothing.
let outsider = 0
try {
  await api(`/api/v1/workspaces/${workspaceId}/mcp-apps/${view.id}/call`, { method: 'POST', body: { name: 'read_count', arguments: {} } })
} catch (error) {
  outsider = error.status
}
check(outsider === 401, `without a session the app call is refused (${outsider})`)
// A cross-origin write with the session (what a frame's own request would be) is refused by the origin policy.
let crossOrigin = 0
try {
  await api(`/api/v1/workspaces/${workspaceId}/mcp-apps/${view.id}/call`, { method: 'POST', cookie, origin: 'null', body: { name: 'add_one', arguments: {} } })
} catch (error) {
  crossOrigin = error.status
}
check(crossOrigin === 403, `a write with Origin: null is refused (${crossOrigin})`)

check(errors.filter((text) => !/favicon|Failed to load resource/.test(text)).length === 0, `no console errors: ${errors.join(' | ')}`)
await browser.close()
console.log('done')
