import { afterEach, expect, test } from 'bun:test'
import { applyBrowserEvent, browserFrame, resetBrowserFrames } from './agent-browser'

afterEach(resetBrowserFrames)

test("the agent's browser frames go to their run's message, and an end removes them", () => {
  applyBrowserEvent({ type: 'command', conversation_id: 'c1', id: 'x' })
  expect(browserFrame('c1', null)).toBeNull()
  applyBrowserEvent({ type: 'frame', conversation_id: 'c1', root_message_id: 'r1', url: 'https://example.com/', image: 'data:image/jpeg;base64,AA', at: 1 })
  expect(browserFrame('c1', 'r1')?.url).toBe('https://example.com/')
  expect(browserFrame('c1', null)).toBeNull()
  expect(browserFrame('c2', 'r1')).toBeNull()
  applyBrowserEvent({ type: 'ended', conversation_id: 'c1', root_message_id: 'r1' })
  expect(browserFrame('c1', 'r1')).toBeNull()
})
