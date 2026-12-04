/**
 * The Modals shown inside another Modal (a sheet or dialog opened from the drawer), by id. iOS presents such a Modal
 * on top of the outer one, and dismissing the outer one while it is still up dismisses only the inner one: the outer
 * Modal stays, invisible, over the whole app and takes every touch (the app looks frozen until it is closed). So the
 * outer Modal stays until this set is empty. A set, not a count: a report that comes twice, or a dismissal reported
 * after the Modal unmounted, does not change it again.
 */
export function nestedModalChange(open: ReadonlySet<string>, id: string, shown: boolean): ReadonlySet<string> {
  if (open.has(id) === shown) return open
  const next = new Set(open)
  if (shown) next.add(id)
  else next.delete(id)
  return next
}

/** The outer Modal shows while it is open, and after that until every Modal inside it has gone. */
export const outerModalVisible = (open: boolean, nested: ReadonlySet<string>) => open || nested.size > 0
