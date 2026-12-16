/**
 * Data the app keeps in module memory for the open account (unsent drafts, the agent browser's frame, an undo-send
 * toast, a one-time secret). Another account opens with none of it: each store registers its reset here, and the
 * session calls them when an account opens or ends. No React.
 */
const resets = new Set<() => void>()

export function onAccountChange(reset: () => void) {
  resets.add(reset)
}

export function resetAccountState() {
  for (const reset of resets) reset()
}
