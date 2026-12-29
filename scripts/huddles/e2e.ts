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
  // not in #calls: she is added to its huddle from outside
  { name: 'Cy Outsider', email: 'cy@huddle-e2e.test', password: password() },
]
const admin = session()
step('set up the instance')
await admin('POST', '/api/v1/setup/complete', { token: setupToken, email: people[0].email, display_name: people[0].name, password: people[0].password })
const workspace = await admin<{ id?: string; workspace?: { id: string } }>('POST', '/api/v1/workspaces', { name: 'Huddle test' })
const workspaceId = workspace.id ?? workspace.workspace!.id
const ws = `/api/v1/workspaces/${workspaceId}`
for (const person of people.slice(1)) {
  const invitation = await admin<{ url?: string }>('POST', `${ws}/invitations`, { email: person.email, role: 'member', delivery: 'manual' })
  const inviteToken = new URL(invitation.url ?? '', BASE).searchParams.get('token') ?? ''
  await session()('POST', '/api/v1/workspaces/invitations/accept', { token: inviteToken, email: person.email, display_name: person.name, password: person.password })
}
const members = await admin<{ items?: { user_id: string; email: string }[] } | { user_id: string; email: string }[]>('GET', `${ws}/members`)
const benId = (Array.isArray(members) ? members : (members.items ?? [])).find((item) => item.email === people[1].email)!.user_id
const channel = await admin<{ result: { id: string } }>('POST', `${ws}/chat/conversations`, { name: 'calls', kind: 'private', member_ids: [benId] })
const channelId = channel.result.id
const direct = await admin<{ result: { id: string } }>('POST', `${ws}/chat/dms`, { user_ids: [benId] })
const dmId = direct.result.id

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
    // a screen share without a picker: the first screen (a headless screen is the page's window size)
    '--auto-select-desktop-capture-source=Entire screen',
    // E2E_RELAY: no UDP at all, as on a network that blocks it. The media must go through TURN over TCP.
    ...(relayOnly ? ['--force-webrtc-ip-handling-policy=disable_non_proxied_udp', '--webrtc-ip-handling-policy=disable_non_proxied_udp'] : []),
  ],
})

