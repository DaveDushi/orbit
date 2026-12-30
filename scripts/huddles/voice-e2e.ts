#!/usr/bin/env bun
/**
 * The end-to-end check of the agent that listens in huddles (`.ai/huddle-voice.md`): two headless browsers in one
 * huddle through the real Cloudflare Realtime app, the real WebSocket adapters (they reach the test instance through
 * a public wss address, `ORBIT_HUDDLE_VOICE_ORIGIN` of the instance) and real Workers AI (Deepgram speech-to-text,
 * Aura-2 voice). Each browser's microphone is Web Audio that plays spoken clips on cue (flite text-to-speech), so the
 * order is exact. The listening agent is the workspace's team agent "Nora" (a fake Anthropic answers for the
 * workspace key, `ORBIT_AGENT_ANTHROPIC_URL` of the instance). It checks: Nora joins with a notice and a sound, the
 * transcript arrives in the notes, small talk gets no answer, "Nora, …" gets one, her voice plays at the other browser
 * (audio energy of her track, her speaking ring), a person who talks over her stops her, "be quiet" works, Ada's
 * private tip from her own agent (the sidecar's mock) reaches Ada only, and after the huddle the notes have the live
 * transcript. It prints the month's Workers AI use (the cost of the run).
 *
 *   E2E_URL=… E2E_SETUP_TOKEN=… E2E_CF_APP_ID=… E2E_CF_APP_SECRET_FILE=… E2E_AI_ACCOUNT=… E2E_AI_TOKEN_FILE=…
 *     [E2E_SHOTS=/tmp/shots] bun scripts/huddles/voice-e2e.ts
 *
 * Needs a fresh Orbit test instance with the web app, its agent sidecar (`AGENT_MOCK=1`) and a speech model; never
 * production (it makes the first account). Run it with `bun`: Playwright needs Node 20+.
 */
import { execFileSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { homedir, tmpdir } from 'node:os'
import { join } from 'node:path'
import { type Browser, chromium, type Page } from 'playwright'

const BASE = process.env.E2E_URL ?? ''
const setupToken = process.env.E2E_SETUP_TOKEN ?? ''
const appId = process.env.E2E_CF_APP_ID ?? ''
const secretOf = (name: string) => (process.env[name] ? readFileSync(process.env[name]!, 'utf8').trim() : '')
const appSecret = secretOf('E2E_CF_APP_SECRET_FILE')
const aiAccount = process.env.E2E_AI_ACCOUNT ?? ''
const aiToken = secretOf('E2E_AI_TOKEN_FILE')
const shots = process.env.E2E_SHOTS
if (!BASE || !setupToken || !appId || !appSecret || !aiAccount || !aiToken) throw new Error('E2E_URL, E2E_SETUP_TOKEN, E2E_CF_APP_ID, E2E_CF_APP_SECRET_FILE, E2E_AI_ACCOUNT and E2E_AI_TOKEN_FILE are needed')
if (shots) mkdirSync(shots, { recursive: true })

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

const step = (text: string) => console.log(`• ${text}`)
function check(condition: unknown, text: string): asserts condition {
  if (!condition) throw new Error(`FAILED: ${text}`)
  console.log(`  ✓ ${text}`)
}
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))
async function until<T>(what: string, probe: () => Promise<T | null | undefined | false>, ms = 30_000): Promise<T> {
  const end = Date.now() + ms
  for (;;) {
    const value = await probe()
    if (value) return value
    if (Date.now() > end) throw new Error(`FAILED: timed out: ${what}`)
    await sleep(500)
  }
}

