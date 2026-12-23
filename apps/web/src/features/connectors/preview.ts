import { useSyncExternalStore } from 'react'

/**
 * PROTOTYPE (design: `.ai/connectors-ux.md`). The Connectors gallery, the connect card in chat and the agent access
 * toggles run on mock data in this browser only: nothing here calls the server. Turn it on in the console with
 * `localStorage.setItem('orbit.connectorsPreview', '1')` and reload; `connectorsPreviewReset()` gives the demo state.
 */
const FLAG_KEY = 'orbit.connectorsPreview'
const STATE_KEY = 'orbit.connectorsPreview.state'

export function connectorsPreview(): boolean {
  try {
    return localStorage.getItem(FLAG_KEY) === '1'
  } catch {
    return false
  }
}

/**
 * PROTOTYPE. In the product the agent's message carries the card (like today's `signin:` nonce); here a marker at the
 * end of a message stands for it: `[[connect:gmail]]` or `[[reconnect:tiktok]]`.
 */
const MARKER = /\s*\[\[(connect|reconnect):([a-z0-9-]+)\]\]\s*$/

export function previewConnectMarker(body: string): { kind: 'connect' | 'reconnect'; connectorId: string } | null {
  if (!connectorsPreview()) return null
  const match = MARKER.exec(body)
  return match ? { kind: match[1] as 'connect' | 'reconnect', connectorId: match[2] } : null
}

export function withoutConnectMarker(text: string): string {
  return connectorsPreview() ? text.replace(MARKER, '') : text
}

export type ConnectorCategory = 'Orbit' | 'Commerce' | 'Marketing' | 'Productivity' | 'Developer' | 'Finance' | 'Support'
/** Who signs in: each person with their own account, one shared account for the team, or either (chosen at connect). */
export type ConnectorMode = 'personal' | 'team' | 'either'
export type ConnectionScope = 'personal' | 'team'

export interface Connector {
  id: string
  name: string
  publisher: string
  category: ConnectorCategory
  /** A key of `BRAND_LOGOS`, or `orbit:<icon>` for a built-in Orbit app. */
  logo: string
  blurb: string
  /** What agents do without a question, in plain words. */
  reads: string[]
  /** What agents do only after a yes in the thread. */
  asks: string[]
  mode: ConnectorMode
  /** Part of Orbit: always on, no sign-in. */
  builtIn?: boolean
  /** A remote MCP server that someone added by URL. */
  custom?: boolean
  url?: string
}

export interface Connection {
  connectorId: string
  scope: ConnectionScope
  account: string
  connectedAt: number
  /** `expiring`: the sign-in ends soon. `expired`: the service refused the refresh, only Reconnect helps. */
  status: 'ok' | 'expiring' | 'expired'
  endsAt?: number
  lastUsedAt?: number
  /** The agents that may use it. */
  agents: string[]
}

export interface PreviewAgent {
  id: string
  name: string
  role: string
  color: string
}

export const PREVIEW_AGENTS: PreviewAgent[] = [
  { id: 'donna', name: 'Donna', role: 'Default agent', color: 'bg-pink-500' },
  { id: 'nora', name: 'Nora', role: 'Shipments routine', color: 'bg-sky-500' },
  { id: 'max', name: 'Max', role: 'Support inbox', color: 'bg-amber-500' },
]

