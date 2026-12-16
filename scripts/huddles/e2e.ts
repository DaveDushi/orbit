#!/usr/bin/env bun
/**
 * The end-to-end check of huddles (`.ai/huddles.md`): two headless browsers with fake media devices join one huddle
 * through the real Cloudflare Realtime app and each must hear the other. It needs a fresh Orbit test instance with the
 * web app (never production: it makes the first account) and a Cloudflare Realtime app.
 *
 *   E2E_URL=http://127.0.0.1:4755 E2E_SETUP_TOKEN=… E2E_CF_APP_ID=… E2E_CF_APP_SECRET_FILE=… \
 *     [E2E_CF_TURN_ID=… E2E_CF_TURN_TOKEN_FILE=…] [E2E_SHOTS=/tmp/shots] [E2E_RELAY=1] bun scripts/huddles/e2e.ts
 *
 * The secrets come from files, so they are in no command line. `E2E_RELAY=1` blocks UDP in the browsers' WebRTC, so the
 * media must go through TURN over TCP (a network without UDP). Run it with `bun`: Playwright needs Node 20+.
 */
import { randomBytes } from 'node:crypto'
import { existsSync, mkdirSync, readdirSync, readFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'
import { type Browser, type BrowserContext, chromium, type Page } from 'playwright'

const BASE = process.env.E2E_URL ?? ''
const setupToken = process.env.E2E_SETUP_TOKEN ?? ''
const appId = process.env.E2E_CF_APP_ID ?? ''
const secretOf = (name: string) => (process.env[name] ? readFileSync(process.env[name]!, 'utf8').trim() : '')
const appSecret = secretOf('E2E_CF_APP_SECRET_FILE')
const turnId = process.env.E2E_CF_TURN_ID ?? ''
const turnToken = secretOf('E2E_CF_TURN_TOKEN_FILE')
const shots = process.env.E2E_SHOTS
const relayOnly = process.env.E2E_RELAY === '1'
if (!BASE || !setupToken || !appId || !appSecret) throw new Error('E2E_URL, E2E_SETUP_TOKEN, E2E_CF_APP_ID and E2E_CF_APP_SECRET_FILE are needed')
if (shots) mkdirSync(shots, { recursive: true })

/** The installed headless shell: the hoisted Playwright can be newer than the browser on this machine. */
function chromiumPath(): string | undefined {
  if (process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE) return process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE
  const cache = join(homedir(), '.cache', 'ms-playwright')
  if (!existsSync(cache)) return undefined
  const found = readdirSync(cache)
    .filter((name) => name.startsWith('chromium_headless_shell-'))
    .sort()
    .map((name) => join(cache, name, 'chrome-headless-shell-linux64', 'chrome-headless-shell'))
    .filter(existsSync)
  return found.at(-1)
}

/** An API client that keeps its session cookie. */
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

// ---- the instance: two people in a private channel, huddles set up
const password = () => randomBytes(18).toString('base64url')
const people = [
  { name: 'Ada Admin', email: 'ada@huddle-e2e.test', password: password() },
  { name: 'Ben Member', email: 'ben@huddle-e2e.test', password: password() },
]
const admin = session()
step('set up the instance')
await admin('POST', '/api/v1/setup/complete', { token: setupToken, email: people[0].email, display_name: people[0].name, password: people[0].password })
const workspace = await admin<{ id?: string; workspace?: { id: string } }>('POST', '/api/v1/workspaces', { name: 'Huddle test' })
const workspaceId = workspace.id ?? workspace.workspace!.id
const ws = `/api/v1/workspaces/${workspaceId}`
const invitation = await admin<{ accept_url?: string; url?: string; token?: string }>('POST', `${ws}/invitations`, { email: people[1].email, role: 'member', delivery: 'manual' })
const inviteToken = invitation.token ?? new URL(invitation.accept_url ?? invitation.url ?? '', BASE).searchParams.get('token') ?? ''
const member = session()
await member('POST', '/api/v1/workspaces/invitations/accept', { token: inviteToken, email: people[1].email, display_name: people[1].name, password: people[1].password })
const members = await admin<{ items?: { user_id: string; email: string }[] } | { user_id: string; email: string }[]>('GET', `${ws}/members`)
const benId = (Array.isArray(members) ? members : (members.items ?? [])).find((item) => item.email === people[1].email)!.user_id
const channel = await admin<{ result: { id: string } }>('POST', `${ws}/chat/conversations`, { name: 'calls', kind: 'private', member_ids: [benId] })
const channelId = channel.result.id

step('save the Cloudflare Realtime app in Admin → Huddles (the server checks it against Cloudflare)')
const saved = await admin<Record<string, unknown>>('PUT', '/api/v1/admin/settings/huddles', {
  app_id: appId,
  app_secret: appSecret,
  ...(turnId ? { turn_key_id: turnId, turn_key_token: turnToken } : {}),
})
check(saved.configured === true && !JSON.stringify(saved).includes(appSecret), 'the app is saved and the answer has no secret')

// ---- two browsers
const browser: Browser = await chromium.launch({
  executablePath: chromiumPath(),
  args: [
    '--use-fake-device-for-media-stream',
    '--use-fake-ui-for-media-stream',
    '--autoplay-policy=no-user-gesture-required',
    // E2E_RELAY: no UDP at all, as on a network that blocks it. The media must go through TURN over TCP.
    ...(relayOnly ? ['--force-webrtc-ip-handling-policy=disable_non_proxied_udp', '--webrtc-ip-handling-policy=disable_non_proxied_udp'] : []),
  ],
})

async function signIn(person: (typeof people)[number]): Promise<{ context: BrowserContext; page: Page }> {
  const context = await browser.newContext({ viewport: { width: 1300, height: 850 }, permissions: ['microphone', 'camera'] })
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
  await page.locator('[data-slot="huddle-button"]').waitFor({ timeout: 30_000 })
  return { context, page }
}

/** The loudest sample of the remote audio this page plays, over about a second (0 is silence). */
const heardLevel = (page: Page) =>
  page.evaluate(async () => {
    const elements = [...document.querySelectorAll<HTMLAudioElement>('[data-slot="huddle-audio"]')]
    const streams = elements.map((element) => element.srcObject).filter((stream): stream is MediaStream => stream instanceof MediaStream)
    if (streams.length === 0) return -1
    const context = new AudioContext()
    await context.resume()
    const analysers = streams.map((stream) => {
      const analyser = context.createAnalyser()
      context.createMediaStreamSource(stream).connect(analyser)
      return analyser
    })
    let peak = 0
    for (let i = 0; i < 20; i += 1) {
      await new Promise((resolve) => setTimeout(resolve, 50))
      for (const analyser of analysers) {
        const data = new Float32Array(analyser.fftSize)
        analyser.getFloatTimeDomainData(data)
        for (const sample of data) peak = Math.max(peak, Math.abs(sample))
      }
    }
    await context.close()
    return peak
  })

const bar = (page: Page) => page.locator('[data-slot="huddle-bar"]')
const peopleIn = (page: Page) => bar(page).locator('[data-slot="huddle-participant"], [data-slot="huddle-tile"]')
const shot = async (page: Page, name: string) => {
  if (shots) await page.screenshot({ path: join(shots, `${name}.png`) })
}
/** Waits until the page hears the other person, and returns how loud. */
async function hears(page: Page): Promise<number> {
  let level = -1
  for (let i = 0; i < 30 && level <= 0.001; i += 1) {
    await page.waitForTimeout(500)
    level = await heardLevel(page)
  }
  return level
}

let failed = false
try {
  step('sign in both people')
  const ada = await signIn(people[0])
  const ben = await signIn(people[1])

  step('Ada starts a huddle')
  await ada.page.locator('[data-slot="huddle-button"]').click()
  await bar(ada.page).waitFor()
  await bar(ada.page).getByText('Only you').waitFor({ timeout: 30_000 })
  check(true, 'Ada is in the huddle alone')
  await ben.page.locator('[data-slot="huddle-button"][data-live]').waitFor({ timeout: 15_000 })
  check((await ben.page.locator('[data-slot="huddle-live"]').count()) === 1, "Ben's sidebar marks the channel, and his header button shows the live huddle")

  step('Ben joins')
  await ben.page.locator('[data-slot="huddle-button"]').click()
  await bar(ben.page).getByText('2 people').waitFor({ timeout: 30_000 })
  await bar(ada.page).getByText('2 people').waitFor({ timeout: 15_000 })
  check((await peopleIn(ada.page).count()) === 2 && (await peopleIn(ben.page).count()) === 2, 'both bars show two people')

  step('each hears the other (the fake microphone is a beep)')
  const benHears = await hears(ben.page)
  const adaHears = await hears(ada.page)
  check(benHears > 0.001, `Ben gets Ada's audio through Cloudflare (peak ${benHears.toFixed(3)})`)
  check(adaHears > 0.001, `Ada gets Ben's audio through Cloudflare (peak ${adaHears.toFixed(3)})`)
  await ben.page.locator('[data-slot="huddle-participant"][data-speaking]').first().waitFor({ timeout: 15_000 })
  check(true, 'the speaking ring shows')
  await shot(ada.page, '1-huddle-bar')

  step('Ada mutes')
  await bar(ada.page).getByRole('button', { name: 'Mute', exact: true }).click()
  await bar(ben.page).getByLabel('Muted').waitFor({ timeout: 15_000 })
  await ben.page.waitForTimeout(1500)
  const whileMuted = await heardLevel(ben.page)
  check(whileMuted < 0.001, `Ben sees that Ada is muted and hears silence (peak ${whileMuted.toFixed(4)})`)
  await bar(ada.page).getByRole('button', { name: 'Unmute', exact: true }).click()
  check((await hears(ben.page)) > 0.001, 'after unmute Ben hears Ada again')

  step('Ada pops the huddle out (Document Picture-in-Picture) and mutes from there')
  if (await ada.page.evaluate(() => 'documentPictureInPicture' in window)) {
    const opened = ada.page.context().waitForEvent('page')
    await bar(ada.page).getByRole('button', { name: 'Pop out in a small window' }).click()
    const pip = await opened
    const mini = pip.locator('[data-slot="huddle-mini"]')
    await mini.waitFor({ timeout: 10_000 })
    check((await mini.locator('li').count()) === 2, 'the small window shows both people')
    if (shots) await pip.screenshot({ path: join(shots, '1b-huddle-pip.png') })
    await mini.getByRole('button', { name: 'Mute', exact: true }).click()
    await bar(ben.page).getByLabel('Muted').waitFor({ timeout: 15_000 })
    check(true, "its Mute mutes Ada's call in the tab")
    await mini.getByRole('button', { name: 'Unmute', exact: true }).click()
    await mini.getByRole('button', { name: 'Back to Orbit' }).click()
    await ada.page.waitForFunction(() => (window as Window & { documentPictureInPicture?: { window: Window | null } }).documentPictureInPicture?.window === null, undefined, { timeout: 10_000 })
    check(true, 'Back to Orbit closes it')
    check((await hears(ben.page)) > 0.001, 'Ben hears Ada again after the unmute in the small window')
  } else {
    console.log('  (skipped: this Chromium has no Document Picture-in-Picture)')
  }

  step('Ada turns the camera on; Ben opens the large view')
  await bar(ada.page).getByRole('button', { name: 'Turn the camera on' }).click()
  await bar(ben.page).locator('[data-slot="huddle-pictures"]').waitFor({ timeout: 20_000 })
  await bar(ben.page).getByRole('button', { name: 'Show cameras and screens' }).click()
  const video = bar(ben.page).locator('video[data-slot="huddle-video"]').first()
  await video.waitFor({ timeout: 20_000 })
  let width = 0
  for (let i = 0; i < 40 && width === 0; i += 1) {
    await ben.page.waitForTimeout(500)
    width = await video.evaluate((element: HTMLVideoElement) => element.videoWidth)
  }
  check(width > 0, `Ben gets Ada's camera (${width}px wide)`)
  await shot(ben.page, '2-huddle-stage')
  await bar(ada.page).getByRole('button', { name: 'Turn the camera off' }).click()
  await video.waitFor({ state: 'detached', timeout: 20_000 })
  check(true, "the camera is off again and Ben's tile shows the avatar")

  step('a reload of Ben\'s page leaves the huddle at once; he joins again')
  await ben.page.reload()
  await bar(ada.page).getByText('Only you').waitFor({ timeout: 20_000 })
  await ben.page.locator('[data-slot="huddle-button"]').click()
  await bar(ada.page).getByText('2 people').waitFor({ timeout: 30_000 })
  check((await hears(ada.page)) > 0.001, 'Ada hears Ben again after he joined again')

  step('both leave')
  await bar(ben.page).getByRole('button', { name: 'Leave the huddle' }).click()
  await bar(ada.page).getByText('Only you').waitFor({ timeout: 15_000 })
  await bar(ada.page).getByRole('button', { name: 'Leave the huddle' }).click()
  await ben.page.locator('[data-slot="huddle-button"]:not([data-live])').waitFor({ timeout: 15_000 })
  const left = await admin<{ items: unknown[] }>('GET', `${ws}/chat/huddles`)
  check(left.items.length === 0, 'the huddle ended with its last participant')
  const usage = await admin<{ usage_bytes: number }>('GET', '/api/v1/admin/settings/huddles')
  console.log(`  estimate so far this month: ${usage.usage_bytes} bytes`)
} catch (error) {
  failed = true
  console.error(String(error))
  if (shots) for (const [index, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(shots, `failure-${index}.png`) }).catch(() => {})
} finally {
  await browser.close()
}
console.log(failed ? 'HUDDLE E2E FAILED' : 'HUDDLE E2E PASSED')
process.exit(failed ? 1 : 0)
