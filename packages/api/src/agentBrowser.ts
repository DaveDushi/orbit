/**
 * The agent's use of its driver's Orbit desktop browser (server/internal/agent/browser.go). The server sends the
 * driver a live event on the `agent_browser` topic after each step: a small picture of the agent's tab, its address
 * and the step, for the live preview under the agent's message (the driver's own sites: nobody else gets it). The
 * newest one per conversation is also at GET /api/v1/agent-browser/preview. The sites the driver allowed or denied
 * for agents are at /api/v1/agent-browser/sites. Not in the OpenAPI contract.
 */
import type { Client } from './generated/client/index'

/** Where the agent's pointer was: 0..1 of the picture's width and height. */
interface BrowserPoint {
  x: number
  y: number
}

/** The agent's tab after a step. `type: 'ended'`: the agent closed its tab, or the driver pressed Stop. */
export interface BrowserFrame {
  type: 'frame' | 'ended'
  conversation_id: string
  /** The run's thread root; '' for a run outside a thread. */
  root_message_id: string
  url: string
  title: string
  /** The step in plain words ("Opening example.com"). */
  step: string
  tool: string
  status: 'ok' | 'refused' | 'failed'
  /** A JPEG data URL; absent when no picture came yet. */
  image?: string
  pointer?: BrowserPoint
  /** Unix milliseconds. */
  at: number
  /** The step ran on the driver's cloud browser (Orbit → Cloud browser), not in the desktop app. */
  cloud?: boolean
}

export interface BrowserSite {
  host: string
  rule: 'allow' | 'deny'
  created_at: number
  /** "Let agents read this site's data responses" (desktop 0.1.20): on by default since 2026-12-29; off: agents ask. */
  read_data: boolean
}

/** A live `agent_browser` event that is a frame (a command event is for the desktop app only). */
export function browserFrameOf(event: unknown): BrowserFrame | null {
  const frame = event as Partial<BrowserFrame> | null
  if (!frame || (frame.type !== 'frame' && frame.type !== 'ended') || typeof frame.conversation_id !== 'string') return null
  return { root_message_id: '', url: '', title: '', step: '', tool: '', status: 'ok', at: 0, ...frame } as BrowserFrame
}

/** Whether a frame belongs to the run of a message in `conversationId` under `threadRootId` (null outside a thread). */
export function frameIsFor(frame: BrowserFrame, conversationId: string, threadRootId: string | null | undefined): boolean {
  return frame.conversation_id === conversationId && (frame.root_message_id || null) === (threadRootId || null)
}

/** The site of an address, as the preview shows it: `example.com` (no "www."); '' for anything but a web address. */
export function browserSite(url: string): string {
  try {
    const parsed = new URL(url)
    return parsed.protocol === 'https:' || parsed.protocol === 'http:' ? parsed.hostname.replace(/^www\./, '') : ''
  } catch {
    return ''
  }
}

/**
 * What the preview shows of a frame: the site, a title, and whether the page did not load. A page that did not load
 * is WebView2's own error page at `chrome-error://chromewebdata/` (desktop apps before 0.1.15 sent that address):
 * never "chromewebdata", but "Page could not load".
 */
export function frameView(frame: BrowserFrame): { site: string; title: string; failedLoad: boolean } {
  const site = browserSite(frame.url)
  const failedLoad = frame.url !== '' && site === '' || frame.title === 'Page could not load'
  return { site, title: failedLoad ? 'Page could not load' : frame.title.trim() || site || 'Browser', failedLoad }
}

/** Whether a run used the browser: one of its steps is a browser tool. */
export const usedBrowser = (steps: readonly { tool: string }[]) => steps.some((step) => step.tool.startsWith('browser_'))

export async function readBrowserPreview(client: Client, conversationId: string): Promise<BrowserFrame | null> {
  const { data } = await client.get({ url: '/api/v1/agent-browser/preview', query: { conversation_id: conversationId }, throwOnError: true })
  return browserFrameOf((data as { frame: unknown }).frame)
}

/** The person's sites, and `read_data`: their global "Agents may read sites' data responses" (on by default). */
export async function readBrowserSites(client: Client): Promise<{ sites: BrowserSite[]; read_data: boolean }> {
  const { data } = await client.get({ url: '/api/v1/agent-browser/sites', throwOnError: true })
  const answer = data as { sites: BrowserSite[]; read_data?: boolean }
  return { sites: answer.sites, read_data: answer.read_data !== false }
}

/** The global switch; off also drops the "Always allow" rules of data cards, so every site asks. */
export async function saveBrowserReadData(client: Client, on: boolean): Promise<void> {
  await client.put({ url: '/api/v1/agent-browser/read-data', body: { on }, throwOnError: true })
}

/** `readData` left out keeps the site's "read data" switch. */
export async function saveBrowserSite(client: Client, host: string, rule: 'allow' | 'deny', readData?: boolean): Promise<BrowserSite> {
  const body = readData === undefined ? { host, rule } : { host, rule, read_data: readData }
  const { data } = await client.put({ url: '/api/v1/agent-browser/sites', body, throwOnError: true })
  return data as BrowserSite
}

export async function deleteBrowserSite(client: Client, host: string): Promise<void> {
  await client.delete({ url: `/api/v1/agent-browser/sites/${encodeURIComponent(host)}`, throwOnError: true })
}

/** A routine's browser access (desktop 0.1.21): read-only steps on these sites go without a question. */
interface RoutineBrowserGrant {
  sites: string[]
  created_at?: number
}

const grantUrl = (workspaceId: string, routineId: string) =>
  `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/agent-browser/routines/${encodeURIComponent(routineId)}/grant`

export async function readRoutineBrowserGrant(client: Client, workspaceId: string, routineId: string): Promise<RoutineBrowserGrant | null> {
  const { data } = await client.get({ url: grantUrl(workspaceId, routineId), throwOnError: true })
  return (data as { grant: RoutineBrowserGrant | null }).grant
}

export async function saveRoutineBrowserGrant(client: Client, workspaceId: string, routineId: string, sites: string[]): Promise<RoutineBrowserGrant> {
  const { data } = await client.put({ url: grantUrl(workspaceId, routineId), body: { sites }, throwOnError: true })
  return (data as { grant: RoutineBrowserGrant }).grant
}

export async function deleteRoutineBrowserGrant(client: Client, workspaceId: string, routineId: string): Promise<void> {
  await client.delete({ url: grantUrl(workspaceId, routineId), throwOnError: true })
}

/** The sites of a grant as the person types them: one per line or comma-separated, without "https://" and paths. */
export function grantSitesFromText(text: string): string[] {
  const sites: string[] = []
  for (const part of text.split(/[\s,]+/)) {
    const host = part.trim().replace(/^https?:\/\//i, '').split(/[/?#]/)[0].toLowerCase().replace(/^www\./, '')
    if (host && !sites.includes(host)) sites.push(host)
  }
  return sites
}
