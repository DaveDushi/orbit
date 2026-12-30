#!/usr/bin/env bun
/**
 * Huddle quality on a bad network (`.ai/huddles.md`, "Poor networks"): Ada's browser is on the machine's own network,
 * Ben's browser runs in a network namespace whose link nftables and `nfdelay` make slow, lossy, congested or absent.
 * Both are in one huddle through the real Cloudflare Realtime app; each phase prints what each person receives of the
 * other's audio (from `getStats`): loss before repair, concealed audio, jitter, playout delay, round trip and a MOS
 * estimate. The last phases cut Ben's network and move him to another network (as Wi-Fi to cellular) and measure how long the
 * audio takes to come back. The `reconnect` phase checks the reconnect cue (`.ai/huddles.md`, "Reconnect cue"): a short
 * blip has none; a longer outage shows "Reconnecting…" to Ben and "Ben Member is reconnecting…" to Ada, both play the
 * beeps (`data-huddle-tone`), and the recovery stops them with the chirp.
 *
 * Needs root (ip netns, nft, iptables), the `nfdelay` NFQUEUE program (`E2E_NFDELAY`) and a fresh Orbit test instance
 * with the web app on 127.0.0.1 (never production: it makes the first account), as `scripts/huddles/e2e.ts`:
 *
 *   E2E_URL=http://127.0.0.1:4757 E2E_SETUP_TOKEN=… E2E_CF_APP_ID=… E2E_CF_APP_SECRET_FILE=… \
 *     [E2E_CF_TURN_ID=… E2E_CF_TURN_TOKEN_FILE=…] E2E_NFDELAY=… [E2E_WAV=speech.wav] [E2E_OUT=result.json] \\
 *     bun scripts/huddles/network-e2e.ts
 *
 * The same script measures an older build (the "before" numbers): it reads only `getStats` and the huddle bar.
 */
import { execFileSync, spawn, type ChildProcess } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { homedir, tmpdir } from 'node:os'
import { join } from 'node:path'
import { type Browser, chromium, type Page } from 'playwright'

const BASE = process.env.E2E_URL ?? ''
const setupToken = process.env.E2E_SETUP_TOKEN ?? ''
const appId = process.env.E2E_CF_APP_ID ?? ''
const secretOf = (name: string) => (process.env[name] ? readFileSync(process.env[name]!, 'utf8').trim() : '')
const appSecret = secretOf('E2E_CF_APP_SECRET_FILE')
const turnId = process.env.E2E_CF_TURN_ID ?? ''
const turnToken = secretOf('E2E_CF_TURN_TOKEN_FILE')
if (!BASE || !setupToken || !appId || !appSecret) throw new Error('E2E_URL, E2E_SETUP_TOKEN, E2E_CF_APP_ID and E2E_CF_APP_SECRET_FILE are needed')
const port = new URL(BASE).port

// ---- Ben's network: a namespace with two links ("wifi" and "cell") to this machine, NAT to the internet
const NS = 'orbit-e2e-bad'
const HOST_IP = '10.231.9.1' // the Orbit test instance as Ben's namespace reaches it (a socat on this machine)
const links = {
  wifi: { host: 'obadw0', ns: 'obadw1', hostIp: '10.231.0.1', nsIp: '10.231.0.2' },
  cell: { host: 'obadc0', ns: 'obadc1', hostIp: '10.231.0.5', nsIp: '10.231.0.6' },
}
const sh = (command: string, args: string[], quiet = false) => {
  try {
    return execFileSync(command, args, { stdio: ['ignore', 'pipe', 'pipe'] }).toString()
  } catch (error) {
    if (!quiet) throw error
    return ''
  }
}
const inNs = (...args: string[]) => sh('ip', ['netns', 'exec', NS, ...args])
const helpers: ChildProcess[] = []

