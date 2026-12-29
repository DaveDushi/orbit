import type { Client } from './generated/client/index'
import type { AgentIntegrationConnection, AgentIntegrationConnectStart } from './agentIntegrations'

/**
 * Connectors (`/api/v1/workspaces/{id}/connectors`, server/internal/agent/connectors.go): the services the agents may
 * use, for each person. An integration's sign-in is the team's (one shared account, owners and admins connect it) or
 * each person's own, by its connect mode.
 */

/** team: one shared sign-in. personal: each person's own, used only in their runs. either: one's own first, else the team's. */
export type ConnectMode = 'team' | 'personal' | 'either'

export interface Connector {
  id: string
  slug: string
  name: string
  kind: 'mcp' | 'http'
  catalog_id: string | null
  connect_mode: ConnectMode
  auth_type: 'none' | 'header' | 'oauth' | 'connect'
  /** The shared sign-in. */
  team: AgentIntegrationConnection | null
  /** The caller's own sign-in. */
  mine: AgentIntegrationConnection | null
  /** The caller's role may use it (owners and admins also see the others). */
  usable: boolean
  tool_count: number
  /** Owners and admins: the agents that may use it, "default" for the default agent, else custom agents' user ids. */
  agent_ids?: string[]
}

export interface ConnectorList {
  items: Connector[]
  can_manage: boolean
  can_keep_secrets: boolean
}

export interface CatalogEntry {
  id: string
  name: string
  publisher: string
  category: string
  description: string
  reads: string[]
  asks: string[]
  connect_mode: ConnectMode
  connect_modes: ConnectMode[]
  /** The MCP servers; more than one is a bundle (one tile, one integration each). Empty with `setup`. */
  servers: { name?: string; url: string }[]
  /** "shopify": an HTTP API with the store's app (a form), not a sign-in. */
  setup?: string
  docs: string
  /** The sign-in needs the workspace's registered OAuth app of this id first (`OAuthApp.id`, e.g. "google"). */
  oauth_app?: string
}

/**
 * An authorization server whose OAuth client an owner or admin registers by hand (Google has no dynamic client
 * registration): one client ID and secret per workspace, used by every connector that signs in there.
 */
export interface OAuthApp {
  id: string
  name: string
  issuer: string
  /** Where the client is made, and the steps. */
  console: string
  docs: string
  configured: boolean
  /** What the console must list as an authorized redirect URI. */
  redirect_uri: string
  /** Owners and admins only. The secret is never sent back. */
  client_id?: string
  updated_at?: number
}