export const CATALOG: Connector[] = [
  { id: 'orbit-mail', name: 'Mail', publisher: 'Orbit', category: 'Orbit', logo: 'orbit:mail', blurb: 'Read, sort and draft replies in your Orbit mailboxes.', reads: ['Search and read mail you can see', 'Read labels and threads'], asks: ['Send or schedule a reply', 'Move mail to Trash'], mode: 'personal', builtIn: true },
  { id: 'orbit-drive', name: 'Drive', publisher: 'Orbit', category: 'Orbit', logo: 'orbit:drive', blurb: 'Find, read and file documents in the workspace Drive.', reads: ['Find and read files you can open'], asks: ['Upload, move or share files', 'Delete files'], mode: 'personal', builtIn: true },
  { id: 'orbit-tasks', name: 'Tasks & Docs', publisher: 'Orbit', category: 'Orbit', logo: 'orbit:tasks', blurb: 'Create and update tasks, write and edit docs.', reads: ['Read tasks, comments and docs you can see'], asks: ['Delete tasks or docs'], mode: 'personal', builtIn: true },
  { id: 'shopify', name: 'Shopify', publisher: 'Shopify', category: 'Commerce', logo: 'shopify', blurb: 'Orders, products, stock and the blog of your store.', reads: ['Look up orders and customers', 'Read products, prices and stock'], asks: ['Change products, prices or stock', 'Refund or cancel orders', 'Publish blog posts'], mode: 'team' },
  { id: 'gmail', name: 'Gmail', publisher: 'Google', category: 'Productivity', logo: 'gmail', blurb: 'Search your Gmail and draft replies.', reads: ['Search and read your mail'], asks: ['Send mail', 'Delete or archive mail'], mode: 'personal' },
  { id: 'googledrive', name: 'Google Drive', publisher: 'Google', category: 'Productivity', logo: 'googledrive', blurb: 'Find and read Docs, Sheets and files.', reads: ['Search and read your files'], asks: ['Create, edit or share files'], mode: 'personal' },
  { id: 'googlecalendar', name: 'Google Calendar', publisher: 'Google', category: 'Productivity', logo: 'googlecalendar', blurb: 'See free time and plan meetings.', reads: ['Read your events and free time'], asks: ['Create, move or cancel events'], mode: 'personal' },
  { id: 'github', name: 'GitHub', publisher: 'GitHub', category: 'Developer', logo: 'github', blurb: 'Issues, pull requests and code of your repositories.', reads: ['Read repositories, issues and pull requests'], asks: ['Open or comment on issues and pull requests', 'Merge pull requests'], mode: 'either' },
  { id: 'tiktok', name: 'TikTok Social', publisher: 'TikTok', category: 'Marketing', logo: 'tiktok', blurb: 'Videos, comments and stats of the brand account.', reads: ['Read videos, comments and stats'], asks: ['Reply to or hide comments'], mode: 'team' },
  { id: 'klaviyo', name: 'Klaviyo', publisher: 'Klaviyo', category: 'Marketing', logo: 'letter:K', blurb: 'Email flows, campaigns and lists.', reads: ['Read campaigns, flows and metrics'], asks: ['Change lists or send campaigns'], mode: 'team' },
  { id: 'hubspot', name: 'HubSpot', publisher: 'HubSpot', category: 'Marketing', logo: 'hubspot', blurb: 'Contacts, deals and companies in your CRM.', reads: ['Read contacts, deals and notes'], asks: ['Create or change records'], mode: 'either' },
  { id: 'notion', name: 'Notion', publisher: 'Notion', category: 'Productivity', logo: 'notion', blurb: 'Search and read pages and databases.', reads: ['Search and read pages you can see'], asks: ['Create or edit pages'], mode: 'personal' },
  { id: 'slack', name: 'Slack', publisher: 'Slack', category: 'Productivity', logo: 'slack', blurb: 'Search messages and post in channels.', reads: ['Search messages you can see'], asks: ['Post messages'], mode: 'personal' },
  { id: 'linear', name: 'Linear', publisher: 'Linear', category: 'Developer', logo: 'linear', blurb: 'Issues, projects and cycles.', reads: ['Read issues and projects'], asks: ['Create or change issues'], mode: 'personal' },
  { id: 'sentry', name: 'Sentry', publisher: 'Sentry', category: 'Developer', logo: 'sentry', blurb: 'Errors and performance of your apps.', reads: ['Read issues and events'], asks: ['Resolve or assign issues'], mode: 'team' },
  { id: 'cloudflare', name: 'Cloudflare', publisher: 'Cloudflare', category: 'Developer', logo: 'cloudflare', blurb: 'DNS, Workers and analytics of your zones.', reads: ['Read zones, DNS and analytics'], asks: ['Change DNS or deploy Workers'], mode: 'team' },
  { id: 'stripe', name: 'Stripe', publisher: 'Stripe', category: 'Finance', logo: 'stripe', blurb: 'Payments, customers and invoices.', reads: ['Read payments, customers and invoices'], asks: ['Refund payments or send invoices'], mode: 'team' },
  { id: 'quickbooks', name: 'QuickBooks', publisher: 'Intuit', category: 'Finance', logo: 'quickbooks', blurb: 'Invoices, bills and reports.', reads: ['Read invoices, bills and reports'], asks: ['Create or change invoices and bills'], mode: 'team' },
  { id: 'intercom', name: 'Intercom', publisher: 'Intercom', category: 'Support', logo: 'intercom', blurb: 'Customer conversations and help articles.', reads: ['Read conversations and articles'], asks: ['Reply to customers'], mode: 'team' },
  { id: 'figma', name: 'Figma', publisher: 'Figma', category: 'Developer', logo: 'figma', blurb: 'Read designs, frames and comments.', reads: ['Read files and comments'], asks: ['Post comments'], mode: 'personal' },
]

export const CATEGORIES: ConnectorCategory[] = ['Orbit', 'Commerce', 'Marketing', 'Productivity', 'Developer', 'Finance', 'Support']

const DAY = 86_400_000

interface PreviewState {
  connections: Connection[]
  custom: Connector[]
}