function teardown() {
  for (const helper of [...helpers, ...delays]) helper.kill()
  sh('ip', ['netns', 'del', NS], true)
  for (const link of Object.values(links)) sh('ip', ['link', 'del', link.host], true)
  sh('ip', ['addr', 'del', `${HOST_IP}/32`, 'dev', 'lo'], true)
  sh('iptables', ['-t', 'nat', '-D', 'POSTROUTING', '-s', '10.231.0.0/24', '-j', 'MASQUERADE'], true)
  sh('iptables', ['-D', 'FORWARD', '-s', '10.231.0.0/24', '-j', 'ACCEPT'], true)
  sh('iptables', ['-D', 'FORWARD', '-d', '10.231.0.0/24', '-j', 'ACCEPT'], true)
  rmSync(`/etc/netns/${NS}`, { recursive: true, force: true })
}

function setupNetwork() {
  teardown()
  sh('ip', ['netns', 'add', NS])
  inNs('ip', 'link', 'set', 'lo', 'up')
  for (const link of Object.values(links)) {
    sh('ip', ['link', 'add', link.host, 'type', 'veth', 'peer', 'name', link.ns])
    sh('ip', ['link', 'set', link.ns, 'netns', NS])
    sh('ip', ['addr', 'add', `${link.hostIp}/30`, 'dev', link.host])
    sh('ip', ['link', 'set', link.host, 'up'])
    // the "cellular" link gets its address only when Ben moves to it
    if (link === links.wifi) inNs('ip', 'addr', 'add', `${link.nsIp}/30`, 'dev', link.ns)
    inNs('ip', 'link', 'set', link.ns, 'up')
  }
  inNs('ip', 'route', 'add', 'default', 'via', links.wifi.hostIp)
  sh('ip', ['addr', 'add', `${HOST_IP}/32`, 'dev', 'lo'])
  sh('iptables', ['-t', 'nat', '-A', 'POSTROUTING', '-s', '10.231.0.0/24', '-j', 'MASQUERADE'])
  sh('iptables', ['-I', 'FORWARD', '-s', '10.231.0.0/24', '-j', 'ACCEPT'])
  sh('iptables', ['-I', 'FORWARD', '-d', '10.231.0.0/24', '-j', 'ACCEPT'])
  mkdirSync(`/etc/netns/${NS}`, { recursive: true })
  writeFileSync(`/etc/netns/${NS}/resolv.conf`, 'nameserver 1.1.1.1\nnameserver 8.8.8.8\n')
  // Ben's 127.0.0.1:<port> is the test instance, through his (shaped) link
  helpers.push(spawn('socat', [`TCP-LISTEN:${port},bind=${HOST_IP},fork,reuseaddr`, `TCP:127.0.0.1:${port}`], { stdio: 'ignore' }))
  helpers.push(spawn('ip', ['netns', 'exec', NS, 'socat', `TCP-LISTEN:${port},bind=127.0.0.1,fork,reuseaddr`, `TCP:${HOST_IP}:${port}`], { stdio: 'ignore' }))
  // the instance answers in Ben's namespace before his browser starts
  for (let i = 0; i < 50 && !sh('ip', ['netns', 'exec', NS, 'curl', '-s', '-o', '/dev/null', '-w', '%{http_code}', `http://127.0.0.1:${port}/login`], true).startsWith('200'); i += 1) {
    execFileSync('sleep', ['0.2'])
  }
}

/**
 * The conditions of Ben's network, both ways, from inside his namespace (the kernel of the build VM has no netem):
 * nftables drops a share of the packets (`loss`), drops what is over a rate (`rateKbit`, a policer) or everything
 * (`down`); `nfdelay` (an NFQUEUE program, `E2E_NFDELAY`) holds each packet for `delayMs` with a normal `jitterMs`.
 */