const base = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/connectors`
const json = { 'Content-Type': 'application/json' }

export async function readConnectors(client: Client, workspaceId: string): Promise<ConnectorList> {
  const { data } = await client.get({ url: base(workspaceId), throwOnError: true })
  return data as ConnectorList
}

export async function readConnectorCatalog(client: Client, workspaceId: string): Promise<CatalogEntry[]> {
  const { data } = await client.get({ url: `${base(workspaceId)}/catalog`, throwOnError: true })
  // A list the server left empty may come as null.
  return (data as { items: CatalogEntry[] }).items.map((entry) => ({ ...entry, servers: entry.servers ?? [], reads: entry.reads ?? [], asks: entry.asks ?? [] }))
}

const lowerFirst = (text: string) => text.charAt(0).toLowerCase() + text.slice(1)

/**
 * The Connect card's line of what agents do with a catalog entry: its first read and its first ask. An entry may have
 * no asks (Google Analytics only reads), and an older server may send none at all.
 */
export function catalogAbilities(entry: Pick<CatalogEntry, 'reads' | 'asks'>): string | null {
  const read = entry.reads?.[0]
  const ask = entry.asks?.[0]
  if (!read && !ask) return null
  const asks = ask ? `Asks you first: ${lowerFirst(ask)}` : 'It only reads'
  return read ? `Can: ${lowerFirst(read)} · ${asks}` : asks
}

/** Adds a catalog entry (owners and admins): one integration per server. An entry added before answers its integrations. */
export async function addCatalogEntry(client: Client, workspaceId: string, catalogId: string, connectMode?: ConnectMode): Promise<{ id: string }[]> {
  const { data } = await client.post({
    url: `${base(workspaceId)}/catalog/${encodeURIComponent(catalogId)}`,
    body: connectMode ? { connect_mode: connectMode } : {},
    headers: json,
    throwOnError: true,
  })
  return (data as { items: { id: string }[] }).items
}

/** Starts a sign-in: the caller's own (`personal`) or the team's. Open `authorize_url`; the server comes back to Connectors. */
export async function startConnect(client: Client, workspaceId: string, id: string, scope: 'personal' | 'team'): Promise<AgentIntegrationConnectStart> {
  const { data } = await client.post({ url: `${base(workspaceId)}/${id}/connect`, body: { scope }, headers: json, throwOnError: true })
  return data as AgentIntegrationConnectStart
}

export async function disconnect(client: Client, workspaceId: string, id: string, scope: 'personal' | 'team'): Promise<void> {
  await client.delete({ url: `${base(workspaceId)}/${id}/connection?scope=${scope}`, throwOnError: true })
}

export async function readOAuthApps(client: Client, workspaceId: string): Promise<OAuthApp[]> {
  const { data } = await client.get({ url: `${base(workspaceId)}/oauth-apps`, throwOnError: true })
  return (data as { items: OAuthApp[] }).items
}

/** Saves the workspace's client of an app (owners and admins). */
export async function saveOAuthApp(client: Client, workspaceId: string, appId: string, clientId: string, clientSecret: string): Promise<void> {
  await client.put({ url: `${base(workspaceId)}/oauth-apps/${encodeURIComponent(appId)}`, body: { client_id: clientId, client_secret: clientSecret }, headers: json, throwOnError: true })
}

/** Removes it: sign-ins made with it end at their next renewal. */
export async function deleteOAuthApp(client: Client, workspaceId: string, appId: string): Promise<void> {
  await client.delete({ url: `${base(workspaceId)}/oauth-apps/${encodeURIComponent(appId)}`, throwOnError: true })
}

/** Which agents may use it (owners and admins): "default" and custom agents' user ids. */
export async function setConnectorAgents(client: Client, workspaceId: string, id: string, agentIds: string[]): Promise<void> {
  await client.put({ url: `${base(workspaceId)}/${id}/agents`, body: { agent_ids: agentIds }, headers: json, throwOnError: true })
}

/** The sign-in a person's requests use, by the connect mode: their own first (not for team), then the team's. */
export function connectionFor(connector: Connector): { scope: 'personal' | 'team'; connection: AgentIntegrationConnection | null } {
  if (connector.connect_mode === 'team') return { scope: 'team', connection: connector.team }
  if (connector.connect_mode === 'personal' || connector.mine || !connector.team) return { scope: 'personal', connection: connector.mine }
  return { scope: 'team', connection: connector.team }
}

export type ConnectorState = 'ready' | 'connected' | 'ending' | 'signed_out' | 'not_connected'

const DAY = 86_400_000

/**
 * What a connector's row says for the caller: ready (no sign-in needed: an HTTP API or a fixed credential), connected,
 * ending (the sign-in ends within 14 days), signed out (a refresh was refused), or not connected.
 */
/**
 * A Google sign-in that lasts 7 days: Google's app is still in test mode ("Testing"), which ends every sign-in a week
 * after consent. Publishing the app (Google Auth Platform → Audience) ends that.
 */
export function googleTestMode(oauthApp: string | undefined, connection: AgentIntegrationConnection | null): boolean {
  if (oauthApp !== 'google' || connection?.grant_expires_at == null || connection.connected_at == null) return false
  return Math.abs(connection.grant_expires_at - connection.connected_at - 7 * 86_400_000) < 86_400_000
}

/** Where a Google app leaves test mode (Publish app). */
export const GOOGLE_AUDIENCE_URL = 'https://console.cloud.google.com/auth/audience'

export function connectorState(connector: Connector, now: number): ConnectorState {
  if (connector.kind !== 'mcp' || connector.auth_type === 'header') return 'ready'
  const { connection } = connectionFor(connector)
  if (!connection) return 'not_connected'
  if (connection.needs_reconnect) return 'signed_out'
  if (connection.grant_expires_at !== null && connection.grant_expires_at - now < 14 * DAY) return 'ending'
  return 'connected'
}

/** The catalog entry of a connector: its own, else one with the same name (a connector added by hand, like "Shopify"). */
export function catalogEntryFor(catalog: readonly CatalogEntry[] | undefined, catalogId: string | null | undefined, name: string): CatalogEntry | undefined {
  const named = name.trim().toLowerCase()
  return catalog?.find((entry) => entry.id === catalogId) ?? catalog?.find((entry) => entry.name.toLowerCase() === named)
}

/** The logo of a catalog entry (a key of the apps' brand marks), else the first letter of the name. */
export function connectorLogo(catalogId: string | null | undefined, name: string): string {
  return catalogId && BRANDS.includes(catalogId) ? catalogId : `letter:${(name.trim().charAt(0) || '?').toUpperCase()}`
}

/** Catalog entries with a brand mark in the apps (`brandLogos`). */
export const BRANDS = ['shopify', 'tiktok', 'stripe', 'notion', 'linear', 'sentry', 'cloudflare', 'intercom', 'github', 'google_analytics', 'google_search_console', 'youtube']
