import { useEffect, useSyncExternalStore } from 'react'
import { type BrowserFrame, browserFrameOf, frameIsFor, readBrowserPreview } from '@orbit/api/agentBrowser'
import { apiClient } from '@/api/client'

/**
 * The newest frame of the agent's browser for each conversation: the live socket's `agent_browser` events
 * (`httpClient.ts`), and the preview route for a run that started before the page loaded. The live socket also hands
 * every event to the desktop app's bridge as the `orbit-agent-browser` window event (the commands are for it).
 */
const frames = new Map<string, BrowserFrame>()
const listeners = new Set<() => void>()
const asked = new Set<string>()

export const AGENT_BROWSER_EVENT = 'orbit-agent-browser'

export function applyBrowserEvent(event: unknown) {
  const frame = browserFrameOf(event)
  if (!frame) return
  if (frame.type === 'ended') frames.delete(frame.conversation_id)
  else frames.set(frame.conversation_id, frame)
  for (const listener of listeners) listener()
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

/** The run's newest frame: of `conversationId`, in the thread `threadRootId`; asks the server once when it has none. */
export function useBrowserFrame(conversationId: string, threadRootId: string | null, enabled: boolean): BrowserFrame | null {
  const frame = useSyncExternalStore(subscribe, () => frames.get(conversationId) ?? null, () => null)
  useEffect(() => {
    if (!enabled || frames.has(conversationId) || asked.has(conversationId)) return
    asked.add(conversationId)
    readBrowserPreview(apiClient, conversationId).then((found) => {
      if (found && !frames.has(conversationId)) applyBrowserEvent(found)
    }, () => asked.delete(conversationId))
  }, [conversationId, enabled])
  return enabled && frame && frameIsFor(frame, conversationId, threadRootId) ? frame : null
}

/** Tests: forget everything. */
export function resetBrowserFrames() {
  frames.clear()
  asked.clear()
}