interface Conditions {
  loss?: number
  rateKbit?: number
  delayMs?: number
  jitterMs?: number
  down?: boolean
}
const nfdelay = process.env.E2E_NFDELAY ?? ''
function shape(conditions: Conditions | null) {
  for (const helper of delays.splice(0)) helper.kill()
  sh('ip', ['netns', 'exec', NS, 'nft', 'delete', 'table', 'inet', 'e2e'], true)
  if (!conditions) return
  const { loss, rateKbit, delayMs, jitterMs, down } = conditions
  const rules = (queue: number) => [
    down ? 'drop' : '',
    loss ? `numgen random mod 100 < ${loss} drop` : '',
    rateKbit ? `limit rate over ${Math.round((rateKbit * 1000) / 8 / 1024)} kbytes/second burst ${Math.round((rateKbit * 1000) / 8 / 1024 / 2) + 4} kbytes drop` : '',
    delayMs ? `queue flags bypass to ${queue}` : '',
  ].filter(Boolean)
  const script = [
    'table inet e2e {',
    `  chain egress { type filter hook output priority 0; oifname "lo" accept; ${rules(1).join('; ')}; }`,
    `  chain ingress { type filter hook input priority 0; iifname "lo" accept; ${rules(2).join('; ')}; }`,
    '}',
  ].join('\n')
  const file = join(work, 'e2e.nft')
  writeFileSync(file, script)
  sh('ip', ['netns', 'exec', NS, 'nft', '-f', file])
  if (delayMs) {
    if (!nfdelay) throw new Error('E2E_NFDELAY (the nfdelay program) is needed for a delay')
    for (const queue of [1, 2]) delays.push(spawn('ip', ['netns', 'exec', NS, nfdelay, '-queue', String(queue), '-delay', `${delayMs}ms`, '-jitter', `${jitterMs ?? 0}ms`], { stdio: 'inherit' }))
  }
}
const delays: ChildProcess[] = []

/** Ben moves to the other link: the old address goes away, as when a phone leaves Wi-Fi for cellular. */
function moveTo(link: keyof typeof links) {
  const from = link === 'cell' ? links.wifi : links.cell
  const to = links[link]
  inNs('ip', 'addr', 'flush', 'dev', from.ns)
  inNs('ip', 'addr', 'add', `${to.nsIp}/30`, 'dev', to.ns)
  inNs('ip', 'route', 'replace', 'default', 'via', to.hostIp)
}

// ---- the instance (as scripts/huddles/e2e.ts)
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
const password = () => randomBytes(18).toString('base64url')
const ada = { name: 'Ada Admin', email: 'ada@huddle-net.test', password: password() }
const ben = { name: 'Ben Member', email: 'ben@huddle-net.test', password: password() }
const admin = session()
await admin('POST', '/api/v1/setup/complete', { token: setupToken, email: ada.email, display_name: ada.name, password: ada.password })
const workspace = await admin<{ id?: string; workspace?: { id: string } }>('POST', '/api/v1/workspaces', { name: 'Huddle network test' })
const ws = `/api/v1/workspaces/${workspace.id ?? workspace.workspace!.id}`
const invitation = await admin<{ url?: string }>('POST', `${ws}/invitations`, { email: ben.email, role: 'member', delivery: 'manual' })
await session()('POST', '/api/v1/workspaces/invitations/accept', { token: new URL(invitation.url ?? '', BASE).searchParams.get('token') ?? '', email: ben.email, display_name: ben.name, password: ben.password })
const members = await admin<{ items?: { user_id: string; email: string }[] } | { user_id: string; email: string }[]>('GET', `${ws}/members`)
const benId = (Array.isArray(members) ? members : (members.items ?? [])).find((item) => item.email === ben.email)!.user_id
const channelId = (await admin<{ result: { id: string } }>('POST', `${ws}/chat/conversations`, { name: 'calls', kind: 'private', member_ids: [benId] })).result.id
await admin('PUT', '/api/v1/admin/settings/huddles', { app_id: appId, app_secret: appSecret, ...(turnId ? { turn_key_id: turnId, turn_key_token: turnToken } : {}) })

