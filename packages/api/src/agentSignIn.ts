/**
 * The team agent's sign-in card: when a connected service's sign-in is missing or ended, the agent posts a message for
 * its driver with the nonce `signin:<integration_id>:…` (`apps/agent/src/integrations.ts`, `askForSignIn`). Its Sign in
 * button starts the service's shared sign-in (the same Connect as Settings, owners and admins only) bound to the card,
 * on the web page `/agent-sign-in`; after it, Orbit starts the driver's run again. Not in the OpenAPI contract, as the
 * agent's other routes.
 */
import type { Client } from './generated/client/index'
import type { AgentIntegrationConnectStart } from './agentIntegrations'

/** A sign-in card, from its message. */
export interface SignInCard {
  /** The integration (nonce `signin:<id>:…`); empty for a catalog entry the workspace has not added yet. */
  integrationId: string
  /** The catalog entry (nonce `connect:<catalog_id>:…`, Connectors); null for an integration's card. */
  catalogId: string | null
  /** The service's name. */
  integration: string
  driverId: string
  /** The driver may connect it from the card; else only an owner or admin can (the card offers "Ask an admin"). */
  canSignIn: boolean
}

/**
 * The agent's sign-in or Connect card, from its message: the nonce names the integration (`signin:`) or the catalog
 * entry (`connect:`), and the text starts with the driver's mention. "To go on, sign in to **X**." (and "To go on, add
 * and connect **X**.") can be connected by the driver; "**X** needs a sign-in…" and "**X** is not set up…" only by an
 * owner or admin. null for any other message.
 */
export function signInCard(nonce: string | null | undefined, body: string): SignInCard | null {
  const signIn = nonce?.startsWith('signin:') ? nonce.slice('signin:'.length).split(':')[0] : ''
  const catalog = nonce?.startsWith('connect:') ? nonce.slice('connect:'.length).split(':')[0] : ''
  if (!signIn && !catalog) return null
  const text = body.trim()
  const open = /^<@([^>]+)> To go on, (?:sign in to|add and connect) \*\*(.+?)\*\*\./.exec(text)
  const closed = /^<@([^>]+)> \*\*(.+?)\*\* (?:needs a sign-in|is not set up)/.exec(text)
  const match = open ?? closed
  if (!match) return null
  return {
    integrationId: signIn,
    catalogId: catalog || null,
    integration: match[2].replaceAll('\\*', '*'),
    driverId: match[1],
    canSignIn: open !== null,
  }
}

/** The viewer may connect from the card: its driver, when the card lets them. */
export function maySignIn(card: SignInCard, viewerId: string | null): boolean {
  return viewerId !== null && card.driverId === viewerId && card.canSignIn
}

/** The viewer may ask the owners and admins to connect it: the driver of a card that they cannot connect themself. */
export function mayAskAdmin(card: SignInCard, viewerId: string | null): boolean {
  return viewerId !== null && card.driverId === viewerId && !card.canSignIn
}

/** The card says that a sign-in ended (Reconnect), not that there was none. */
export function signInEnded(body: string): boolean {
  return body.includes('The sign-in has ended.') || body.includes('The last sign-in ended:')
}

export function signedIn(sent: readonly { elementId: string }[] | undefined): boolean {
  return sent?.some((action) => action.elementId === 'sign_in') ?? false
}

/** The web page that runs the sign-in of a card, in a popup or an in-app browser; it closes itself after. */
export function signInPagePath(workspaceId: string, card: SignInCard, messageId: string): string {
  const query = new URLSearchParams({ workspace: workspaceId, integration: card.integrationId, message: messageId })
  if (card.catalogId) query.set('catalog', card.catalogId)
  return `/agent-sign-in?${query}`
}

/**
 * Starts the sign-in from the card. A catalog card first adds the entry to the workspace (owners and admins); then the
 * server starts the driver's own sign-in or the team's, by the connector's connect mode, bound to the card.
 */
export async function startCardSignIn(client: Client, workspaceId: string, integrationId: string, messageId: string, catalogId?: string | null): Promise<AgentIntegrationConnectStart> {
  let id = integrationId
  if (catalogId) {
    const { data } = await client.post({ url: `/api/v1/workspaces/${workspaceId}/connectors/catalog/${encodeURIComponent(catalogId)}`, throwOnError: true })
    const added = (data as { items: { id: string }[] }).items[0]
    if (!added) return { ok: false, detail: 'This connector could not be added.' }
    id = added.id
  }
  const { data } = await client.post({
    url: `/api/v1/workspaces/${workspaceId}/agent-integrations/${id}/oauth`,
    body: { message_id: messageId },
    headers: { 'Content-Type': 'application/json' },
    throwOnError: true,
  })
  return data as AgentIntegrationConnectStart
}

export const SIGN_IN_OUTCOMES: Record<string, string> = {
  connected: 'Signed in. The agent goes on in the thread: you can close this window.',
  denied: 'The sign-in was cancelled on the service.',
  failed: 'The sign-in did not work. Try again from the card.',
  scope: 'The sign-in did not allow the access the agent needs. Try again from the card and tick every box on the consent page.',
  changed: 'The service changed since the sign-in started. Try again from the card.',
  session: 'The sign-in started in another session or account. Try again from the card.',
  invalid: 'The service sent back an answer Orbit cannot use. Try again from the card.',
  expired: 'The sign-in took too long. Try again from the card.',
}
