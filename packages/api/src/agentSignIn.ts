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
  integrationId: string
  /** The service's name, as the card shows it. */
  integration: string
  /** The person who may sign in: the mention that starts the card. */
  driverId: string
}

/** The card of a message, when it offers the Sign in button; `null` for every other message (a member's card has none). */
export function signInCard(nonce: string | null | undefined, body: string): SignInCard | null {
  const integrationId = nonce?.startsWith('signin:') ? nonce.slice('signin:'.length).split(':')[0] : ''
  if (!integrationId) return null
  const match = /^<@([^>]+)> To go on, sign in to \*\*(.+?)\*\*\./.exec(body.trim())
  if (!match) return null
  return { integrationId, integration: match[2].replaceAll('\\*', '*'), driverId: match[1] }
}

/** Whether `viewerId` gets the button: only the driver the card names. */
export function maySignIn(card: SignInCard, viewerId: string | null): boolean {
  return viewerId !== null && card.driverId === viewerId
}

/** The card is done: the driver's sign-in from it is queued as the card's action (`GET …/messages/{id}/actions`). */
export function signedIn(sent: readonly { elementId: string }[] | undefined): boolean {
  return sent?.some((action) => action.elementId === 'sign_in') ?? false
}

/** The web page that runs the sign-in of a card, in a popup or an in-app browser; it closes itself after. */
export function signInPagePath(workspaceId: string, card: SignInCard, messageId: string): string {
  const query = new URLSearchParams({ workspace: workspaceId, integration: card.integrationId, message: messageId })
  return `/agent-sign-in?${query}`
}

/** Starts the sign-in from the card. Open `authorize_url` in the same browser; the server comes back to `/agent-sign-in`. */
export async function startCardSignIn(client: Client, workspaceId: string, integrationId: string, messageId: string): Promise<AgentIntegrationConnectStart> {
  const { data } = await client.post({
    url: `/api/v1/workspaces/${workspaceId}/agent-integrations/${integrationId}/oauth`,
    body: { message_id: messageId },
    headers: { 'Content-Type': 'application/json' },
    throwOnError: true,
  })
  return data as AgentIntegrationConnectStart
}

/** What the server's callback reports in `/agent-sign-in?outcome=`. */
export const SIGN_IN_OUTCOMES: Record<string, string> = {
  connected: 'Signed in. The agent goes on in the thread: you can close this window.',
  denied: 'The sign-in was cancelled on the service.',
  failed: 'The sign-in did not work. Try again from the card.',
  changed: 'The service changed since the sign-in started. Try again from the card.',
  session: 'The sign-in started in another session or account. Try again from the card.',
  invalid: 'The service sent back an answer Orbit cannot use. Try again from the card.',
  expired: 'The sign-in took too long. Try again from the card.',
}