function chromiumPath(): string {
  const cache = join(homedir(), '.cache', 'ms-playwright')
  const found = readdirSync(cache)
    .filter((name) => name.startsWith('chromium_headless_shell-'))
    .sort()
    .map((name) => join(cache, name, 'chrome-headless-shell-linux64', 'chrome-headless-shell'))
    .filter(existsSync)
  if (!found.length) throw new Error('no Playwright headless Chromium')
  return found.at(-1)!
}
const chrome = chromiumPath()
const work = mkdtempSync(join(tmpdir(), 'huddle-net-'))
const inNsChrome = join(work, 'chrome-in-ns.sh')
writeFileSync(inNsChrome, `#!/bin/sh\nexec ip netns exec ${NS} ${chrome} "$@"\n`)
chmodSync(inNsChrome, 0o755)
// E2E_WAV: speech with pauses as both microphones (scripts/huddles/notes-e2e-voices.sh), so DTX shows; else a beep
const wav = process.env.E2E_WAV ?? ''
const chromeArgs = ['--use-fake-device-for-media-stream', '--use-fake-ui-for-media-stream', '--autoplay-policy=no-user-gesture-required', ...(wav ? [`--use-file-for-fake-audio-capture=${wav}`] : [])]

async function signIn(browser: Browser, person: typeof ada): Promise<Page> {
  const context = await browser.newContext({ viewport: { width: 1300, height: 850 }, permissions: ['microphone', 'camera'] })
  await context.addInitScript(() => {
    const Native = window.RTCPeerConnection
    const made: RTCPeerConnection[] = []
    ;(window as unknown as { __pcs: RTCPeerConnection[] }).__pcs = made
    // the connection states with their times, to see where a recovery spends its time
    const events: string[] = []
    ;(window as unknown as { __events: string[] }).__events = events
    window.RTCPeerConnection = class extends Native {
      constructor(config?: RTCConfiguration) {
        super(config)
        const n = made.push(this)
        this.addEventListener('connectionstatechange', () => events.push(`${Date.now()} pc${n} ${this.connectionState}`))
        this.addEventListener('signalingstatechange', () => events.push(`${Date.now()} pc${n} signaling ${this.signalingState}`))
      }
    }
  })
  const page = await context.newPage()
  // the first load through Ben's namespace can stall: load again
  for (let i = 0; ; i += 1) {
    await page.goto(`${BASE}/login`).catch(() => {})
    if (await page.getByLabel('Email', { exact: true }).waitFor({ timeout: 20_000 }).then(() => true, () => false)) break
    if (i === 2) throw new Error(`${person.name}: the sign-in page did not load`)
  }
  await page.getByLabel('Email', { exact: true }).fill(person.email)
  await page.getByLabel('Password', { exact: true }).fill(person.password)
  await page.getByRole('button', { name: /^(Sign in|Log in)$/ }).click()
  await page.waitForURL((url) => !url.pathname.startsWith('/login'), { timeout: 60_000 })
  await page.goto(`${BASE}/chat/${channelId}`)
  await page.locator('[data-slot="huddle-button"]').first().waitFor({ timeout: 60_000 })
  return page
}