// ---- the spoken clips (flite through ffmpeg: no network), as base64 WAV
const clipDir = mkdtempSync(join(tmpdir(), 'voice-e2e-'))
function clip(voice: string, text: string): string {
  const out = join(clipDir, `${randomBytes(4).toString('hex')}.wav`)
  writeFileSync(join(clipDir, 'line.txt'), text)
  execFileSync('ffmpeg', ['-hide_banner', '-loglevel', 'error', '-y', '-f', 'lavfi', '-i', `flite=textfile=${join(clipDir, 'line.txt')}:voice=${voice}`, '-ar', '48000', '-ac', '1', out])
  return readFileSync(out).toString('base64')
}
const clips = {
  smallTalk: clip('slt', 'Good morning Ben. How was your weekend? The weather was really nice at the lake.'),
  question: clip('slt', 'Nora, what is the capital of France?'),
  long: clip('slt', 'Nora, please repeat after me: the history of Paris starts with the Romans, then the kings, then the revolution, then the empire, and then the modern city we know today.'),
  interrupt: clip('rms', 'Wait, wait, let me say something here please.'),
  quiet: clip('slt', 'Nora, be quiet for now.'),
  order: clip('rms', 'Ada, did the order for the Rox bottles ship already, and when does it arrive at the warehouse?'),
}

// ---- the instance: Ada and Ben in #standup, huddles and Workers AI set up, Ada's (mock) ChatGPT connected
const password = () => randomBytes(18).toString('base64url')
const people = [
  { name: 'Ada Admin', email: 'ada@voice-e2e.test', password: password() },
  { name: 'Ben Member', email: 'ben@voice-e2e.test', password: password() },
]
const admin = session()
step('set up the instance')
await admin('POST', '/api/v1/setup/complete', { token: setupToken, email: people[0].email, display_name: people[0].name, password: people[0].password })
const workspace = await admin<{ id?: string; workspace?: { id: string } }>('POST', '/api/v1/workspaces', { name: 'Voice test' })
const workspaceId = workspace.id ?? workspace.workspace!.id
const ws = `/api/v1/workspaces/${workspaceId}`
const invitation = await admin<{ url?: string }>('POST', `${ws}/invitations`, { email: people[1].email, role: 'member', delivery: 'manual' })
const ben = session()
await ben('POST', '/api/v1/workspaces/invitations/accept', { token: new URL(invitation.url ?? '', BASE).searchParams.get('token'), email: people[1].email, display_name: people[1].name, password: people[1].password })
const members = await admin<{ items?: { user_id: string; email: string }[] } | { user_id: string; email: string }[]>('GET', `${ws}/members`)
const benId = (Array.isArray(members) ? members : (members.items ?? [])).find((item) => item.email === people[1].email)!.user_id
const channelId = (await admin<{ result: { id: string } }>('POST', `${ws}/chat/conversations`, { name: 'standup', kind: 'public', member_ids: [benId] })).result.id
await admin('PUT', '/api/v1/admin/settings/huddles', { app_id: appId, app_secret: appSecret })
const ai = await admin<{ account_id: string | null; token_saved: boolean }>('PUT', '/api/v1/admin/settings/huddles/ai', { account_id: aiAccount, token: aiToken })
check(ai.account_id === aiAccount && ai.token_saved, 'Cloudflare accepted the Workers AI token (Admin → Huddles)')
await admin('PUT', `${ws}/agent/model-access`, { api_key: 'sk-ant-' + 'e2e'.repeat(8), model: 'claude-sonnet-5-6' })
const nora = await admin<{ user_id: string }>('POST', `${ws}/agents`, { name: 'Nora', billing: 'workspace', tools: [], all_channels: true })
await admin('PUT', `${ws}/agent-team-pa`, { agent_user_id: nora.user_id, conversation_id: null, beats_per_day: 1 })
await admin('POST', '/api/v1/agent/chatgpt/login')
await until('the ChatGPT login', async () => (await admin<{ chatgpt?: { connected?: boolean } }>('GET', '/api/v1/agent')).chatgpt?.connected)
const voiceSettings = await admin<{ enabled: boolean; available: boolean; agent_name: string | null; reason: string | null }>('GET', `${ws}/settings/huddle-voice`)
check(voiceSettings.enabled && voiceSettings.available && voiceSettings.agent_name === 'Nora', `the team agent Nora listens in huddles (${voiceSettings.reason ?? 'ok'})`)

