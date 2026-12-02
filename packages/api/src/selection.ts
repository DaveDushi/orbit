/**
 * Tick lists with "Select all" / "Clear all" and a checkbox per section (an agent's tools, services and channels).
 * A section checkbox is checked when all its items are ticked, unchecked when none are, and mixed otherwise.
 */
export type Selection = 'all' | 'some' | 'none'

/** How much of `items` is ticked in `selected`. An empty section counts as none. */
export function selectionOf(selected: readonly string[], items: readonly string[]): Selection {
  const on = items.filter((item) => selected.includes(item)).length
  return on === 0 ? 'none' : on === items.length ? 'all' : 'some'
}

/** `selected` with every one of `items` ticked (`on`) or unticked. Ticks outside `items` stay, in their order. */
export function withSelection(selected: readonly string[], items: readonly string[], on: boolean): string[] {
  const rest = selected.filter((item) => !items.includes(item))
  return on ? [...rest, ...items] : rest
}

/** A click on a section checkbox: an unchecked or mixed section gets all its items ticked, a checked one none. */
export function toggleSection(selected: readonly string[], items: readonly string[]): string[] {
  return withSelection(selected, items, selectionOf(selected, items) !== 'all')
}
