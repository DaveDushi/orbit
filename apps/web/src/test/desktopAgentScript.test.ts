import { afterEach, beforeEach, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'

// The desktop app's page script for agents (apps/desktop/crates/orbit-desktop/assets/agent.js): an agent never reads
// a password or payment field, also a pre-filled one, and pictures show them as discs.
const source = readFileSync(new URL('../../../desktop/crates/orbit-desktop/assets/agent.js', import.meta.url), 'utf8')
const run = new Function('op', 'args', `return (${source})(op, args)`) as (op: string, args?: object) => string
const step = (op: string, args: object = {}) => JSON.parse(run(op, args)) as Record<string, unknown>

const realRect = Element.prototype.getBoundingClientRect
beforeEach(() => {
  // the DOM of the tests lays nothing out: every element counts as visible
  Element.prototype.getBoundingClientRect = () => ({ x: 0, y: 0, left: 0, top: 0, right: 100, bottom: 20, width: 100, height: 20, toJSON() {} }) as DOMRect
  document.body.innerHTML = `
    <h1>Sign in</h1>
    <label>Search <input id="q" value="desk lamp"></label>
    <label>Password <input id="pw" type="password" value="hunter2-secret"></label>
    <label>Shown password <input id="shown" type="text" autocomplete="current-password" value="shown-secret"></label>
    <label>Card number <input id="card" autocomplete="cc-number" value="4111111111111111"></label>
    <button>Sign in</button>`
})
afterEach(() => {
  Element.prototype.getBoundingClientRect = realRect
})

test('a snapshot names password and payment fields but never shows their values', () => {
  const text = String(step('snapshot').text)
  expect(text).toContain('value="desk lamp"')
  expect(text).toContain('(password field: the driver types it)')
  expect(text).toContain('(payment field: the driver types it)')
  for (const secret of ['hunter2', 'shown-secret', '4111']) expect(text).not.toContain(secret)
  expect(String(step('extract').text)).not.toContain('hunter2')
})

test('typing into a password or payment field is refused and changes nothing', () => {
  const lines = String(step('snapshot').text).split('\n')
  const ref = (name: string) => /\[ref=(e\d+)\]/.exec(lines.find((line) => line.includes(name)) ?? '')?.[1]
  expect(step('type', { ref: ref('"Password"'), text: 'x' }).secret).toBe('password')
  expect(step('type', { ref: ref('"Card number"'), text: 'x' }).secret).toBe('payment')
  expect((document.getElementById('pw') as HTMLInputElement).value).toBe('hunter2-secret')
  step('type', { ref: ref('"Search"'), text: 'floor lamp' })
  expect((document.getElementById('q') as HTMLInputElement).value).toBe('floor lamp')
})

test('before a picture the secret fields show discs, after it they look as before', () => {
  // the test DOM keeps no -webkit-text-security: record what the script sets on which field
  const calls: [string, string][] = []
  const real = CSSStyleDeclaration.prototype.setProperty
  CSSStyleDeclaration.prototype.setProperty = function (name: string, value: string | null) {
    calls.push([name, String(value)])
  }
  try {
    expect(step('mask').masked).toBe(3)
    // the password, the password shown as text and the card number; never the search field
    expect(calls).toEqual(Array(3).fill(['-webkit-text-security', 'disc']))
    calls.length = 0
    step('unmask')
    expect(calls.map(([name]) => name)).toEqual(Array(3).fill('-webkit-text-security'))
  } finally {
    CSSStyleDeclaration.prototype.setProperty = real
  }
})

test('0.1.18: keys never go into a secret field; inspect and the console never show secret values', () => {
  const lines = String(step('snapshot').text).split('\n')
  const ref = (name: string) => /\[ref=(e\d+)\]/.exec(lines.find((line) => line.includes(name)) ?? '')?.[1]
  ;(document.getElementById('pw') as HTMLInputElement).focus()
  expect(step('press', { key: 'v', ctrl: true }).secret).toBe('password')
  expect(step('focused', { key: 'a' }).secret).toBe('password')
  expect(step('press', { key: 'Tab' }).secret).toBeUndefined()
  const inspected = String(step('inspect', { ref: ref('"Password"') }).text)
  expect(inspected).toContain('"role"')
  expect(inspected).not.toContain('hunter2')
  // the agent tab's init script keeps the console; a logged secret value is scrubbed
  ;(window as unknown as Record<symbol, unknown>)[Symbol.for('orbit.agent.console')] = [{ level: 'log', text: 'pw is hunter2-secret', at: 1 }]
  expect(String(step('console').text)).toBe('[log] pw is ••••')
})

test('0.1.18: browser_wait_for says what is still missing', () => {
  expect(step('wait', { text: 'Sign in' }).met).toBe(true)
  const missing = step('wait', { text: 'Order placed' })
  expect(missing.met).toBe(false)
  expect(missing.waiting).toBe('the text "Order placed"')
})

test('0.1.18: the agent tab answers dialogs itself and never answers a prompt for a password', () => {
  const init = readFileSync(new URL('../../../desktop/crates/orbit-desktop/assets/agent_init.js', import.meta.url), 'utf8')
  const [alert, confirm, prompt] = [window.alert, window.confirm, window.prompt]
  try {
    new Function(init)()
    expect(window.confirm('Delete the order?')).toBe(false)
    step('dialog', { accept: true, text: 'Q4' })
    expect(window.prompt('Report name?')).toBe('Q4')
    step('dialog', { accept: true, text: '1234' })
    expect(window.prompt('Enter your PIN')).toBe(null)
    expect(window.prompt('Anything?')).toBe(null)
    // each step's answer takes the dialogs since the last one (here the second browser_dialog took the first two)
    const dialogs = step('snapshot').dialogs as { type: string; answer: string }[]
    expect(dialogs.map((d) => d.answer.split(':')[0])).toEqual(['refused', 'dismissed'])
  } finally {
    Object.assign(window, { alert, confirm, prompt })
  }
})

test('0.1.20: network answers and JavaScript results never carry secrets', () => {
  const NET = Symbol.for('orbit.agent.network')
  // the agent tab's init script made it (an earlier test ran it): replace it
  Object.defineProperty(window, NET, { configurable: true, writable: true, value: {
    next: 3,
    list: [
      { id: 1, type: 'fetch', method: 'GET', status: 200, url: 'https://shop.test/api/orders?page=2&access_token=abc123&apiKey=k', ms: 40, size: 90, content_type: 'application/json',
        body: JSON.stringify({ orders: [{ id: 7, total: '$12.00', customer: { name: 'Ada', card_number: '4111', sessionId: 's' } }], refreshToken: 'r', author: 'Bo', note: 'Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.sig' }) },
      { id: 2, type: 'xhr', method: 'POST', status: 0, url: 'https://shop.test/api/slow', ms: null, size: null, content_type: '', body: null },
    ],
  } })
  const list = String(step('requests').text)
  expect(list).toContain('access_token=redacted')
  expect(list).toContain('apiKey=redacted')
  expect(list).not.toContain('abc123')
  const body = String(step('response', { id: 1 }).text)
  expect(body).toContain('"total": "$12.00"')
  expect(body).toContain('"author": "Bo"')
  for (const secret of ['4111', '"s"', '"r"', 'eyJzdWIi']) expect(body).not.toContain(secret)
  expect(body).toContain('"card_number": "[redacted]"')
  expect(step('response', { id: 2 }).error).toContain('no answer yet')
  expect(step('response', { id: 9 }).error).toContain('No such request')
  // browser_eval: off while a password field has a value; its value comes back redacted
  expect(step('eval_check').filled).toBe(true)
  ;(window as unknown as Record<symbol, unknown>)[Symbol.for('orbit.agent.eval')] = { done: true, value: { rows: 3, password: 'hunter2-secret', apiKey: 'x' } }
  const result = String(step('eval_result').text)
  expect(result).toContain('"rows": 3')
  expect(result).not.toContain('hunter2')
  expect(step('eval_result').done).toBe(false)
})

test('0.1.21: a routine clicks links, tabs and page controls only; a submit button needs the driver', () => {
  document.body.innerHTML = `
    <a href="/orders?page=2">Orders</a>
    <div role="tablist"><button role="tab">Returns</button></div>
    <form><input name="q"><button type="submit">Delete all</button></form>
    <button aria-label="Next page">›</button>
    <button>Refund</button>`
  const lines = String(step('snapshot').text).split('\n')
  const ref = (name: string) => /\[ref=(e\d+)\]/.exec(lines.find((line) => line.includes(name)) ?? '')?.[1]
  for (const name of ['"Orders"', '"Returns"', '"Next page"']) expect(step('locate', { ref: ref(name), readonly: true }).blocked).toBeUndefined()
  for (const name of ['"Delete all"', '"Refund"']) expect(String(step('click', { ref: ref(name), readonly: true }).blocked)).toContain('links, tabs and page controls')
})

test('0.1.32: the new OAuth client of a console dialog is read for Orbit only; texts and pictures hide its secret', () => {
  const id = '123456789012-' + 'abcdefghijklmnopqrstuvwxyz012345' + '.apps.googleusercontent.com'
  const secret = 'GOCSPX' + '-AbCdEfGhIjKlMnOpQrStUvWxYz12'
  document.body.innerHTML = `
    <table><tr><td>Old client</td><td>123456789012-${'z'.repeat(32)}.apps.googleusercontent.com</td></tr></table>
    <div class="cdk-overlay-pane"><div role="dialog"><h2>OAuth client created</h2>
      <div>Client ID <span>${id}</span></div><p>Client secret <code id="shown">${secret}</code></p>
      <label>Client secret <input id="field" readonly value="${secret}"></label><button>Download JSON</button></div></div>`
  const recipe = { client_id_pattern: '[0-9]{6,20}-[a-z0-9]{16,40}\\.apps\\.googleusercontent\\.com', secret_pattern: 'GOCSPX-[A-Za-z0-9_-]{20,48}' }
  const here = { ...recipe, hosts: [location.hostname] }
  for (const op of ['snapshot', 'extract']) {
    const text = String(step(op).text)
    expect(text).not.toContain('GOCSPX')
    expect(text).toContain('[client secret hidden]')
  }
  expect(step('oauth_client', here)).toMatchObject({ client_id: id, client_secret: secret })
  expect(String(step('oauth_client', { ...recipe, hosts: ['console.cloud.google.com'] }).error)).toContain('only on console.cloud.google.com')
  // a picture: the secret's text and its field show discs (the test DOM keeps no -webkit-text-security: count them)
  expect(step('mask').masked).toBe(2)
  step('unmask')
  // later, the client's page masks the secret: nothing to read
  document.body.innerHTML = `<p>Client ID ${id}</p><p>Client secret ****Yz12</p>`
  expect(String(step('oauth_client', here).error)).toContain('no whole client secret')
})
