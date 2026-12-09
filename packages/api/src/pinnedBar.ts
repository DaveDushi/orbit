/**
 * The pinned bar of a conversation (web and iPhone): a thin bar under the header with the pin it shows (the newest
 * first), "N pinned" and a close button. The preview walks through the pins, newest first. Closing the bar hides it for
 * this person in this conversation (kept on the device) until a message is pinned that was not pinned when they closed
 * it. Pins are listed newest message first (GET …/pins).
 */

/** The device storage key of the pins that were there when the person closed the bar (Secure Store allows only letters, digits, `.`, `-` and `_`). */
export function pinnedBarKey(workspaceId: string, userId: string, conversationId: string): string {
  return `orbit.chat.pinned-bar-closed.${workspaceId}.${userId}.${conversationId}`
}

/** The stored ids, or `null` when the bar was never closed (or the value is not a list of ids). */
export function parseClosedPins(raw: string | null | undefined): string[] | null {
  if (!raw) return null
  try {
    const value: unknown = JSON.parse(raw)
    return Array.isArray(value) && value.every((item) => typeof item === 'string') ? value : null
  } catch {
    return null
  }
}

/** The bar shows when the conversation has pins and one of them was not pinned when the person closed the bar. */
export function pinnedBarVisible(pinIds: readonly string[], closed: readonly string[] | null): boolean {
  if (pinIds.length === 0) return false
  return closed === null || pinIds.some((id) => !closed.includes(id))
}

/** The pin the bar shows: `currentId` while it is still pinned, else the newest. */
export function shownPinId(pinIds: readonly string[], currentId: string | null): string | null {
  return currentId !== null && pinIds.includes(currentId) ? currentId : (pinIds[0] ?? null)
}

/** The pin after the shown one, and the newest again after the oldest. */
export function nextPinId(pinIds: readonly string[], currentId: string | null): string | null {
  const shown = shownPinId(pinIds, currentId)
  if (shown === null) return null
  return pinIds[(pinIds.indexOf(shown) + 1) % pinIds.length] ?? null
}

/** After the pins change: a pin that was not there before is shown; else the shown pin stays. */
export function pinAfterChange(before: readonly string[], after: readonly string[], currentId: string | null): string | null {
  return after.find((id) => !before.includes(id)) ?? currentId
}