/** Running totals of what the page receives (all its connections), and the round trip of the open one. */
interface Totals {
  at: number
  packets: number
  lost: number
  samples: number
  concealed: number
  fec: number
  bufferDelay: number
  emitted: number
  jitter: number
  rtt: number
  audioBytes: number
  videoBytes: number
}
const totals = (page: Page): Promise<Totals> =>
  page.evaluate(async () => {
    const sum: Totals = { at: Date.now(), packets: 0, lost: 0, samples: 0, concealed: 0, fec: 0, bufferDelay: 0, emitted: 0, jitter: 0, rtt: 0, audioBytes: 0, videoBytes: 0 }
    for (const pc of (window as unknown as { __pcs: RTCPeerConnection[] }).__pcs) {
      if (pc.signalingState === 'closed') continue
      const reports = await pc.getStats().catch(() => null)
      reports?.forEach((r) => {
        if (r.type === 'inbound-rtp' && r.kind === 'audio') {
          sum.packets += r.packetsReceived ?? 0
          sum.lost += Math.max(0, r.packetsLost ?? 0)
          sum.samples += r.totalSamplesReceived ?? 0
          sum.concealed += (r.concealedSamples ?? 0) - (r.silentConcealedSamples ?? 0)
          sum.fec += r.fecPacketsReceived ?? 0
          sum.bufferDelay += r.jitterBufferDelay ?? 0
          sum.emitted += r.jitterBufferEmittedCount ?? 0
          sum.jitter = Math.max(sum.jitter, (r.jitter ?? 0) * 1000)
          sum.audioBytes += r.bytesReceived ?? 0
        } else if (r.type === 'inbound-rtp' && r.kind === 'video') sum.videoBytes += r.bytesReceived ?? 0
        else if (r.type === 'candidate-pair' && r.nominated && r.state === 'succeeded' && r.currentRoundTripTime) sum.rtt = r.currentRoundTripTime * 1000
      })
    }
    return sum
  })

/** E-model (ITU-T G.107, simplified): R from the one-way delay and the lost audio, then MOS. */
function mos(rttMs: number, jitterMs: number, lossPct: number): number {
  const delay = rttMs / 2 + jitterMs * 2 + 10
  const r = 93.2 - (delay < 160 ? delay / 40 : (delay - 120) / 10) - 2.5 * lossPct
  const clamped = Math.max(0, Math.min(100, r))
  return 1 + 0.035 * clamped + 7e-6 * clamped * (clamped - 60) * (100 - clamped)
}

const round = (value: number, digits = 1) => Math.round(value * 10 ** digits) / 10 ** digits
function window_(a: Totals, b: Totals) {
  const packets = b.packets - a.packets
  const lost = b.lost - a.lost
  const samples = b.samples - a.samples
  const seconds = (b.at - a.at) / 1000
  const concealedPct = samples > 0 ? (100 * (b.concealed - a.concealed)) / samples : 100
  const playout = b.emitted - a.emitted > 0 ? (1000 * (b.bufferDelay - a.bufferDelay)) / (b.emitted - a.emitted) : 0
  return {
    lossPct: round(packets + lost > 0 ? (100 * lost) / (packets + lost) : 100),
    concealedPct: round(Math.max(0, concealedPct)),
    fecPackets: b.fec - a.fec,
    jitterMs: round(b.jitter),
    playoutMs: round(playout),
    rttMs: round(b.rtt),
    audioKbps: round(((b.audioBytes - a.audioBytes) * 8) / seconds / 1000),
    videoKbps: round(((b.videoBytes - a.videoBytes) * 8) / seconds / 1000),
    mos: round(mos(b.rtt, b.jitter, Math.max(0, concealedPct)), 2),
  }
}

async function measure(pages: { ada: Page; ben: Page }, seconds: number) {
  const before = { ada: await totals(pages.ada), ben: await totals(pages.ben) }
  await pages.ada.waitForTimeout(seconds * 1000)
  const after = { ada: await totals(pages.ada), ben: await totals(pages.ben) }
  return { adaHearsBen: window_(before.ada, after.ada), benHearsAda: window_(before.ben, after.ben) }
}

/** Milliseconds from now until both pages receive audio again (packets grow over 600 ms on each). */
async function recovery(pages: { ada: Page; ben: Page }, limitMs = 60_000): Promise<number> {
  const start = Date.now()
  const flowing = async (page: Page) => {
    const a = await totals(page)
    await page.waitForTimeout(600)
    const b = await totals(page)
    return b.packets - a.packets >= 10
  }
  while (Date.now() - start < limitMs) {
    const [x, y] = await Promise.all([flowing(pages.ada), flowing(pages.ben)])
    if (x && y) return Date.now() - start - 600
  }
  return -1
}

