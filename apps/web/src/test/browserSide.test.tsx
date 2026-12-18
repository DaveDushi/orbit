import { afterEach, beforeEach, expect, test } from 'bun:test'
import { act } from '@testing-library/react'
import { sideRange, sideShare, sideWidth, storedSideShare, SIDE_SHARE_KEY } from '@/features/browser/sideLayout'
import { browserBeside, browserOpened, useBrowserReplaced, useSidePane } from '@/features/browser/sidePanes'
import type { DesktopAppState, DesktopBrowserMessage } from '@/lib/desktopApp'
import { render } from './render'

// The desktop app's browser beside a page: a width the person drags (a share of the content area), and at most one
// side pane next to the page, so the browser and a thread, Comments or the Ask panel replace each other.

test('the browser width: half by default, at least 320 px, at most 70% of the content area', () => {
  expect(sideWidth(1276, 0.5)).toBe(638)
  expect(sideWidth(1276, 0.1)).toBe(320)
  expect(sideWidth(1276, 0.95)).toBe(893)
  expect(sideWidth(1276, Number.NaN)).toBe(638)
  // a small content area keeps the minimum
  expect(sideWidth(400, 0.5)).toBe(320)
  expect(sideRange(1276)).toEqual({ min: 320, max: 893, initial: 638 })
})

test('a dragged width is remembered as a share in the range; a bad stored value means half', () => {
  expect(sideShare(1000, 400)).toBe(0.4)
  expect(sideShare(1000, 100)).toBe(0.32)
  expect(sideShare(1000, 990)).toBe(0.7)
  expect(storedSideShare({ getItem: () => '0.42' })).toBe(0.42)
  for (const bad of [null, '', 'x', '0', '1.5', '-1']) expect(storedSideShare({ getItem: () => bad })).toBe(0.5)
  expect(SIDE_SHARE_KEY).toBe('orbit:browser:side_share')
})

let state: DesktopAppState
let sent: DesktopBrowserMessage[]
const base = { app: '0.1.28', os: 'windows', autostart: false, autostartLabel: '', update: null, updating: false, install: true, browserArea: true }
const tick = () => act(() => new Promise((resolve) => setTimeout(resolve, 5)))

beforeEach(() => {
  state = { ...base, panelOpen: true, panelMode: 'side' }
  sent = []
  ;(window as unknown as { __orbitDesktop: unknown }).__orbitDesktop = {
    getState: () => state,
    browser: (message: DesktopBrowserMessage) => {
      sent.push(message)
      if (message.op === 'mode') state = { ...state, panelOpen: message.mode !== 'hide', panelMode: message.mode === 'hide' ? state.panelMode : message.mode }
    },
  }
})
afterEach(() => {
  delete (window as unknown as { __orbitDesktop?: unknown }).__orbitDesktop
})

function Page({ open, onClose }: { open: boolean; onClose: () => void }) {
  useSidePane(open, onClose)
  return <span data-replaced={String(useBrowserReplaced())} />
}

test('the browser counts as beside the page only open in side mode', () => {
  expect(browserBeside({ ...base, panelOpen: true, panelMode: 'side' })).toBe(true)
  expect(browserBeside({ ...base, panelOpen: true, panelMode: 'full' })).toBe(false)
  expect(browserBeside({ ...base, panelOpen: false, panelMode: 'side' })).toBe(false)
  expect(browserBeside({ ...base, browserArea: false, panelOpen: true })).toBe(false)
  expect(browserBeside(null)).toBe(false)
})

test('a side pane that opens hides the browser beside the page; closing it brings the browser back', async () => {
  let closed = 0
  const view = render(<Page open={false} onClose={() => closed++} />)
  expect(sent).toEqual([])
  view.rerender(<Page open onClose={() => closed++} />)
  expect(sent).toEqual([{ op: 'mode', mode: 'hide' }])
  expect(view.container.querySelector('span')?.dataset.replaced).toBe('true')
  view.rerender(<Page open={false} onClose={() => closed++} />)
  await tick()
  expect(sent.at(-1)).toEqual({ op: 'mode', mode: 'side' })
  expect(view.container.querySelector('span')?.dataset.replaced).toBe('false')
  expect(closed).toBe(0)
})

test('a pane that mounts again at once (a new page) keeps the browser hidden', async () => {
  const view = render(<Page open onClose={() => {}} />)
  view.unmount()
  render(<Page open onClose={() => {}} />)
  await tick()
  expect(sent).toEqual([{ op: 'mode', mode: 'hide' }])
})

test('the browser shown beside the page again closes the open side pane; in full mode it does not', async () => {
  let closed = 0
  render(<Page open onClose={() => closed++} />)
  act(() => browserOpened(false))
  expect(closed).toBe(0)
  act(() => browserOpened(true))
  expect(closed).toBe(1)
  await tick()
})

test('a side pane does nothing while the browser is hidden or in full mode', async () => {
  state = { ...base, panelOpen: false, panelMode: 'side' }
  const view = render(<Page open onClose={() => {}} />)
  view.unmount()
  state = { ...base, panelOpen: true, panelMode: 'full' }
  render(<Page open onClose={() => {}} />)
  await tick()
  expect(sent).toEqual([])
})
