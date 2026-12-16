/**
 * The web's agent browser preview store (`apps/web/src/features/chat/lib/agentBrowser.ts`) for the iPhone app: the
 * newest frame of the agent's browser per conversation, from the live socket's `agent_browser` events (only the
 * driver gets them). The app shows it read-only under the agent's message; the browser itself is in the desktop app.
 */
import { useSyncExternalStore } from 'react'
import { type BrowserFrame, browserFrameOf, frameIsFor } from '@orbit/api/agentBrowser'

import { onAccountChange } from './account-reset'

const frames = new Map<string, BrowserFrame>()
const listeners = new Set<() => void>()
onAccountChange(() => {
  frames.clear()
  for (const listener of listeners) listener()
})

export function applyBrowserEvent(event: unknown) {
  const frame = browserFrameOf(event)
  if (!frame) return
  if (frame.type === 'ended') frames.delete(frame.conversation_id)
  else frames.set(frame.conversation_id, frame)
  for (const listener of listeners) listener()
}

export function browserFrame(conversationId: string, threadRootId: string | null): BrowserFrame | null {
  const frame = frames.get(conversationId)
  return frame && frameIsFor(frame, conversationId, threadRootId) ? frame : null
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function useBrowserFrame(conversationId: string, threadRootId: string | null, enabled: boolean): BrowserFrame | null {
  const frame = useSyncExternalStore(subscribe, () => (enabled ? browserFrame(conversationId, threadRootId) : null))
  return frame
}

/** Tests: forget everything. */
export function resetBrowserFrames() {
  frames.clear()
}