/**
 * Watches both pages while `during` runs and for `afterMs` more: the longest time each went without receiving audio
 * (sampled every 250 ms), and the connections each page made (a new one is a full reconnect).
 */
async function gaps(pages: { ada: Page; ben: Page }, during: () => Promise<void>, afterMs: number) {
  const watch = async (page: Page, until: () => boolean) => {
    let last = await totals(page)
    let lastFlow = Date.now()
    let longest = 0
    while (!until()) {
      await page.waitForTimeout(250)
      const now = await totals(page)
      if (now.packets - last.packets >= 3) lastFlow = Date.now()
      longest = Math.max(longest, Date.now() - lastFlow)
      last = now
    }
    return longest
  }
  const connections = (page: Page) => page.evaluate(() => (window as unknown as { __pcs: RTCPeerConnection[] }).__pcs.length)
  const before = { ada: await connections(pages.ada), ben: await connections(pages.ben) }
  const startedAt = Date.now()
  let done = false
  let endAt = Infinity
  const watching = Promise.all([watch(pages.ada, () => done), watch(pages.ben, () => done)])
  await during()
  endAt = Date.now() + afterMs
  while (Date.now() < endAt) await pages.ada.waitForTimeout(250)
  done = true
  const [ada, ben] = await watching
  return {
    adaLongestGapMs: ada,
    benLongestGapMs: ben,
    newConnections: { ada: (await connections(pages.ada)) - before.ada, ben: (await connections(pages.ben)) - before.ben },
    benPath: await path(pages.ben),
    // Ben's connection events, in ms from the start
    benEvents: (await pages.ben.evaluate(() => (window as unknown as { __events: string[] }).__events.slice()))
      .map((event) => event.split(' '))
      .filter(([at]) => Number(at) >= startedAt)
      .map(([at, ...rest]) => `${Number(at) - startedAt} ${rest.join(' ')}`),
  }
}

/** The candidate pair the page's open connection uses: "host/udp", "srflx/udp", "relay/tcp" … */
const path = (page: Page) =>
  page.evaluate(async () => {
    const pcs = (window as unknown as { __pcs: RTCPeerConnection[] }).__pcs.filter((pc) => pc.signalingState !== 'closed')
    const reports = await pcs.at(-1)?.getStats()
    let pair = ''
    reports?.forEach((r) => {
      if (r.type === 'transport' && r.selectedCandidatePairId) {
        const selected = reports.get(r.selectedCandidatePairId)
        const local = selected && reports.get(selected.localCandidateId)
        if (local) pair = `${local.candidateType}/${local.relayProtocol ?? local.protocol}`
      }
    })
    const opus = pcs.at(-1)?.remoteDescription?.sdp.match(/a=fmtp:111 [^\r\n]*/)?.[0] ?? ''
    return `${pair} ${pcs.at(-1)?.connectionState ?? 'none'} ${opus}`
  })

const bar = (page: Page) => page.locator('[data-slot="huddle-bar"]')
/** E2E_PHASES=change,outage … runs only these phases (clean, reconnect, lossy, congested, change, outage, mute). */
const phases = (process.env.E2E_PHASES ?? 'clean,reconnect,lossy,congested,change,outage,mute').split(',')

/** What a page shows and plays of the reconnect cue: the bar's `data-reconnect`, its status line, `data-huddle-tone`. */
interface Cue {
  at: number
  reconnect: string
  status: string
  tone: string
}
const cueOf = (page: Page): Promise<Omit<Cue, 'at'>> =>
  page.evaluate(() => {
    const bar = document.querySelector('[data-slot="huddle-bar"]')
    return {
      reconnect: bar?.getAttribute('data-reconnect') ?? '',
      status: bar?.querySelector('[role="status"]')?.textContent ?? '',
      tone: (document.documentElement.dataset.huddleTone ?? '').split(':')[0],
    }
  })

