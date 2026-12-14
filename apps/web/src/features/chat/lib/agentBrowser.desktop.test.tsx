import { afterEach, expect, test } from 'bun:test'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

// The desktop app's bridge (assets/bridge.js) before the web app loads.
const actions: string[] = []
let state: Record<string, unknown> = { panelOpen: true, agentWorking: 'Donna' }
Object.defineProperty(window, '__orbitDesktop', {
  configurable: true,
  value: { getState: () => state, action: (name: string) => actions.push(name) },
})
const { AgentBrowserPreview } = await import('../components/messages/AgentBrowserPreview')
const { browserFrameOf } = await import('@orbit/api/agentBrowser')

afterEach(cleanup)

const frame = browserFrameOf({ type: 'frame', conversation_id: 'c1', url: 'https://example.com/', step: 'Reading the page', image: 'data:image/jpeg;base64,AA', at: 1 })!
const show = () => render(<QueryClientProvider client={new QueryClient()}><AgentBrowserPreview frame={frame} working /></QueryClientProvider>)

test('while the panel shows the page, only the chip; it hides the panel without stopping the agent', () => {
  window.localStorage.setItem('orbit.agentBrowserPreview.expanded.', '1')
  show()
  const chip = document.querySelector<HTMLButtonElement>('[data-slot="agent-browser-chip"]')!
  expect(chip.disabled).toBe(true)
  expect(document.querySelector('[data-slot="agent-browser-picture"]')).toBeNull()
  fireEvent.click(screen.getByText('Hide browser'))
  expect(actions).toEqual(['togglePanel'])
})

test('with the panel hidden and the agent working, the chip says so and has Show browser', () => {
  state = { panelOpen: false, agentWorking: 'Donna' }
  act(() => window.dispatchEvent(new CustomEvent('orbit-desktop')))
  show()
  expect(document.querySelector('[data-slot="agent-browser-chip"]')!.textContent).toContain('still working in the browser')
  expect(document.querySelector('[data-slot="agent-browser-live"]')!.className).toContain('animate-ping')
  expect(screen.getByText('Show browser')).toBeTruthy()
})
