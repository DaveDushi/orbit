import { beforeEach, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'

// browser_extract_table (desktop 0.1.19) in the agent's page script (apps/desktop/crates/orbit-desktop/assets/agent.js),
// on fixture pages like ETM, Seller Central and TikTok Shop tables (fixtures/agent-tables, also used under Xvfb).
const source = readFileSync(new URL('../../../desktop/crates/orbit-desktop/assets/agent.js', import.meta.url), 'utf8')
const run = new Function('op', 'args', `return (${source})(op, args)`) as (op: string, args?: object) => string
const step = (op: string, args: object = {}) => JSON.parse(run(op, args)) as Record<string, unknown>
const fixture = (name: string) => readFileSync(new URL(`./fixtures/agent-tables/${name}`, import.meta.url), 'utf8')

/** Loads a fixture: its body, then its scripts (the test DOM does not run them). */
function load(name: string) {
  const html = fixture(name)
  const body = /<body[^>]*>([\s\S]*)$/i.exec(html)?.[1] ?? html
  document.body.innerHTML = body.replace(/<script>[\s\S]*?<\/script>/g, '')
  for (const [, code] of body.matchAll(/<script>([\s\S]*?)<\/script>/g)) new Function(code.replace(/\bfunction (\w+)\(/g, 'window.$1 = function $1('))()
}

type Table = { columns: { name: string; type: string; currency?: string; percent?: boolean }[]; rows: Record<string, unknown>[]; row_count: number; pages_read: number; page_info: string | null; next_page: { ref: string } | null }
const finish = (args: object = {}) => JSON.parse(String(step('table', { finish: true, ...args }).text)) as Table

beforeEach(() => {
  // the test DOM lays nothing out: every element counts as visible, except display:none
  Element.prototype.getBoundingClientRect = function (this: Element) {
    const hidden = (this as HTMLElement).closest?.('[style*="display:none"], [style*="display: none"]')
    return (hidden ? { x: 0, y: 0, left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 } : { x: 0, y: 0, left: 0, top: 0, right: 100, bottom: 20, width: 100, height: 20 }) as DOMRect
  }
})

test('ETM: currency, negative and percent columns become numbers; expanded rows bring their details', () => {
  load('etm.html')
  expect(String(step('snapshot').text)).toContain('- table "Daily profitability by SKU" rows=5 [ref=e1]')
  expect(step('table', { ref: 'e1', reset: true, expand: true })).toMatchObject({ wait: true, opened: 2 })
  expect(step('table', {})).toMatchObject({ added: 5, total: 3 })
  const table = finish()
  expect(table.columns.map((c) => [c.name, c.type, c.currency ?? c.percent ?? null])).toEqual([
    ['Column 1', 'text', null], ['SKU', 'text', null], ['Units', 'number', null], ['Revenue', 'number', 'USD'], ['COGS', 'number', 'USD'],
    ['Fees', 'number', 'USD'], ['Profit', 'number', 'USD'], ['Margin', 'number', true],
  ])
  expect(table.rows[1]).toMatchObject({ SKU: 'DESK-02', Profit: -12.3, Margin: -2.7, _details: 'Orders: 112-003 · Return fee $9.00' })
  expect(table.rows[2]).toMatchObject({ Units: 1050, Revenue: 21000 })
  const csv = String(step('table', { reset: true, ref: 'e1' }) && step('table', {}) && step('table', { finish: true, csv: true }).text)
  expect(csv.split('\n')[0]).toBe('Column 1,SKU,Units,Revenue,COGS,Fees,Profit,Margin')
  expect(csv).toContain('LAMP-01,12,"$1,234.50"')
})

test('Seller Central: an ARIA grid read page by page with its Next page button', async () => {
  load('seller-central.html')
  // the first call also reads the rows in view
  expect(step('table', { reset: true })).toMatchObject({ added: 3, next: true })
  expect(step('table', { turn: true })).toMatchObject({ next: true })
  await Bun.sleep(200)
  step('table', {})
  step('table', { turn: true })
  await Bun.sleep(200)
  expect(step('table', {})).toMatchObject({ added: 1, total: 7, next: false })
  const table = finish()
  expect(table.pages_read).toBe(3)
  expect(table.page_info).toBe('7-7 of 7')
  expect(table.columns.find((c) => c.name === '(Child) ASIN')?.type).toBe('text')
  expect(table.columns.find((c) => c.name === 'Ordered Product Sales')).toEqual({ name: 'Ordered Product Sales', type: 'number', currency: 'USD' })
  expect(table.rows.map((r) => r['Units Ordered'])).toEqual([120, 85, 12, 30, 210, 64, 0])
  expect(table.next_page).toBeNull()
})

test('TikTok Shop: rows of a virtual list are collected while it scrolls, without duplicates', () => {
  load('tiktok-shop.html')
  const box = document.getElementById('box') as HTMLElement
  // the test DOM has no layout: a box 120 px high whose rows render by its scroll position
  Object.defineProperty(box, 'clientHeight', { value: 120, configurable: true })
  let top = 0
  Object.defineProperty(box, 'scrollTop', { get: () => top, set: (v: number) => { top = Math.min(v, 1500); box.dispatchEvent(new Event('scroll')) }, configurable: true })
  Object.defineProperty(box, 'scrollHeight', { value: 1640, configurable: true })
  const style = getComputedStyle
  window.getComputedStyle = ((el: Element) => (el === box ? { ...style(el), overflowY: 'auto', display: 'block', visibility: 'visible', opacity: '1' } : style(el))) as typeof getComputedStyle
  try {
    box.dispatchEvent(new Event('scroll'))
    step('table', { reset: true })
    for (let i = 0; i < 30; i++) if (!step('table', { scroll: true }).more) break
    const table = finish()
    expect(table.row_count).toBe(40)
    expect(new Set(table.rows.map((r) => r['Order ID'])).size).toBe(40)
    expect(table.rows[0]).toEqual({ 'Order ID': '57701000', Status: 'Awaiting shipment', Total: 9.99, Items: 1 })
  } finally {
    window.getComputedStyle = style
  }
})

test('numbers: thousands and decimal marks, currencies, signs and suffixes', () => {
  document.body.innerHTML = `<table><tr><th>Amount</th></tr>${['€1.234,50', '12,5 zł', '-$5.00', '1.2K', '(3)', '1,234', '2026-12-14'].map((v) => `<tr><td>${v}</td></tr>`).join('')}</table>`
  step('table', { reset: true })
  step('table', {})
  // 6 of 7 parse (the date does not): still a number column
  expect(finish().rows.map((r) => r.Amount)).toEqual([1234.5, 12.5, -5, 1200, -3, 1234, '2026-12-14'])
})
