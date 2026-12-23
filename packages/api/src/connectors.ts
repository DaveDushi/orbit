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
export const BRANDS = ['shopify', 'tiktok', 'stripe', 'notion', 'linear', 'sentry', 'cloudflare', 'intercom', 'github']
