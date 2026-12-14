import { afterEach, beforeEach, expect, test } from 'bun:test'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { AgentBrowserPreview } from '../components/messages/AgentBrowserPreview'
import { applyBrowserEvent, resetBrowserFrames, useBrowserFrame } from './agentBrowser'

const realFetch = globalThis.fetch
beforeEach(() => {
  window.localStorage.clear()
  globalThis.fetch = (async () => Response.json({ frame: null })) as unknown as typeof fetch
})
afterEach(() => {
  cleanup()
  resetBrowserFrames()
  globalThis.fetch = realFetch
})

const frame = (more: Record<string, unknown> = {}) => ({
  type: 'frame',
  conversation_id: 'c1',
  root_message_id: 'r1',
  url: 'https://www.example.com/pricing',
  title: 'Pricing',
  step: 'Clicking on the page',
  tool: 'browser_click',
  status: 'ok',
  image: 'data:image/jpeg;base64,AAAA',
  pointer: { x: 0.5, y: 0.25 },
  at: 1,
  ...more,
})

function Run({ conversation, root, used = true }: { conversation: string; root: string | null; used?: boolean }) {
  const found = useBrowserFrame(conversation, root, used)
  return found ? <AgentBrowserPreview frame={found} working /> : <p>no preview</p>
}

const wrap = (node: ReactNode) => render(<QueryClientProvider client={new QueryClient()}>{node}</QueryClientProvider>)
const chip = () => document.querySelector<HTMLButtonElement>('[data-slot="agent-browser-chip"]')!

test("a run's message shows a compact chip for its own thread's newest frame; an end removes it", () => {
  wrap(
    <>
      <Run conversation="c1" root="r1" />
      <Run conversation="c1" root="r2" />
      <Run conversation="c2" root="r1" />
    </>,
  )
  act(() => applyBrowserEvent(frame()))
  expect(screen.getAllByText('no preview')).toHaveLength(2)
  expect(chip().textContent).toContain('example.com')
  expect(chip().textContent).toContain('Clicking on the page')
  expect(document.querySelector('[data-slot="agent-browser-live"]')).not.toBeNull()
  expect(document.querySelector('[data-slot="agent-browser-picture"]')).toBeNull()
  // a command is for the desktop app, not the preview
  act(() => applyBrowserEvent({ type: 'command', conversation_id: 'c1', id: 'x', tool: 'browser_open' }))
  act(() => applyBrowserEvent(frame({ type: 'ended' })))
  expect(screen.getAllByText('no preview')).toHaveLength(3)
})

test('a click opens the picture and closes it; the choice is remembered', async () => {
  const first = wrap(<Run conversation="c1" root="r1" />)
  act(() => applyBrowserEvent(frame()))
  fireEvent.click(chip())
  expect(chip().getAttribute('aria-expanded')).toBe('true')
  const pointer = document.querySelector<HTMLElement>('[data-slot="agent-browser-pointer"]')!
  expect(pointer.style.left).toBe('50%')
  expect(pointer.style.opacity).toBe('1')
  await act(() => new Promise((resolve) => setTimeout(resolve, 800)))
  expect(document.querySelector<HTMLElement>('[data-slot="agent-browser-pointer"]')!.style.opacity).toBe('0.35')
  first.unmount()
  wrap(<Run conversation="c1" root="r1" />)
  expect(document.querySelector('[data-slot="agent-browser-picture"]')).not.toBeNull()
  fireEvent.click(chip())
  expect(document.querySelector('[data-slot="agent-browser-picture"]')).toBeNull()
})

test('a page that did not load says so, never "chromewebdata"; a refusal says so', () => {
  wrap(<Run conversation="c1" root="r1" />)
  act(() => applyBrowserEvent(frame({ url: 'chrome-error://chromewebdata/', title: 'etm.example.com', step: 'Looking at the page' })))
  expect(chip().textContent).toContain('Page could not load')
  expect(document.body.textContent).not.toContain('chromewebdata')
  act(() => applyBrowserEvent(frame({ status: 'refused', step: 'Opening bank.example', at: 2 })))
  expect(chip().textContent).toContain('Opening bank.example · refused')
})

test('a run that started before the page loaded gets its frame from the server, once', async () => {
  const asked: string[] = []
  globalThis.fetch = (async (input: Request | string) => {
    const request = input instanceof Request ? input : new Request(input)
    asked.push(new URL(request.url).search)
    return Response.json({ frame: frame({ root_message_id: '' }) })
  }) as unknown as typeof fetch
  wrap(
    <>
      <Run conversation="c1" root={null} />
      <Run conversation="c1" root={null} />
      <Run conversation="c9" root={null} used={false} />
    </>,
  )
  await screen.findAllByText(/example\.com/)
  expect(asked.filter((search) => search.includes('conversation_id'))).toEqual(['?conversation_id=c1'])
})
