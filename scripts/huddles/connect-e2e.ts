#!/usr/bin/env bun
/**
 * How long a huddle takes to connect, step by step (`.ai/huddles.md` 5e): two headless browsers with fake devices
 * start and join a huddle through the real Cloudflare Realtime app, several rounds, and print each person's timeline
 * from the click (API calls, microphone, ICE gathering, connection, first audio sent and received) and the medians.
 * It needs a fresh Orbit test instance with the web app (never production: it makes the first account).
 *
 *   E2E_URL=http://127.0.0.1:4757 E2E_SETUP_TOKEN=… E2E_CF_APP_ID=… E2E_CF_APP_SECRET_FILE=… \
 *     [E2E_CF_TURN_ID=… E2E_CF_TURN_TOKEN_FILE=…] [E2E_RELAY=1] [E2E_ROUNDS=5] bun scripts/huddles/connect-e2e.ts
 *
 * Or through `/root/ops/huddles/run-e2e.sh` with `E2E_SCRIPT=scripts/huddles/connect-e2e.ts`.
 */
import { randomBytes } from 'node:crypto'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'
import { chromium, type Page } from 'playwright'

const BASE = process.env.E2E_URL ?? ''
const setupToken = process.env.E2E_SETUP_TOKEN ?? ''
const appId = process.env.E2E_CF_APP_ID ?? ''
const secretOf = (name: string) => (process.env[name] ? readFileSync(process.env[name]!, 'utf8').trim() : '')
const appSecret = secretOf('E2E_CF_APP_SECRET_FILE')
const turnId = process.env.E2E_CF_TURN_ID ?? ''
const turnToken = secretOf('E2E_CF_TURN_TOKEN_FILE')
const relayOnly = process.env.E2E_RELAY === '1'
const rounds = Number(process.env.E2E_ROUNDS ?? 5)
if (!BASE || !setupToken || !appId || !appSecret) throw new Error('E2E_URL, E2E_SETUP_TOKEN, E2E_CF_APP_ID and E2E_CF_APP_SECRET_FILE are needed')

function chromiumPath(): string | undefined {
  if (process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE) return process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE
  const cache = join(homedir(), '.cache', 'ms-playwright')
  if (!existsSync(cache)) return undefined
  return readdirSync(cache)
    .filter((name) => name.startsWith('chromium_headless_shell-'))
    .sort()
    .map((name) => join(cache, name, 'chrome-headless-shell-linux64', 'chrome-headless-shell'))
    .filter(existsSync)
    .at(-1)
}