/** Samples both pages' cue every 150 ms while `during` runs and for `afterMs` more; each change with its ms from the start. */
async function cueTimeline(pages: { ada: Page; ben: Page }, during: () => Promise<void>, afterMs: number) {
  const startedAt = Date.now()
  const seen: Record<'ada' | 'ben', Cue[]> = { ada: [], ben: [] }
  let done = false
  const watch = async (who: 'ada' | 'ben') => {
    while (!done) {
      const cue = await cueOf(pages[who]).catch(() => null)
      const last = seen[who].at(-1)
      if (cue && (!last || last.reconnect !== cue.reconnect || last.tone !== cue.tone || last.status !== cue.status)) seen[who].push({ at: Date.now() - startedAt, ...cue })
      await pages[who].waitForTimeout(150)
    }
  }
  const watching = Promise.all([watch('ada'), watch('ben')])
  await during()
  const restoredAt = Date.now() - startedAt
  await pages.ada.waitForTimeout(afterMs)
  done = true
  await watching
  return { restoredAt, ...seen }
}
const checks: string[] = []
function check(condition: unknown, text: string) {
  console.log(`  ${condition ? '✓' : '✗'} ${text}`)
  if (!condition) checks.push(text)
}
const results: Record<string, unknown> = {}
const log = (name: string, value: unknown) => {
  results[name] = value
  console.log(`  ${name}: ${JSON.stringify(value)}`)
}

