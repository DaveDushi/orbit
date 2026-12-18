import { beforeEach, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'

// The outline the agent reads (browser_snapshot, and after each action from desktop 0.1.29) in the agent's page script
// (apps/desktop/crates/orbit-desktop/assets/agent.js): stable refs, short text, long lists cut, the same link once.
const source = readFileSync(new URL('../../../desktop/crates/orbit-desktop/assets/agent.js', import.meta.url), 'utf8')
const run = new Function('op', 'args', `return (${source})(op, args)`) as (op: string, args?: object) => string
const step = (op: string, args: object = {}) => JSON.parse(run(op, args)) as Record<string, unknown>
const outline = (args: object = {}) => String(step('snapshot', args).text)

beforeEach(() => {
  // the test DOM lays nothing out: every element counts as visible, except display:none
  Element.prototype.getBoundingClientRect = function (this: Element) {
    const hidden = (this as HTMLElement).closest?.('[style*="display:none"], [style*="display: none"]')
    return (hidden ? { x: 0, y: 0, left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 } : { x: 0, y: 0, left: 0, top: 0, right: 100, bottom: 20, width: 100, height: 20 }) as DOMRect
  }
  delete (window as unknown as Record<symbol, unknown>)[Symbol.for('orbit.agent.refs')]
})

test('refs stay with their element across snapshots; new elements get new numbers', () => {
  document.body.innerHTML = '<main><button id="a">Save</button><button id="b">Cancel</button></main>'
  expect(outline()).toBe('- main [ref=e1]\n- button "Save" [ref=e2]\n- button "Cancel" [ref=e3]')
  document.getElementById('a')!.insertAdjacentHTML('beforebegin', '<p>Saved.</p><button>Undo</button>')
  expect(outline()).toBe('- main [ref=e1]\n- text "Saved."\n- button "Undo" [ref=e4]\n- button "Save" [ref=e2]\n- button "Cancel" [ref=e3]')
  expect(step('click', { ref: 'e3' }).error).toBeUndefined()
})

test('a long list shows its first 20 items and a count; all: true shows every item', () => {
  document.body.innerHTML = `<ul>${Array.from({ length: 50 }, (_, i) => `<li><a href="/p/${i}">Product ${i}</a></li>`).join('')}</ul>`
  const short = outline()
  expect(short.split('\n').filter((l) => l.startsWith('- link')).length).toBe(20)
  expect(short).toContain('- … 30 more items in this list')
  expect(outline({ all: true }).split('\n').filter((l) => l.startsWith('- link')).length).toBe(50)
})

test('the same link twice is listed once; states and text near the controls show', () => {
  document.body.innerHTML = `
    <a href="/p/1"><img alt=""></a><a href="/p/1">Blue mug</a><a href="/p/1">Blue mug</a>
    <p>Ships in <b>2 days</b>.</p>
    <button aria-expanded="false">Menu</button>
    <input aria-label="Email" required aria-invalid="true">
    <input type="password" aria-label="Password" value="hunter22">`
  const text = outline()
  expect(text.match(/Blue mug/g)?.length).toBe(1)
  expect(text).toContain('- text "Ships in 2 days."')
  expect(text).toContain('- button "Menu" [ref=e3] collapsed')
  expect(text).toContain('- textbox "Email" [ref=e4] required invalid')
  expect(text).toContain('(password field: the driver types it)')
  expect(text).not.toContain('hunter22')
})

test('the outline has a size cap, and extract reads one region by its ref', () => {
  document.body.innerHTML = `<form aria-label="Search"><p>Find a product</p></form>${Array.from({ length: 300 }, (_, i) => `<p>${'Long paragraph text '.repeat(8)} ${i}</p>`).join('')}`
  const text = outline()
  expect(text.length).toBeLessThan(20_500)
  expect(text).toMatch(/- … \d+ more not shown/)
  expect(step('extract', { ref: 'e1' }).text).toBe('Find a product')
  expect(step('extract', { ref: 'e99' }).error).toContain('take a new snapshot')
})