function demoState(now = Date.now()): PreviewState {
  return {
    connections: [
      { connectorId: 'shopify', scope: 'team', account: 'wellrox.myshopify.com', connectedAt: now - 40 * DAY, status: 'ok', lastUsedAt: now - 12 * 60_000, agents: ['donna', 'nora', 'max'] },
      { connectorId: 'github', scope: 'personal', account: '@DaveDushi', connectedAt: now - 20 * DAY, status: 'ok', lastUsedAt: now - 3 * 3_600_000, agents: ['donna'] },
      { connectorId: 'tiktok', scope: 'team', account: '@wellrox_brand', connectedAt: now - 355 * DAY, status: 'expired', endsAt: now - 2 * DAY, agents: ['donna'] },
      { connectorId: 'stripe', scope: 'team', account: 'Wellrox Ltd', connectedAt: now - 80 * DAY, status: 'expiring', endsAt: now + 9 * DAY, lastUsedAt: now - DAY, agents: ['donna', 'max'] },
    ],
    custom: [],
  }
}

let cache: PreviewState | null = null
const listeners = new Set<() => void>()

function read(): PreviewState {
  if (cache) return cache
  try {
    const saved = localStorage.getItem(STATE_KEY)
    cache = saved ? (JSON.parse(saved) as PreviewState) : demoState()
  } catch {
    cache = demoState()
  }
  return cache
}

function write(next: PreviewState) {
  cache = next
  try {
    localStorage.setItem(STATE_KEY, JSON.stringify(next))
  } catch {
    // a full or blocked storage keeps the change for this page only
  }
  listeners.forEach((listener) => listener())
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function usePreviewState(): PreviewState {
  return useSyncExternalStore(subscribe, read)
}

export function allConnectors(state: PreviewState): Connector[] {
  return [...CATALOG, ...state.custom]
}

export function connectionOf(state: PreviewState, connectorId: string): Connection | undefined {
  return state.connections.find((connection) => connection.connectorId === connectorId)
}

/** The account a mock sign-in returns, by who signs in. */
function mockAccount(connector: Connector, scope: ConnectionScope): string {
  if (connector.id === 'shopify') return 'wellrox.myshopify.com'
  if (connector.id === 'tiktok') return '@wellrox_brand'
  if (connector.id === 'github') return scope === 'team' ? '@wellrox' : '@DaveDushi'
  if (connector.custom) return scope === 'team' ? 'Wellrox team' : 'test@example.com'
  return scope === 'team' ? 'team@wellrox.com' : 'test@example.com'
}

export const previewActions = {
  connect(connector: Connector, scope: ConnectionScope) {
    const state = read()
    const old = connectionOf(state, connector.id)
    const connection: Connection = { connectorId: connector.id, scope, account: old?.account ?? mockAccount(connector, scope), connectedAt: Date.now(), status: 'ok', lastUsedAt: undefined, agents: old?.agents ?? ['donna'] }
    write({ ...state, connections: [...state.connections.filter((item) => item.connectorId !== connector.id), connection] })
  },
  disconnect(connectorId: string) {
    const state = read()
    write({ ...state, connections: state.connections.filter((item) => item.connectorId !== connectorId) })
  },
  setAgent(connectorId: string, agentId: string, on: boolean) {
    const state = read()
    write({ ...state, connections: state.connections.map((item) => (item.connectorId !== connectorId ? item : { ...item, agents: on ? [...new Set([...item.agents, agentId])] : item.agents.filter((id) => id !== agentId) })) })
  },
  addCustom(name: string, url: string): Connector {
    const state = read()
    const connector: Connector = { id: `custom-${Date.now()}`, name, publisher: new URL(url).host, category: 'Developer', logo: `letter:${name.charAt(0).toUpperCase()}`, blurb: 'A remote MCP server added by URL.', reads: ['Tools the server marks read-only'], asks: ['Every other tool'], mode: 'either', custom: true, url }
    write({ ...state, custom: [...state.custom, connector] })
    return connector
  },
}

/** Back to the demo state (console: `connectorsPreviewReset()`). */
export function connectorsPreviewReset() {
  write(demoState())
}

if (typeof window !== 'undefined') (window as unknown as Record<string, unknown>).connectorsPreviewReset = connectorsPreviewReset

/** `Ends in 9 days`, `Ended 2 days ago`, `Used 12 min ago`. */
export function ago(ms: number, now = Date.now()): string {
  const diff = Math.abs(now - ms)
  const unit = diff < 3_600_000 ? [60_000, 'min'] : diff < DAY ? [3_600_000, 'h'] : [DAY, 'day']
  const count = Math.max(1, Math.round(diff / (unit[0] as number)))
  const label = unit[1] === 'day' ? (count === 1 ? 'day' : 'days') : unit[1]
  return `${count} ${label}`
}