function session() {
  let cookie = ''
  return async function api<T = Record<string, unknown>>(method: string, path: string, body?: unknown): Promise<T> {
    const response = await fetch(`${BASE}${path}`, {
      method,
      headers: { 'content-type': 'application/json', origin: BASE, 'x-orbit-contract': 'orbit-api-v1', ...(cookie ? { cookie } : {}) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const setCookie = response.headers.get('set-cookie')
    if (setCookie) cookie = setCookie.split(';')[0]
    const text = await response.text()
    if (!response.ok) throw new Error(`${method} ${path} → ${response.status}: ${text.slice(0, 300)}`)
    return (text ? JSON.parse(text) : undefined) as T
  }
}

// ---- the instance: two people in a private channel
const password = () => randomBytes(18).toString('base64url')
const people = [
  { name: 'Ada Admin', email: 'ada@huddle-e2e.test', password: password() },
  { name: 'Ben Member', email: 'ben@huddle-e2e.test', password: password() },
]
const admin = session()
await admin('POST', '/api/v1/setup/complete', { token: setupToken, email: people[0].email, display_name: people[0].name, password: people[0].password })
const workspace = await admin<{ id?: string; workspace?: { id: string } }>('POST', '/api/v1/workspaces', { name: 'Huddle timing' })
const ws = `/api/v1/workspaces/${workspace.id ?? workspace.workspace!.id}`
const invitation = await admin<{ url?: string }>('POST', `${ws}/invitations`, { email: people[1].email, role: 'member', delivery: 'manual' })
await session()('POST', '/api/v1/workspaces/invitations/accept', {
  token: new URL(invitation.url ?? '', BASE).searchParams.get('token') ?? '',
  email: people[1].email,
  display_name: people[1].name,
  password: people[1].password,
})
const members = await admin<{ items?: { user_id: string; email: string }[] } | { user_id: string; email: string }[]>('GET', `${ws}/members`)
const benId = (Array.isArray(members) ? members : (members.items ?? [])).find((item) => item.email === people[1].email)!.user_id
const channelId = (await admin<{ result: { id: string } }>('POST', `${ws}/chat/conversations`, { name: 'calls', kind: 'private', member_ids: [benId] })).result.id
await admin('PUT', '/api/v1/admin/settings/huddles', { app_id: appId, app_secret: appSecret, ...(turnId ? { turn_key_id: turnId, turn_key_token: turnToken } : {}) })

const browser = await chromium.launch({
  executablePath: chromiumPath(),
  args: [
    '--use-fake-device-for-media-stream',
    '--use-fake-ui-for-media-stream',
    '--autoplay-policy=no-user-gesture-required',
    ...(relayOnly ? ['--force-webrtc-ip-handling-policy=disable_non_proxied_udp', '--webrtc-ip-handling-policy=disable_non_proxied_udp'] : []),
  ],
})

/** Marks every step of the page's huddle in `window.__marks` as `[Date.now(), text]`. */
function tracer() {
  const marks: [number, string][] = []
  const w = window as unknown as { __marks: [number, string][] }
  w.__marks = marks
  const mark = (text: string) => w.__marks.push([Date.now(), text])
  const nativeFetch = window.fetch.bind(window)
  window.fetch = async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    const route = /\/chat\/(?:conversations\/[^/]+\/huddle$|huddles\/[^/]+\/([a-z]+))/.exec(new URL(url, location.href).pathname)
    if (!route) return nativeFetch(input, init)
    const name = route[1] ?? 'join'
    mark(`api ${name} →`)
    const response = await nativeFetch(input, init)
    mark(`api ${name} ← ${response.status}`)
    return response
  }
  const media = navigator.mediaDevices
  const nativeGum = media.getUserMedia.bind(media)
  media.getUserMedia = async (constraints) => {
    mark('getUserMedia →')
    const stream = await nativeGum(constraints)
    mark('getUserMedia ←')
    return stream
  }
  const Native = window.RTCPeerConnection
  window.RTCPeerConnection = class extends Native {
    constructor(config?: RTCConfiguration) {
      super(config)
      const servers = config?.iceServers ?? []
      mark(`pc new (${servers.flatMap((server) => (Array.isArray(server.urls) ? server.urls : [server.urls])).length} ICE urls, pool ${config?.iceCandidatePoolSize ?? 0})`)
      const seen = new Set<string>()
      this.addEventListener('icecandidate', (event) => {
        const type = event.candidate?.type ?? 'end'
        if (!seen.has(type)) mark(`ice candidate ${type}`)
        seen.add(type)
      })
      this.addEventListener('icegatheringstatechange', () => mark(`gathering ${this.iceGatheringState}`))
      this.addEventListener('connectionstatechange', () => mark(`connection ${this.connectionState}`))
      let sent = false
      let received = false
      const poll = setInterval(async () => {
        if (this.connectionState === 'closed') return clearInterval(poll)
        const stats = await this.getStats().catch(() => null)
        stats?.forEach((report: { type: string; kind?: string; packetsSent?: number; packetsReceived?: number }) => {
          if (report.kind !== 'audio') return
          if (!sent && report.type === 'outbound-rtp' && (report.packetsSent ?? 0) > 0) {
            sent = true
            mark('first audio sent')
          }
          if (!received && report.type === 'inbound-rtp' && (report.packetsReceived ?? 0) > 0) {
            received = true
            mark('first audio received')
          }
        })
        if (sent && received) clearInterval(poll)
      }, 20)
    }
    async setLocalDescription(description?: RTCLocalSessionDescriptionInit) {
      mark(`setLocal ${description?.type ?? 'auto'}`)
      return super.setLocalDescription(description)
    }
    async setRemoteDescription(description: RTCSessionDescriptionInit) {
      mark(`setRemote ${description.type}${description.sdp?.includes('a=ice-lite') ? ' (ice-lite)' : ''}`)
      return super.setRemoteDescription(description)
    }
  }
}

async function signIn(person: (typeof people)[number]): Promise<Page> {
  const context = await browser.newContext({ permissions: ['microphone', 'camera'] })
  await context.addInitScript(tracer)
  const page = await context.newPage()
  await page.goto(`${BASE}/login`)
  await page.getByLabel('Email', { exact: true }).fill(person.email)
  await page.getByLabel('Password', { exact: true }).fill(person.password)
  await page.getByRole('button', { name: /^(Sign in|Log in)$/ }).click()
  await page.waitForURL((url) => !url.pathname.startsWith('/login'))
  await page.goto(`${BASE}/chat/${channelId}`)
  await page.locator('[data-slot="huddle-button"]').first().waitFor({ timeout: 30_000 })
  return page
}

type Mark = [number, string]
const marks = (page: Page) => page.evaluate(() => (window as unknown as { __marks: Mark[] }).__marks.splice(0))
const has = (list: Mark[], text: string) => list.find(([, label]) => label.startsWith(text))?.[0]
async function until(page: Page, list: Mark[], text: string, timeoutMs = 30_000) {
  const end = Date.now() + timeoutMs
  while (!has(list, text)) {
    if (Date.now() > end) throw new Error(`no "${text}" in ${timeoutMs} ms`)
    await page.waitForTimeout(20)
    list.push(...(await marks(page)))
  }
  return has(list, text)!
}
const show = (who: string, from: number, list: Mark[]) => {
  console.log(`  ${who}`)
  for (const [at, label] of list) console.log(`    ${String(at - from).padStart(6)} ms  ${label}`)
}

const bar = (page: Page) => page.locator('[data-slot="huddle-bar"]')
const results: Record<string, number[]> = {}
const record = (name: string, ms: number) => (results[name] ??= []).push(ms)

const ada = await signIn(people[0])
const ben = await signIn(people[1])
try {
  for (let round = 1; round <= rounds; round += 1) {
    await marks(ada)
    await marks(ben)
    console.log(`• round ${round}${relayOnly ? ' (relay only)' : ''}`)
    const adaMarks: Mark[] = []
    const adaClick = Date.now()
    await ada.locator('[data-slot="huddle-button"]').click()
    await until(ada, adaMarks, 'first audio sent')
    await until(ada, adaMarks, 'connection connected')
    show('Ada starts (alone)', adaClick, adaMarks)
    record('start: click → connected', has(adaMarks, 'connection connected')! - adaClick)
    record('start: click → first audio sent', has(adaMarks, 'first audio sent')! - adaClick)

    await ben.locator('[data-slot="huddle-button"][data-live]').waitFor({ timeout: 15_000 })
    const benMarks: Mark[] = []
    const adaAfter: Mark[] = []
    const benClick = Date.now()
    await ben.locator('[data-slot="huddle-button"]').click()
    await until(ben, benMarks, 'first audio received')
    await until(ben, benMarks, 'first audio sent')
    await until(ada, adaAfter, 'first audio received')
    show('Ben joins', benClick, benMarks)
    show('Ada, after Ben clicked', benClick, adaAfter)
    record('join: click → join answer', has(benMarks, 'api join ←')! - benClick)
    record('join: click → connected', has(benMarks, 'connection connected')! - benClick)
    record('join: click → Ben hears Ada', has(benMarks, 'first audio received')! - benClick)
    record('join: click → Ada hears Ben', has(adaAfter, 'first audio received')! - benClick)

    await bar(ben).getByRole('button', { name: 'Leave the huddle' }).click()
    await bar(ada).getByRole('button', { name: 'Leave the huddle' }).click()
    await ada.locator('[data-slot="huddle-button"]:not([data-live])').waitFor({ timeout: 15_000 })
    await ben.locator('[data-slot="huddle-button"]:not([data-live])').waitFor({ timeout: 15_000 })
    await ada.waitForTimeout(1_000)
  }
  const median = (values: number[]) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)]
  console.log(`\nTIMING (${rounds} rounds${relayOnly ? ', relay only' : ''}; median, min–max in ms)`)
  for (const [name, values] of Object.entries(results)) {
    console.log(`  ${name.padEnd(34)} ${String(median(values)).padStart(6)}   ${Math.min(...values)}–${Math.max(...values)}`)
  }
} finally {
  await browser.close()
}