async function signIn(person: (typeof people)[number], path = `/chat/${channelId}`, waitFor = '[data-slot="huddle-button"]'): Promise<{ context: BrowserContext; page: Page }> {
  // Ada shares her screen: hers is a large one (2560×1440), as a real monitor
  const context = await browser.newContext({ viewport: person === people[0] ? { width: 2560, height: 1440 } : { width: 1300, height: 850 }, permissions: ['microphone', 'camera'] })
  // the page's peer connections, for the statistics of a received track
  await context.addInitScript(() => {
    const Native = window.RTCPeerConnection
    const made: RTCPeerConnection[] = []
    ;(window as unknown as { __pcs: RTCPeerConnection[] }).__pcs = made
    window.RTCPeerConnection = class extends Native {
      constructor(config?: RTCConfiguration) {
        super(config)
        made.push(this)
      }
    }
  })
  const page = await context.newPage()
  page.on('console', (message) => {
    if (message.type() === 'error') console.log(`    [${person.name}] console: ${message.text().slice(0, 200)}`)
  })
  await page.goto(`${BASE}/login`)
  await page.getByLabel('Email', { exact: true }).fill(person.email)
  await page.getByLabel('Password', { exact: true }).fill(person.password)
  await page.getByRole('button', { name: /^(Sign in|Log in)$/ }).click()
  await page.waitForURL((url) => !url.pathname.startsWith('/login'))
  await page.goto(`${BASE}${path}`)
  await page.locator(waitFor).first().waitFor({ timeout: 30_000 })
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

  step('Ben pops the huddle out (Document Picture-in-Picture) and mutes from there')
  // Ben's small window stays open for the camera and screen steps: it must show them without the large view
  let pip: Page | null = null
  const mini = () => pip!.locator('[data-slot="huddle-mini"]')
  if (await ben.page.evaluate(() => 'documentPictureInPicture' in window)) {
    const opened = ben.page.context().waitForEvent('page')
    await bar(ben.page).getByRole('button', { name: 'Pop out in a small window' }).click()
    pip = await opened
    await mini().waitFor({ timeout: 10_000 })
    await mini().getByText('Ada Admin', { exact: true }).waitFor({ timeout: 10_000 })
    check(true, 'the small window shows Ada large (her avatar: no camera yet)')
    await mini().getByRole('button', { name: 'Mute', exact: true }).click()
    await bar(ada.page).getByLabel('Muted').waitFor({ timeout: 15_000 })
    check(true, "its Mute mutes Ben's call in the tab")
    await mini().getByRole('button', { name: 'Unmute', exact: true }).click()
  } else {
    console.log('  (skipped: this Chromium has no Document Picture-in-Picture)')
  }

  step('Ada turns the camera on; Ben opens the large view')
  await bar(ada.page).getByRole('button', { name: 'Turn the camera on' }).click()
  await bar(ben.page).locator('[data-slot="huddle-pictures"]').waitFor({ timeout: 20_000 })
  if (pip) {
    const large = mini().locator('video[data-slot="huddle-video"]').first()
    await large.waitFor({ timeout: 20_000 })
    let pipWidth = 0
    for (let i = 0; i < 40 && pipWidth === 0; i += 1) {
      await pip.waitForTimeout(500)
      pipWidth = await large.evaluate((element: HTMLVideoElement) => element.videoWidth)
    }
    check(pipWidth > 0, `the small window plays Ada's camera before the large view is open (${pipWidth}px wide)`)
    await mini().getByRole('button', { name: 'Turn the camera on' }).click()
    await mini().locator('video[data-slot="huddle-video"]').nth(1).waitFor({ timeout: 20_000 })
    check(true, "Ben's own camera shows in a corner of the small window")
    await pip.waitForTimeout(1500)
    if (shots) {
      await pip.mouse.move(160, 90)
      await pip.waitForTimeout(400)
      await pip.screenshot({ path: join(shots, '1b-mini-camera-hover.png') })
      await pip.mouse.move(-1, -1)
      await pip.waitForTimeout(400)
      await pip.screenshot({ path: join(shots, '1c-mini-camera.png') })
    }
    await mini().getByRole('button', { name: 'Turn the camera off' }).click()
  }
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

  step('Ada shares her screen; Ben gets it sharp')
  await bar(ada.page).getByRole('button', { name: 'Share your screen' }).click()
  const screen = bar(ben.page).locator('figure video[data-slot="huddle-video"]').first()
  await screen.waitFor({ timeout: 30_000 })
  /** The largest received video: its size, codec and bytes so far; and what the sender says about its largest one. */
  const videoStats = (page: Page, direction: 'inbound-rtp' | 'outbound-rtp') =>
    page.evaluate(async (type) => {
      let best: Record<string, unknown> | null = null
      for (const pc of (window as unknown as { __pcs: RTCPeerConnection[] }).__pcs) {
        if (pc.connectionState !== 'connected') continue
        const reports = await pc.getStats()
        reports.forEach((report) => {
          if (report.type !== type || report.kind !== 'video' || !report.frameWidth) return
          if (best && (best.frameWidth as number) >= report.frameWidth) return
          const codec = report.codecId ? reports.get(report.codecId) : null
          best = { frameWidth: report.frameWidth, frameHeight: report.frameHeight, bytes: report.bytesReceived ?? report.bytesSent, fps: report.framesPerSecond ?? 0, codec: codec?.mimeType ?? '', limited: report.qualityLimitationReason ?? '', frames: report.framesDecoded ?? report.framesEncoded ?? 0 }
        })
      }
      return best as { frameWidth: number; frameHeight: number; bytes: number; fps: number; codec: string; limited: string; frames: number } | null
    }, direction)
  // the fake screen changes little: scroll text on Ada's page so there is something to send, and measure 10 seconds
  await ada.page.evaluate(() => {
    const box = document.createElement('div')
    box.id = 'e2e-scroll'
    box.style.cssText = 'position:fixed;inset:0;z-index:5;background:#fff;color:#000;font:14px/1.3 monospace;overflow:hidden;pointer-events:none;opacity:0.97'
    document.body.append(box)
    let n = 0
    ;(window as unknown as { __scroll: unknown }).__scroll = setInterval(() => {
      n += 1
      box.textContent = Array.from({ length: 60 }, (_, row) => `${n + row} The quick brown fox jumps over the lazy dog 0123456789 `.repeat(3)).join('\n')
    }, 200)
  })
  await ben.page.waitForTimeout(6000)
  const first = await videoStats(ben.page, 'inbound-rtp')
  await ben.page.waitForTimeout(10_000)
  const second = await videoStats(ben.page, 'inbound-rtp')
  const sent = await videoStats(ada.page, 'outbound-rtp')
  const source = await ada.page.evaluate(() => ({ width: window.screen.width * devicePixelRatio, height: window.screen.height * devicePixelRatio }))
  const kbps = first && second ? Math.round(((second.bytes - first.bytes) * 8) / 10 / 1000) : 0
  const shown = await screen.evaluate((element: HTMLVideoElement) => ({ video: `${element.videoWidth}x${element.videoHeight}`, box: `${Math.round(element.getBoundingClientRect().width)}x${Math.round(element.getBoundingClientRect().height)}` }))
  console.log(`  SCREEN STATS received ${second?.frameWidth}x${second?.frameHeight} ${second?.codec} ${kbps} kbit/s ${second?.fps} fps; sent ${sent?.frameWidth}x${sent?.frameHeight} limited by "${sent?.limited}"; source screen ${source.width}x${source.height}; shown ${shown.video} in a ${shown.box} box`)
  check(second !== null && second.frameWidth > 0 && second.frames > 0, "Ben receives Ada's screen")
  await shot(ben.page, '2b-screen-share')
  if (pip) {
    await mini().getByText('Ada Admin’s screen').waitFor({ timeout: 20_000 })
    check(true, "the small window shows Ada's screen in place of her camera")
    if (shots) await pip.screenshot({ path: join(shots, '1d-mini-screen.png') })
    await mini().getByRole('button', { name: 'Back to Orbit' }).click()
    await ben.page.waitForFunction(() => (window as Window & { documentPictureInPicture?: { window: Window | null } }).documentPictureInPicture?.window === null, undefined, { timeout: 10_000 })
    check(true, 'Back to Orbit closes it')
  }
  await bar(ada.page).getByRole('button', { name: 'Stop sharing your screen' }).click()
  await screen.waitFor({ state: 'detached', timeout: 20_000 })
  await ada.page.evaluate(() => {
    clearInterval((window as unknown as { __scroll: number }).__scroll)
    document.getElementById('e2e-scroll')?.remove()
  })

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
  // ---- part 2: a DM's huddle rings, Decline, Add people from outside the channel
  const ringCard = (page: Page) => page.locator('[data-slot="huddle-invite"]')
  // the caller's side (.ai/huddles.md, "The caller's side of a ring"): what plays, as `ringback:running`
  const tone = (page: Page) => page.evaluate(() => document.documentElement.dataset.huddleTone ?? '')
  const outgoing = (page: Page, phase: string) => bar(page).locator(`[data-slot="huddle-outgoing"][data-phase="${phase}"]`)
  step('a huddle in the DM rings Ben on another page, with Join and Decline')
  await ben.page.goto(`${BASE}/chat/${channelId}`)
  await ben.page.locator('[data-slot="huddle-button"]').waitFor({ timeout: 30_000 })
  await ada.page.goto(`${BASE}/chat/${dmId}`)
  await ada.page.locator('[data-slot="huddle-button"]').click()
  await bar(ada.page).getByText('Calling Ben Member…').waitFor({ timeout: 30_000 })
  await ringCard(ben.page).and(ben.page.locator('[data-ringing]')).waitFor({ timeout: 15_000 })
  check((await ringCard(ben.page).getByText('Ada Admin is calling').count()) === 1, 'Ben sees "Ada Admin is calling" in a channel page, while Ada is in the DM')
  // Ben's page took the ring: Ada's "Calling…" turns into "Ringing…", with the ringback
  await outgoing(ada.page, 'ringing').waitFor({ timeout: 10_000 })
  check((await tone(ada.page)) === 'ringback:running', `Ada hears the ringback while it rings (${await tone(ada.page)})`)
  check((await bar(ada.page).getByRole('button', { name: 'Cancel call' }).count()) === 1, 'Ada has Cancel call')
  check((await tone(ben.page)) === '', 'the ringback plays on the caller only')
  await shot(ada.page, '3-calling')
  check((await ringCard(ben.page).getByRole('button', { name: 'Decline' }).count()) === 1 && (await ringCard(ben.page).getByRole('button', { name: 'Join' }).count()) === 1, 'the card has Join and Decline')
  await shot(ben.page, '3-incoming-huddle')

  step('Ben declines: his card goes, Ada gets a quiet note')
  await ringCard(ben.page).getByRole('button', { name: 'Decline' }).click()
  await ringCard(ben.page).waitFor({ state: 'detached', timeout: 10_000 })
  await outgoing(ada.page, 'declined').getByText('Ben Member declined').waitFor({ timeout: 10_000 })
  check(!(await tone(ada.page)).startsWith('ringback'), `the ringback stopped at the decline (${await tone(ada.page)})`)
  check((await ada.page.getByText('Ben Member declined the huddle').count()) === 0, 'no second note: the call says it')
  await shot(ada.page, '3b-declined')
  await bar(ada.page).getByRole('button', { name: 'Close' }).click()
  await bar(ada.page).waitFor({ state: 'detached', timeout: 15_000 })

  step('Ada calls again and Ben answers: the ring and the ringback stop and both are in the huddle')
  await ada.page.locator('[data-slot="huddle-button"]').click()
  await outgoing(ada.page, 'ringing').waitFor({ timeout: 30_000 })
  check((await tone(ada.page)) === 'ringback:running', 'the ringback plays again')
  await ringCard(ben.page).getByRole('button', { name: 'Join' }).click()
  await bar(ben.page).getByText('2 people').waitFor({ timeout: 30_000 })
  await bar(ada.page).getByText('2 people').waitFor({ timeout: 15_000 })
  check(!(await tone(ada.page)).startsWith('ringback') && (await bar(ada.page).locator('[data-slot="huddle-outgoing"]').count()) === 0, `Ada's ringback stopped at the answer (${await tone(ada.page)})`)
  await ringCard(ben.page).waitFor({ state: 'detached', timeout: 10_000 })
  check((await hears(ben.page)) > 0.001, 'Ben joined from the ring and hears Ada')
  await bar(ben.page).getByRole('button', { name: 'Leave the huddle' }).click()
  await bar(ada.page).getByText('Only you').waitFor({ timeout: 15_000 })
  await bar(ada.page).getByRole('button', { name: 'Leave the huddle' }).click()
  await bar(ada.page).waitFor({ state: 'detached', timeout: 15_000 })

  step('a call that nobody answers ends the ring when the caller leaves, and leaves "Missed huddle" in the DM')
  await ada.page.locator('[data-slot="huddle-button"]').click()
  await ringCard(ben.page).and(ben.page.locator('[data-ringing]')).waitFor({ timeout: 15_000 })
  await outgoing(ada.page, 'ringing').waitFor({ timeout: 10_000 })
  await bar(ada.page).getByRole('button', { name: 'Cancel call' }).click()
  check((await tone(ada.page)) === '', 'Cancel call stops the ringback at once')
  await ringCard(ben.page).waitFor({ state: 'detached', timeout: 10_000 })
  await ada.page.getByText('Missed huddle').first().waitFor({ timeout: 10_000 })
  check(true, "Ben's ring stopped and the DM says \"Missed huddle\"")

  step('Add people: Ada adds Cy, who is not in #calls, to its huddle')
  const cy = await signIn(people[2], '/chat', '[data-slot="chat-row"]')
  await ada.page.goto(`${BASE}/chat/${channelId}`)
  await ada.page.locator('[data-slot="huddle-button"]').click()
  await bar(ada.page).getByText('Only you').waitFor({ timeout: 30_000 })
  check((await cy.page.locator('[data-slot="huddle-live"]').count()) === 0 && (await ringCard(cy.page).count()) === 0, 'Cy sees nothing of the huddle before she is added')
  await bar(ada.page).getByRole('button', { name: 'Add people' }).click()
  const dialog = ada.page.getByRole('dialog')
  await dialog.getByPlaceholder('Search people…').fill('Cy')
  await dialog.getByRole('option', { name: /Cy Outsider/ }).click()
  await dialog.getByRole('button', { name: 'Call', exact: true }).click()
  await ringCard(cy.page).getByText('Ada Admin is calling').waitFor({ timeout: 15_000 })
  // alone in the huddle, Ada waits for Cy as for a call
  await bar(ada.page).getByText('Calling Cy Outsider…').waitFor({ timeout: 10_000 })
  await shot(cy.page, '4-added-from-outside')
  await ringCard(cy.page).getByRole('button', { name: 'Join' }).click()
  await bar(cy.page).getByText('2 people').waitFor({ timeout: 30_000 })
  await bar(ada.page).getByText('2 people').waitFor({ timeout: 15_000 })
  check((await hears(cy.page)) > 0.001 && (await hears(ada.page)) > 0.001, 'Cy joined the huddle from outside the channel; she and Ada hear each other')
  const outside = await cy.page.evaluate(async (path) => (await fetch(path)).status, `${ws}/chat/conversations/${channelId}/messages`)
  check(outside === 404, 'Cy still cannot read the channel (404)')
  await bar(cy.page).getByRole('button', { name: 'Leave the huddle' }).click()
  await bar(ada.page).getByText('Only you').waitFor({ timeout: 15_000 })
  await bar(ada.page).getByRole('button', { name: 'Leave the huddle' }).click()
  await bar(ada.page).waitFor({ state: 'detached', timeout: 15_000 })

  step("the desktop app's mini window (0.1.28): the page opens the app's popup, draws into it and plays the camera")
  // A fake bridge as the app's: it records what the page asks; the "app" asks for the window with the page event.
  const desktop = await browser.newContext({ viewport: { width: 1300, height: 850 }, permissions: ['microphone', 'camera'] })
  await desktop.addInitScript(() => {
    const ops: string[] = []
    ;(window as unknown as { __ops: string[] }).__ops = ops
    Object.defineProperty(window, '__orbitDesktop', {
      value: { version: 2, getState: () => null, huddle: () => {}, onHuddle: () => {}, huddleMini: (op: string, edge?: string) => ops.push(edge ? `${op}:${edge}` : op) },
    })
  })
  const benApp = { context: desktop, page: await desktop.newPage() }
  await benApp.page.goto(`${BASE}/login`)
  await benApp.page.getByLabel('Email', { exact: true }).fill(people[1].email)
  await benApp.page.getByLabel('Password', { exact: true }).fill(people[1].password)
  await benApp.page.getByRole('button', { name: /^(Sign in|Log in)$/ }).click()
  await benApp.page.waitForURL((url) => !url.pathname.startsWith('/login'))
  await benApp.page.goto(`${BASE}/chat/${channelId}`)
  await ada.page.locator('[data-slot="huddle-button"]').click()
  await bar(ada.page).getByText('Only you').waitFor({ timeout: 30_000 })
  await benApp.page.locator('[data-slot="huddle-button"]').click()
  await bar(benApp.page).getByText('2 people').waitFor({ timeout: 30_000 })
  const popupOpened = desktop.waitForEvent('page')
  await benApp.page.evaluate(() => window.dispatchEvent(new CustomEvent('orbit-huddle-mini', { detail: 'open' })))
  const popup = await popupOpened
  await popup.setViewportSize({ width: 320, height: 255 })
  const appMini = popup.locator('[data-slot="huddle-mini"]')
  await appMini.waitFor({ timeout: 10_000 })
  const ops = () => benApp.page.evaluate(() => (window as unknown as { __ops: string[] }).__ops.slice())
  await benApp.page.waitForFunction(() => (window as unknown as { __ops: string[] }).__ops.includes('ready'), undefined, { timeout: 5_000 })
  check(popup.url().endsWith('#orbit-huddle-mini'), `the page opened the app's address and said "ready" (${(await ops()).join(', ')})`)
  check((await appMini.getByRole('button', { name: 'Share your screen' }).count()) === 0, 'no "Share your screen" in the app window (a popup click cannot start it)')
  // the screenshots without hover come first: a mouse that was over the window keeps it hovered
  if (shots) {
    await popup.waitForTimeout(1500)
    await popup.screenshot({ path: join(shots, '5-desktop-mini-avatar.png') })
  }
  await bar(ada.page).getByRole('button', { name: 'Turn the camera on' }).click()
  const appVideo = appMini.locator('video[data-slot="huddle-video"]').first()
  await appVideo.waitFor({ timeout: 20_000 })
  let appWidth = 0
  for (let i = 0; i < 40 && appWidth === 0; i += 1) {
    await popup.waitForTimeout(500)
    appWidth = await appVideo.evaluate((element: HTMLVideoElement) => element.videoWidth)
  }
  check(appWidth > 0, `the app's window plays Ada's camera (${appWidth}px wide), drawn by the page`)
  if (shots) {
    await popup.waitForTimeout(1500)
    await popup.screenshot({ path: join(shots, '5b-desktop-mini-camera.png') })
  }
  await bar(ada.page).getByRole('button', { name: 'Share your screen' }).click()
  await appMini.getByText('Ada Admin’s screen').waitFor({ timeout: 30_000 })
  check(true, "the app's window shows Ada's screen")
  if (shots) {
    await popup.waitForTimeout(2500)
    await popup.screenshot({ path: join(shots, '5c-desktop-mini-screen.png') })
    await popup.mouse.move(160, 120)
    await popup.waitForTimeout(400)
    await popup.screenshot({ path: join(shots, '5d-desktop-mini-hover.png') })
  }
  await popup.mouse.move(160, 60)
  await popup.mouse.down()
  await popup.mouse.up()
  await popup.locator('[data-edge="se"]').dispatchEvent('pointerdown', { button: 0 })
  await appMini.getByRole('button', { name: 'Back to Orbit' }).click()
  const asked = await ops()
  check(asked.includes('drag') && asked.includes('resize:se') && asked.includes('show'), `the picture moves the window, an edge resizes it, Back to Orbit asks the app (${asked.join(', ')})`)
  await benApp.page.evaluate(() => window.dispatchEvent(new CustomEvent('orbit-huddle-mini', { detail: 'close' })))
  await appMini.waitFor({ state: 'detached', timeout: 5_000 })
  check(true, 'when the app takes the window away the page stops drawing into it')
  await bar(ada.page).getByRole('button', { name: 'Stop sharing your screen' }).click()
  await bar(benApp.page).getByRole('button', { name: 'Leave the huddle' }).click()
  await bar(ada.page).getByText('Only you').waitFor({ timeout: 15_000 })
  await bar(ada.page).getByRole('button', { name: 'Leave the huddle' }).click()
  await bar(ada.page).waitFor({ state: 'detached', timeout: 15_000 })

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
