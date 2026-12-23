import type { Connector } from '@orbit/api/connectors'

/** The channel the Connectors page tells other tabs on when a sign-in ended (`?connect=`), like the chat card's. */
export const CONNECT_CHANNEL = 'orbit-connectors'
/** The popup window's name: the page closes itself there after a sign-in. */
export const CONNECT_WINDOW = 'orbit-connect'

/** The page that starts a sign-in in its own window: it opens the service, which comes back to Connectors. */
export const startPath = (workspaceId: string, integrationId: string, scope: 'personal' | 'team') =>
  `/settings/connectors?${new URLSearchParams({ workspace: workspaceId, start: integrationId, scope })}`

/**
 * Opens a sign-in in a popup (the chat stays as it is), or in this tab when popups are blocked. The page in it starts
 * the sign-in, and tells every tab when it ends.
 */
export function openConnect(workspaceId: string, integrationId: string, scope: 'personal' | 'team') {
  const path = startPath(workspaceId, integrationId, scope)
  if (window.open(path, CONNECT_WINDOW, 'popup,width=520,height=720')) return
  window.location.assign(path)
}

/** The next server of a bundle to sign in to after `done`: same catalog entry, not signed in for that scope yet. */
export function nextOfBundle(items: readonly Connector[], done: Connector, scope: 'personal' | 'team'): Connector | undefined {
  if (!done.catalog_id) return undefined
  return items.find((item) => item.id !== done.id && item.catalog_id === done.catalog_id && item.kind === 'mcp' &&
    !(scope === 'personal' ? item.mine : item.team))
}

/**
 * For a sign-in that starts after an await (add, then connect): opens the window now, inside the click, where browsers
 * allow it, and returns where to send it. `cancel` closes it when nothing is to sign in to.
 */
export function connectWindow() {
  const opened = window.open('about:blank', CONNECT_WINDOW, 'popup,width=520,height=720')
  return {
    go: (workspaceId: string, integrationId: string, scope: 'personal' | 'team') => {
      const path = startPath(workspaceId, integrationId, scope)
      if (opened) opened.location.href = path
      else window.location.assign(path)
    },
    cancel: () => opened?.close(),
  }
}