let failed = false
const browsers: Browser[] = []
try {
  setupNetwork()
  const adaBrowser = await chromium.launch({ executablePath: chrome, args: chromeArgs })
  const benBrowser = await chromium.launch({ executablePath: inNsChrome, args: chromeArgs })
  browsers.push(adaBrowser, benBrowser)
  const pages = { ada: await signIn(adaBrowser, ada), ben: await signIn(benBrowser, ben) }
  await pages.ada.locator('[data-slot="huddle-button"]').click()
  await bar(pages.ada).getByText('Only you').waitFor({ timeout: 30_000 })
  await pages.ben.locator('[data-slot="huddle-button"]').click()
  await bar(pages.ben).getByText('2 people').waitFor({ timeout: 60_000 })
  if ((await recovery(pages, 30_000)) < 0) throw new Error('no audio both ways')
  await pages.ada.waitForTimeout(3000)

  if (phases.includes('clean')) {
    console.log('• clean network, 15 s')
    log('path', await path(pages.ben))
    log('clean', await measure(pages, 15))
  }

  if (phases.includes('reconnect')) {
    console.log('• reconnect cue: a 0.6 s blip of Ben\'s network, then a 7 s outage')
    const blip = await cueTimeline(pages, async () => {
      shape({ down: true })
      await pages.ada.waitForTimeout(600)
      shape(null)
    }, 4000)
    log('reconnectBlip', blip)
    check(![...blip.ada, ...blip.ben].some((cue) => cue.tone === 'reconnecting' || cue.reconnect), 'a 0.6 s blip has no cue (debounce)')
    await pages.ada.waitForTimeout(3000)
    const outage = await cueTimeline(pages, async () => {
      shape({ down: true })
      await pages.ada.waitForTimeout(7000)
      shape(null)
    }, 15_000)
    log('reconnectOutage', outage)
    const during = (cues: Cue[]) => cues.filter((cue) => cue.at <= outage.restoredAt + 500)
    const started = (cues: Cue[]) => cues.find((cue) => cue.tone === 'reconnecting')?.at ?? -1
    check(during(outage.ben).some((cue) => cue.reconnect === 'self' && cue.tone === 'reconnecting' && cue.status.includes('Reconnecting…')), `Ben sees "Reconnecting…" and hears the beeps (from ${started(outage.ben)} ms)`)
    check(during(outage.ada).some((cue) => cue.reconnect === 'peer' && cue.tone === 'reconnecting' && cue.status.includes('Ben Member is reconnecting…')), `Ada sees "Ben Member is reconnecting…" and hears the beeps (from ${started(outage.ada)} ms)`)
    for (const who of ['ada', 'ben'] as const) {
      const cues = outage[who]
      const last = cues.at(-1)
      const stoppedAt = cues.find((cue) => cue.at > outage.restoredAt && cue.tone !== 'reconnecting')?.at ?? -1
      check(last && !last.reconnect && last.tone !== 'reconnecting', `${who}: the cue is gone after the recovery (beeps stopped ${stoppedAt - outage.restoredAt} ms after the network came back)`)
      check(cues.some((cue) => cue.at > outage.restoredAt && cue.tone === 'connected'), `${who}: the chirp played at the recovery`)
    }
    await pages.ada.waitForTimeout(3000)
  }

  if (phases.includes('lossy')) {
    console.log('• poor cellular: 8 % loss, 120 ms ± 40 ms delay each way, 30 s')
    shape({ loss: 8, delayMs: 120, jitterMs: 40 })
    await pages.ada.waitForTimeout(5000)
    log('lossy', await measure(pages, 30))
    shape(null)
    // the link is stable again after some seconds (newer builds pause video while it is weak)
    await pages.ada.waitForTimeout(12_000)
  }

  if (phases.includes('congested')) {
    console.log('• congested: Ada sends her camera, Ben shows it; his link carries 150 kbit/s each way, 30 s')
    await bar(pages.ada).getByRole('button', { name: 'Turn the camera on' }).click()
    await bar(pages.ben).getByRole('button', { name: 'Show cameras and screens' }).click()
    await bar(pages.ben).locator('video[data-slot="huddle-video"]').first().waitFor({ timeout: 30_000 })
    await pages.ada.waitForTimeout(4000)
    shape({ rateKbit: 150, delayMs: 40 })
    await pages.ada.waitForTimeout(10_000)
    log('congested', await measure(pages, 30))
    // newer builds: the bar says so and shows the link's bars
    log('congestedHint', await bar(pages.ben).locator('[data-slot="huddle-weak"]').textContent({ timeout: 1000 }).catch(() => null))
    shape(null)
    await bar(pages.ada).getByRole('button', { name: 'Turn the camera off' }).click()
    await pages.ada.waitForTimeout(8000)
  }

  if (phases.includes('change')) {
    console.log('• network change: Ben leaves "Wi-Fi" for "cellular" (a new address)')
    log('networkChange', await gaps(pages, async () => moveTo('cell'), 30_000))
    log('afterChange', await measure(pages, 10))
  }

  if (phases.includes('outage')) {
    for (const seconds of [4, 15]) {
      console.log(`• outage: Ben loses his network for ${seconds} s`)
      log(`outage${seconds}s`, await gaps(pages, async () => {
        shape({ down: true })
        await pages.ada.waitForTimeout(seconds * 1000)
        shape(null)
      }, 30_000))
    }
  }

  if (phases.includes('mute')) {
    console.log('• Ben is muted for 35 s (silence: Cloudflare collects a track without packets after 30 s)')
    await bar(pages.ben).getByRole('button', { name: 'Mute', exact: true }).click()
    await pages.ada.waitForTimeout(35_000)
    await bar(pages.ben).getByRole('button', { name: 'Unmute', exact: true }).click()
    log('afterLongMute', { ...(await measure(pages, 8)).adaHearsBen, recoveryMs: await recovery(pages, 15_000) })
  }

  log('bothInHuddle', (await bar(pages.ada).getByText('2 people').count()) === 1)
  if (checks.length > 0) throw new Error(`FAILED: ${checks.join('; ')}`)
} catch (error) {
  failed = true
  console.error(String(error))
} finally {
  for (const browser of browsers) await browser.close().catch(() => {})
  teardown()
  rmSync(work, { recursive: true, force: true })
}
if (process.env.E2E_OUT) writeFileSync(process.env.E2E_OUT, JSON.stringify(results, null, 2))
console.log(failed ? 'HUDDLE NETWORK E2E FAILED' : 'HUDDLE NETWORK E2E PASSED')
process.exit(failed ? 1 : 0)
