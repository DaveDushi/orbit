import { afterEach, expect, test } from 'bun:test'
import { act, cleanup, render, screen } from '@testing-library/react'
import { AgentBrowserPreview } from '../components/messages/AgentBrowserPreview'
import { applyBrowserEvent, resetBrowserFrames, useBrowserFrame } from './agentBrowser'

const realFetch = globalThis.fetch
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

/** The preview of a run's message, as MessageBody shows it. */
function Run({ conversation, root, used = true }: { conversation: string; root: string | null; used?: boolean }) {
  const found = useBrowserFrame(conversation, root, used)
  return found ? <AgentBrowserPreview frame={found} working /> : <p>no preview</p>
}

test("a run's message shows its own thread's newest frame, and an end removes it", async () => {
  globalThis.fetch = (async () => Response.json({ frame: null })) as unknown as typeof fetch
  render(
    <>
      <Run conversation="c1" root="r1" />
      <Run conversation="c1" root="r2" />
      <Run conversation="c2" root="r1" />
    </>,
  )
  expect(screen.getAllByText('no preview')).toHaveLength(3)
  act(() => applyBrowserEvent(frame()))
  expect(screen.getByRole('img').getAttribute('alt')).toBe("The agent's browser at example.com")
  expect(screen.getAllByText('no preview')).toHaveLength(2)
  expect(screen.getByText('Clicking on the page')).toBeTruthy()
  // A command is for the desktop app, not the preview.
  act(() => applyBrowserEvent({ type: 'command', conversation_id: 'c1', id: 'x', tool: 'browser_open' }))
  expect(screen.getAllByRole('img')).toHaveLength(1)
  act(() => applyBrowserEvent(frame({ type: 'ended' })))
  expect(screen.getAllByText('no preview')).toHaveLength(3)
})

test('a refusal keeps the picture and says so; the pointer fades after its step', async () => {
  globalThis.fetch = (async () => Response.json({ frame: null })) as unknown as typeof fetch
  render(<Run conversation="c1" root="r1" />)
  act(() => applyBrowserEvent(frame({ status: 'refused', step: 'Opening bank.example' })))
  expect(screen.getByText(/Opening bank\.example · refused/)).toBeTruthy()
  const pointer = document.querySelector<HTMLElement>('[data-slot="agent-browser-pointer"]')!
  expect(pointer.style.left).toBe('50%')
  expect(pointer.style.opacity).toBe('1')
  await act(() => new Promise((resolve) => setTimeout(resolve, 800)))
  expect(document.querySelector<HTMLElement>('[data-slot="agent-browser-pointer"]')!.style.opacity).toBe('0.35')
  // The next step's pointer is bright again.
  act(() => applyBrowserEvent(frame({ at: 2, pointer: { x: 0.1, y: 0.9 } })))
  expect(document.querySelector<HTMLElement>('[data-slot="agent-browser-pointer"]')!.style.opacity).toBe('1')
})

test('a run that started before the page loaded gets its frame from the server, once', async () => {
  const asked: string[] = []
  globalThis.fetch = (async (input: Request | string) => {
    const request = input instanceof Request ? input : new Request(input)
    asked.push(new URL(request.url).search)
    return Response.json({ frame: frame({ root_message_id: '' }) })
  }) as unknown as typeof fetch
  render(
    <>
      <Run conversation="c1" root={null} />
      <Run conversation="c1" root={null} />
      <Run conversation="c9" root={null} used={false} />
    </>,
  )
  await screen.findAllByRole('img')
  expect(asked).toEqual(['?conversation_id=c1'])
})