// ---- one browser for each person; the microphone is Web Audio that plays clips on cue
const MIC = `(() => {
  const context = new AudioContext({ sampleRate: 48000 })
  const destination = context.createMediaStreamDestination()
  // a real microphone always hears a little noise; pure digital silence makes Cloudflare drop the track
  const noise = context.createBuffer(1, 48000, 48000)
  const samples = noise.getChannelData(0)
  for (let i = 0; i < samples.length; i++) samples[i] = (Math.random() * 2 - 1) * 0.0008
  const hiss = context.createBufferSource()
  hiss.buffer = noise
  hiss.loop = true
  hiss.connect(destination)
  hiss.start()
  window.__say = async (b64) => {
    await context.resume()
    const bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))
    const buffer = await context.decodeAudioData(bytes.buffer)
    const source = context.createBufferSource()
    source.buffer = buffer
    source.connect(destination)
    source.start()
    return buffer.duration
  }
  const original = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices)
  navigator.mediaDevices.getUserMedia = async (constraints) => {
    if (constraints && constraints.audio && !constraints.video) {
      await context.resume()
      return new MediaStream([destination.stream.getAudioTracks()[0].clone()])
    }
    return original(constraints)
  }
  const Peer = window.RTCPeerConnection
  window.__peers = []
  window.RTCPeerConnection = function (...args) { const peer = new Peer(...args); window.__peers.push(peer); return peer }
  window.RTCPeerConnection.prototype = Peer.prototype
  window.__energy = async () => {
    let total = 0
    for (const peer of window.__peers) {
      if (peer.connectionState === 'closed') continue
      const stats = await peer.getStats()
      stats.forEach((report) => { if (report.type === 'inbound-rtp' && report.kind === 'audio') total += report.totalAudioEnergy || 0 })
    }
    return total
  }
})()`

const browsers: Browser[] = []
async function signIn(person: (typeof people)[number]): Promise<Page> {
  const browser = await chromium.launch({ executablePath: chromiumPath(), args: ['--use-fake-ui-for-media-stream', '--autoplay-policy=no-user-gesture-required'] })
  browsers.push(browser)
  const context = await browser.newContext({ viewport: { width: 1300, height: 900 }, permissions: ['microphone'] })
  await context.addInitScript(MIC)
  const page = await context.newPage()
  page.on('console', (message) => {
    if (message.type() === 'error') console.log(`    [${person.name}] console: ${message.text().slice(0, 200)}`)
  })
  await page.goto(`${BASE}/login`)
  await page.getByLabel('Email', { exact: true }).fill(person.email)
  await page.getByLabel('Password', { exact: true }).fill(person.password)
  await page.getByRole('button', { name: /^(Sign in|Log in)$/ }).click()
  await page.waitForURL((url) => !url.pathname.startsWith('/login'))
  await page.goto(`${BASE}/chat/${channelId}`)
  await page.locator('[data-slot="huddle-button"]').first().waitFor({ timeout: 30_000 })
  return page
}
const bar = (page: Page) => page.locator('[data-slot="huddle-bar"]')
const say = async (page: Page, b64: string) => (await page.evaluate((data) => (window as unknown as { __say: (b: string) => Promise<number> }).__say(data), b64)) * 1000
const energy = (page: Page) => page.evaluate(() => (window as unknown as { __energy: () => Promise<number> }).__energy())
const shot = async (page: Page, name: string) => {
  if (shots) await page.screenshot({ path: join(shots, `${name}.png`) })
}
type Notes = { status: string; summary: string | null; segments: { user_id: string | null; text: string }[] }

