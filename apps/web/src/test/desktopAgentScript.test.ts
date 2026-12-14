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
