/**
 * "Suggest a change": change requests (a bug or an idea, with an optional screenshot) that people send, and the
 * status an agent outside Orbit reports back with `orbit improvements update`. A member's request waits for an
 * installation admin (`pending_approval`). `/api/v1/improvements` is for everyone who may send,
 * `/api/v1/admin/improvements` for installation admins. Not in the OpenAPI contract, like the agent routes; see
 * `docs/improvements.md`. The text and the note are untrusted input: show them as plain text only.
 */
import type { Client } from './generated/client/index'

export type ImprovementStatus = 'pending_approval' | 'new' | 'building' | 'review' | 'live' | 'declined'

export type ImprovementCategory = 'bug' | 'idea'

export interface ImprovementContext {
  /** The URL path of the page the request was sent from. */
  path: string
  /** `WIDTHxHEIGHT` of the window. */
  viewport: string
  /** The web build's revision. */
  revision: string
}

export interface ImprovementScreenshot {
  /** Readable by the author and installation admins (cookie or bearer session). */
  url: string
  content_type: string
  bytes: number
}

export interface ImprovementRequest {
  id: string
  status: ImprovementStatus
  category: ImprovementCategory
  text: string
  context: ImprovementContext
  author: { id: string; name: string; email: string }
  /** The agent's short note. */
  note: string | null
  /** A branch, commit or address the agent gave. */
  link: string | null
  created_at: string
  updated_at: string
  screenshot: ImprovementScreenshot | null
}

export interface ImprovementSettings {
  enabled: boolean
  max_text_chars: number
  /** How many members' requests wait for an installation admin's approval. */
  pending_count: number
}

/** What the app needs to offer Suggest a change to the signed-in person. */
export interface ImprovementSenderSettings {
  /** The switch is on and this person may send (an installation admin, or a member of a workspace). */
  enabled: boolean
  /** Their requests wait for an installation admin's approval. */
  needs_approval: boolean
  max_text_chars: number
  max_screenshot_bytes: number
}

export interface NewImprovement {
  text: string
  context: ImprovementContext
  category: ImprovementCategory
  /** The workspace the app shows: the author's inbox item about status changes goes there. */
  workspaceId?: string
  /** A PNG, JPEG or WebP image (a `Blob` in a browser, an expo-file-system `File` in the app). */
  screenshot?: Blob
}

const BASE = '/api/v1/admin/improvements'
const SENDER_BASE = '/api/v1/improvements'
const JSON_BODY = { 'Content-Type': 'application/json' }

/** Image types the server accepts for a screenshot (checked again by its bytes there; never SVG). */
export const SCREENSHOT_TYPES = ['image/png', 'image/jpeg', 'image/webp'] as const

/** Why a file cannot be a screenshot, or null when it can. */
export function screenshotProblem(file: { type: string; size: number }, maxBytes: number): string | null {
  if (!(SCREENSHOT_TYPES as readonly string[]).includes(file.type)) return 'Choose a PNG, JPEG or WebP image.'
  if (file.size === 0) return 'The image is empty.'
  if (file.size > maxBytes) return `The image may have at most ${Math.floor(maxBytes / (1024 * 1024))} MB.`
  return null
}

export async function readImprovementSettings(client: Client): Promise<ImprovementSettings> {
  const { data } = await client.get({ url: `${BASE}/settings`, throwOnError: true })
  return data as ImprovementSettings
}

export async function saveImprovementSettings(client: Client, enabled: boolean): Promise<ImprovementSettings> {
  const { data } = await client.put({ url: `${BASE}/settings`, body: { enabled }, headers: JSON_BODY, throwOnError: true })
  return data as ImprovementSettings
}

/** Every request, newest first. */
export async function listImprovements(client: Client): Promise<ImprovementRequest[]> {
  const { data } = await client.get({ url: BASE, throwOnError: true })
  return (data as { items: ImprovementRequest[] }).items
}

/** Whether the signed-in person may send, and the limits. */
export async function readImprovementSenderSettings(client: Client): Promise<ImprovementSenderSettings> {
  const { data } = await client.get({ url: `${SENDER_BASE}/settings`, throwOnError: true })
  return data as ImprovementSenderSettings
}

/** My suggestions: the signed-in person's own requests, newest first. */
export async function listMyImprovements(client: Client): Promise<ImprovementRequest[]> {
  const { data } = await client.get({ url: `${SENDER_BASE}/mine`, throwOnError: true })
  return (data as { items: ImprovementRequest[] }).items
}

/** The JSON of a new request, as the server reads it. */
export function improvementBody(request: NewImprovement) {
  return {
    text: request.text,
    context: request.context,
    category: request.category,
    ...(request.workspaceId ? { workspace_id: request.workspaceId } : {}),
  }
}

/** Sends a request; with a screenshot as multipart (`request` JSON + `screenshot` image). */
export async function sendImprovement(client: Client, request: NewImprovement): Promise<ImprovementRequest> {
  const body = improvementBody(request)
  const screenshot = request.screenshot
  if (!screenshot) {
    const { data } = await client.post({ url: SENDER_BASE, body, headers: JSON_BODY, throwOnError: true })
    return data as ImprovementRequest
  }
  const { data } = await client.post({
    url: SENDER_BASE,
    body,
    bodySerializer: () => {
      const form = new FormData()
      form.append('request', JSON.stringify(body))
      // A plain Blob has no name; a browser's or the app's `File` brings its own.
      if ('name' in screenshot) form.append('screenshot', screenshot)
      else form.append('screenshot', screenshot, 'screenshot')
      return form
    },
    headers: { 'Content-Type': null },
    throwOnError: true,
  })
  return data as ImprovementRequest
}

/** The author takes back their own `pending_approval` or `new` request; an installation admin any `new` one. It
 *  becomes `declined` with the note "Withdrawn". */
export async function withdrawImprovement(client: Client, id: string): Promise<ImprovementRequest> {
  const { data } = await client.post({ url: `${SENDER_BASE}/${encodeURIComponent(id)}/withdraw`, throwOnError: true })
  return data as ImprovementRequest
}

/** An installation admin lets a member's `pending_approval` request through to the agent (`new`). */
export async function approveImprovement(client: Client, id: string): Promise<ImprovementRequest> {
  const { data } = await client.post({ url: `${BASE}/${encodeURIComponent(id)}/approve`, throwOnError: true })
  return data as ImprovementRequest
}

/** An installation admin refuses a member's `pending_approval` request, with an optional note for the author. */
export async function declineImprovement(client: Client, id: string, note: string): Promise<ImprovementRequest> {
  const { data } = await client.post({ url: `${BASE}/${encodeURIComponent(id)}/decline`, body: { note }, headers: JSON_BODY, throwOnError: true })
  return data as ImprovementRequest
}