let failed = false
const timing: Record<string, number> = {}
const pages: Page[] = []
try {
  const adaPage = await signIn(people[0])
  const benPage = await signIn(people[1])
  pages.push(adaPage, benPage)

  step('Ada starts a huddle in #standup, Ben joins: the agent listens')
  await adaPage.locator('[data-slot="huddle-button"]').click()
  await bar(adaPage).getByText('Only you').waitFor({ timeout: 30_000 })
  await benPage.locator('[data-slot="huddle-button"][data-live]').waitFor({ timeout: 15_000 })
  await benPage.locator('[data-slot="huddle-button"]').click()
  await bar(adaPage).getByText('2 people').waitFor({ timeout: 30_000 })
  check(true, 'both are in the huddle, and the agent is not counted as a person')
  for (const page of [adaPage, benPage]) await bar(page).locator('[data-slot="huddle-voice-on"]').waitFor({ timeout: 20_000 })
  check(true, 'both see "Nora listening"')
  await bar(benPage).locator('[data-slot="huddle-voice-notice"]').waitFor({ timeout: 5_000 })
  check(true, 'Ben sees the notice that the agent listens')
  check(await benPage.evaluate(() => Boolean(document.documentElement.dataset.huddleVoiceChime)), 'the join sound played for Ben')
  await bar(benPage).locator('[data-slot="huddle-participant"][data-agent]').waitFor({ timeout: 20_000 })
  check(true, "Ben sees the agent's seat in the huddle")
  await bar(benPage).locator('[data-slot="huddle-voice-notice"]').getByRole('button', { name: 'OK' }).click()
  await shot(benPage, '1-agent-listening')
  const list = await admin<{ items: { id: string; notes: { id: string } | null }[] }>('GET', `${ws}/chat/huddles`)
  const notesId = list.items[0].notes!.id
  const notes = () => admin<Notes>('GET', `${ws}/chat/huddle-notes/${notesId}`)
  // the adapters are up when the microphones were published and the runner made them (about 2 s)
  await sleep(6000)

  step('small talk: into the notes, no answer')
  let started = Date.now()
  await sleep(await say(adaPage, clips.smallTalk))
  const heard = await until('the small talk in the notes', async () => ((await notes()).segments ?? []).find((segment) => /weekend/i.test(segment.text)), 20_000)
  timing['speech end → transcript (ms)'] = Date.now() - started
  console.log(`    heard: "${heard.text}"`)
  await sleep(6000)
  check((await bar(benPage).locator('[data-slot="huddle-voice-said"], [data-slot="huddle-voice-thinking"]').count()) === 0, 'the agent stays quiet on small talk')

  step('"Nora, what is the capital of France?": Nora answers aloud')
  const quietEnergy = await energy(benPage)
  started = Date.now()
  const asked = await say(adaPage, clips.question)
  await sleep(asked)
  const spokenAt = Date.now()
  // "thinking…" shows until the answer (a fast answer may replace it before the check looks)
  await bar(benPage).locator('[data-slot="huddle-voice-thinking"], [data-slot="huddle-voice-said"]').first().waitFor({ timeout: 20_000 })
  check(true, 'Ben sees "Nora is thinking…" or her answer')
  const said = bar(benPage).locator('[data-slot="huddle-voice-said"]')
  await said.waitFor({ timeout: 60_000 })
  timing['end of question → answer shown (ms)'] = Date.now() - spokenAt
  const text = await said.innerText()
  check(/capital of France/i.test(text), `Ben reads the answer: "${text}"`)
  await bar(benPage).locator('[data-slot="huddle-participant"][data-agent][data-speaking]').waitFor({ timeout: 15_000 })
  timing['end of question → voice heard (ms)'] = Date.now() - spokenAt
  check(true, "the agent's speaking ring shows at Ben")
  await sleep(4000)
  const loud = await energy(benPage)
  check(loud - quietEnergy > 0.01, `the agent's voice plays at Ben (audio energy ${quietEnergy.toFixed(4)} → ${loud.toFixed(4)})`)
  await shot(benPage, '2-agent-answers')

  step('a long answer, and Ben talks over it: the voice stops')
  await sleep(4000)
  await sleep(await say(adaPage, clips.long))
  await bar(benPage).locator('[data-slot="huddle-participant"][data-agent][data-speaking]').waitFor({ timeout: 60_000 })
  await sleep(1500)
  await say(benPage, clips.interrupt)
  await bar(adaPage).getByText('(stopped)').waitFor({ timeout: 15_000 })
  check(true, 'Ada sees the answer marked "(stopped)"')
  await bar(adaPage).locator('[data-slot="huddle-participant"][data-agent][data-speaking]').waitFor({ state: 'detached', timeout: 5_000 })
  check(true, 'the voice is silent at once')
  await shot(adaPage, '3-barge-in')

  step('"Nora, be quiet": no comments of her own')
  await sleep(3000)
  await sleep(await say(adaPage, clips.quiet))
  await bar(adaPage).getByText('Nora listening · quiet').waitFor({ timeout: 20_000 })
  check(true, 'both see "Nora listening · quiet"')

  step("Ada turns on private tips; Ben asks about her order: only Ada gets her own agent's tip")
  await bar(adaPage).getByRole('switch', { name: /Private tips from/ }).click()
  await bar(adaPage).getByText('Only you see these tips', { exact: false }).waitFor({ timeout: 10_000 })
  await sleep(3000)
  await sleep(await say(benPage, clips.order))
  const tip = bar(adaPage).locator('[data-slot="huddle-voice-tip"]')
  await tip.first().waitFor({ timeout: 60_000 })
  check(/order/i.test(await tip.first().innerText()), `Ada reads her private tip: "${await tip.first().innerText()}"`)
  check((await bar(benPage).locator('[data-slot="huddle-voice-tip"]').count()) === 0, 'Ben sees no tip')
  const huddleNow = (await admin<{ items: { id: string }[] }>('GET', `${ws}/chat/huddles`)).items[0]
  check((await ben<{ items: unknown[] }>('GET', `${ws}/chat/huddles/${huddleNow.id}/voice/tips`)).items.length === 0, "Ben's API gives him no tip of Ada's")
  check((await admin<{ items: unknown[] }>('GET', `${ws}/chat/huddles/${huddleNow.id}/voice/tips`)).items.length === 1, "Ada's API gives her own tip")
  await shot(adaPage, '4-private-tip')

  step('the huddle ends: the notes have the live transcript')
  await sleep(3000)
  await bar(adaPage).getByRole('button', { name: 'Leave the huddle' }).click()
  await bar(benPage).getByRole('button', { name: 'Leave the huddle' }).click()
  const written = await until('the notes', async () => {
    const current = await notes()
    return current.status === 'done' || current.status === 'failed' ? current : null
  }, 90_000)
  check(written.status === 'done', 'the agent wrote the notes')
  const lines = (written.segments ?? []).map((segment) => segment.text).join(' | ')
  console.log(`    transcript: ${lines.slice(0, 600)}`)
  check(/capital of France/i.test(lines) && /weekend/i.test(lines), 'the transcript has what Ada said')
  check((written.segments ?? []).some((segment) => /You said/i.test(segment.text)), "the transcript has Nora's answer")
  check(!(written.segments ?? []).some((segment) => /Rox bottles/i.test(segment.text) && /You said/i.test(segment.text)), "the private tip is not in the shared notes")
} catch (error) {
  failed = true
  console.error(error)
  for (const [i, page] of pages.entries()) await shot(page, `failed-${i === 0 ? 'ada' : 'ben'}`).catch(() => {})
} finally {
  for (const browser of browsers) await browser.close()
}
try {
  const usage = await admin<{ usage: { audio_seconds: number; tts_chars: number; cost_micros: number } }>('GET', `${ws}/settings/huddle-voice`)
  console.log(`    Workers AI use of this run: ${usage.usage.audio_seconds} s of speech streamed, ${usage.usage.tts_chars} characters spoken, $${(usage.usage.cost_micros / 1e6).toFixed(4)}`)
} catch {}
for (const [name, ms] of Object.entries(timing)) console.log(`    ${name}: ${ms}`)
console.log(failed ? 'VOICE E2E FAILED' : 'VOICE E2E PASSED')
process.exit(failed ? 1 : 0)
