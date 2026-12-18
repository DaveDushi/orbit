#!/usr/bin/env bun
/**
 * The end-to-end check of huddle notes (`.ai/huddle-notes.md`): two headless browsers, each with its own spoken WAV as
 * its microphone, are in one huddle through the real Cloudflare Realtime app; Ada starts notes, both are transcribed
 * by the server's whisper.cpp, Ada stops them, the agent (the sidecar, real or `AGENT_MOCK=1`) writes the notes, and
 * the channel gets one "Huddle notes" message with them, and Drive › Meetings › #standup gets the notes file. Needs a
 * fresh Orbit test instance with the web app, its agent sidecar, a speech model and an installation bucket (for a test,
 * `scripts/huddles/fake-s3.ts`; never production: it makes the first account). `E2E_DRIVE=0` skips the Drive part.
 *
 *   E2E_URL=… E2E_SETUP_TOKEN=… E2E_CF_APP_ID=… E2E_CF_APP_SECRET_FILE=… [E2E_CF_TURN_ID=… E2E_CF_TURN_TOKEN_FILE=…]
 *     E2E_WAV_ADA=ada.wav E2E_WAV_BEN=ben.wav [E2E_SHOTS=/tmp/shots] bun scripts/huddles/notes-e2e.ts
 *
 * Make the WAVs with a text-to-speech (`scripts/huddles/notes-e2e-voices.sh`). Run it with `bun`: Playwright needs Node 20+.
 */
import { randomBytes } from 'node:crypto'
import { existsSync, mkdirSync, readdirSync, readFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'
import { type Browser, chromium, type Page } from 'playwright'

const BASE = process.env.E2E_URL ?? ''
const setupToken = process.env.E2E_SETUP_TOKEN ?? ''
const appId = process.env.E2E_CF_APP_ID ?? ''
const secretOf = (name: string) => (process.env[name] ? readFileSync(process.env[name]!, 'utf8').trim() : '')
const appSecret = secretOf('E2E_CF_APP_SECRET_FILE')
const turnId = process.env.E2E_CF_TURN_ID ?? ''
const turnToken = secretOf('E2E_CF_TURN_TOKEN_FILE')
const wavAda = process.env.E2E_WAV_ADA ?? ''
const wavBen = process.env.E2E_WAV_BEN ?? ''
const shots = process.env.E2E_SHOTS
if (!BASE || !setupToken || !appId || !appSecret || !wavAda || !wavBen) throw new Error('E2E_URL, E2E_SETUP_TOKEN, E2E_CF_APP_ID, E2E_CF_APP_SECRET_FILE, E2E_WAV_ADA and E2E_WAV_BEN are needed')
if (shots) mkdirSync(shots, { recursive: true })
const driveOn = process.env.E2E_DRIVE !== '0'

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

// ---- the instance: Ada and Ben in #standup, huddles set up, Ada's (mock) ChatGPT connected
const password = () => randomBytes(18).toString('base64url')
const people = [
  { name: 'Ada Admin', email: 'ada@notes-e2e.test', password: password(), wav: wavAda },
  { name: 'Ben Member', email: 'ben@notes-e2e.test', password: password(), wav: wavBen },
]
const admin = session()
step('set up the instance')
await admin('POST', '/api/v1/setup/complete', { token: setupToken, email: people[0].email, display_name: people[0].name, password: people[0].password })
const workspace = await admin<{ id?: string; workspace?: { id: string } }>('POST', '/api/v1/workspaces', { name: 'Notes test' })
const workspaceId = workspace.id ?? workspace.workspace!.id
const ws = `/api/v1/workspaces/${workspaceId}`
const invitation = await admin<{ url?: string }>('POST', `${ws}/invitations`, { email: people[1].email, role: 'member', delivery: 'manual' })
const ben = session()
await ben('POST', '/api/v1/workspaces/invitations/accept', { token: new URL(invitation.url ?? '', BASE).searchParams.get('token'), email: people[1].email, display_name: people[1].name, password: people[1].password })
const members = await admin<{ items?: { user_id: string; email: string }[] } | { user_id: string; email: string }[]>('GET', `${ws}/members`)
const benId = (Array.isArray(members) ? members : (members.items ?? [])).find((item) => item.email === people[1].email)!.user_id
const channelId = (await admin<{ result: { id: string } }>('POST', `${ws}/chat/conversations`, { name: 'standup', kind: 'public', member_ids: [benId] })).result.id
await admin('PUT', '/api/v1/admin/settings/huddles', { app_id: appId, app_secret: appSecret, ...(turnId ? { turn_key_id: turnId, turn_key_token: turnToken } : {}) })
const notesSettings = await admin<{ enabled: boolean; available: boolean }>('GET', `${ws}/settings/huddle-notes`)
check(notesSettings.enabled && notesSettings.available, 'huddle notes are on and this server has a speech model')
await admin('POST', '/api/v1/agent/chatgpt/login')
for (let tries = 0; ; tries += 1) {
  const status = await admin<{ chatgpt?: { connected?: boolean } }>('GET', '/api/v1/agent')
  if (status.chatgpt?.connected) break
  if (tries > 40) throw new Error(`the ChatGPT login did not finish: ${JSON.stringify(status)}`)
  await sleep(500)
}
check(true, "Ada's ChatGPT is connected (the agent's payer)")

// ---- one browser for each person: Chromium takes one fake microphone file per process
const browsers: Browser[] = []
async function signIn(person: (typeof people)[number]): Promise<Page> {
  const browser = await chromium.launch({
    executablePath: chromiumPath(),
    args: ['--use-fake-device-for-media-stream', '--use-fake-ui-for-media-stream', '--autoplay-policy=no-user-gesture-required', `--use-file-for-fake-audio-capture=${person.wav}`],
  })
  browsers.push(browser)
  const context = await browser.newContext({ viewport: { width: 1300, height: 900 }, permissions: ['microphone', 'camera'] })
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
const shot = async (page: Page, name: string) => {
  if (shots) await page.screenshot({ path: join(shots, `${name}.png`) })
}

let failed = false
try {
  const adaPage = await signIn(people[0])
  const benPage = await signIn(people[1])

  step('Ada starts a huddle in #standup, Ben joins')
  await adaPage.locator('[data-slot="huddle-button"]').click()
  await bar(adaPage).getByText('Only you').waitFor({ timeout: 30_000 })
  await benPage.locator('[data-slot="huddle-button"][data-live]').waitFor({ timeout: 15_000 })
  await benPage.locator('[data-slot="huddle-button"]').click()
  await bar(adaPage).getByText('2 people').waitFor({ timeout: 30_000 })
  check(true, 'both are in the huddle')

  step('Ada starts notes (after the text about them)')
  await bar(adaPage).getByRole('button', { name: 'Take notes' }).click()
  await adaPage.getByRole('dialog').getByRole('button', { name: 'Start notes' }).click()
  await bar(adaPage).locator('[data-slot="huddle-notes-on"]').waitFor({ timeout: 15_000 })
  check(true, 'Ada sees "Notes on"')
  await bar(benPage).locator('[data-slot="huddle-notes-on"]').waitFor({ timeout: 15_000 })
  check((await bar(benPage).locator('[data-slot="huddle-notes-notice"]').count()) === 1, 'Ben sees "Notes on" and the text about notes')
  await bar(benPage).locator('[data-slot="huddle-notes-notice"]').getByRole('button', { name: 'OK' }).click()
  await bar(adaPage).getByRole('textbox', { name: 'Your notes' }).fill('Billing page: ship it?\nRelease notes')
  await shot(adaPage, '1-notes-on-ada')
  await shot(benPage, '1-notes-on-ben')

  step('both speak for about 50 seconds (their WAVs loop)')
  const list = await admin<{ items: { id: string; notes: { id: string } | null }[] }>('GET', `${ws}/chat/huddles`)
  const notesId = list.items[0].notes!.id
  let speakers = new Set<string>()
  for (let i = 0; i < 26 && speakers.size < 2; i++) {
    await sleep(5000)
    const live = await admin<{ segments?: { user_id: string; text: string }[] }>('GET', `${ws}/chat/huddle-notes/${notesId}`)
    speakers = new Set((live.segments ?? []).map((segment) => segment.user_id))
    console.log(`    ${live.segments?.length ?? 0} segments so far`)
  }
  check(speakers.size === 2, 'the transcript has segments of both people')

  step('Ada stops the notes; the agent writes them')
  await sleep(2000)
  await bar(adaPage).getByRole('button', { name: 'Stop notes' }).click()
  await benPage.locator('[data-slot="huddle-notes-on"]').waitFor({ state: 'detached', timeout: 15_000 })
  check(true, '"Notes on" is gone for Ben')
  const card = benPage.locator('[data-slot="huddle-notes-card"]')
  await card.waitFor({ timeout: 30_000 })
  let done = false
  for (let i = 0; i < 60 && !done; i++) {
    const notes = await ben<{ status: string; summary: string | null }>('GET', `${ws}/chat/huddle-notes/${notesId}`)
    done = notes.status === 'done'
    if (!done) await sleep(2000)
  }
  check(done, "the agent's notes are written")
  const notes = await ben<{ summary: string; segments: { text: string; user_id: string }[]; people: string[] }>('GET', `${ws}/chat/huddle-notes/${notesId}`)
  console.log(`    notes:\n${notes.summary.split('\n').map((line) => `      ${line}`).join('\n')}`)
  console.log(`    transcript:\n${notes.segments.slice(0, 8).map((segment) => `      ${segment.user_id === benId ? 'Ben' : 'Ada'}: ${segment.text}`).join('\n')}`)
  check(notes.people.length === 2, 'both people belong to the notes')
  await card.getByRole('button', { name: 'Create tasks' }).waitFor({ timeout: 30_000 })
  check(true, 'Ben sees the "Huddle notes" card with "Create tasks"')
  const messages = await ben<{ items: { body: string }[] }>('GET', `${ws}/chat/conversations/${channelId}/messages`)
  check(messages.items.filter((message) => message.body.startsWith('📝 **Huddle notes**')).length === 1, 'the channel has one "Huddle notes" message with the notes')
  const found = await ben<{ items: unknown[] }>('GET', `${ws}/chat/search?query=${encodeURIComponent(notes.segments[0].text.split(/\s+/).find((word) => word.length > 5) ?? 'billing')}`)
  check(found.items.length >= 1, 'chat search finds the message by a word of the transcript')
  await shot(benPage, '2-notes-card')

  step('the transcript page')
  await card.getByText('Transcript', { exact: true }).click()
  await benPage.getByRole('heading', { name: 'Huddle notes' }).waitFor()
  await benPage.locator('section[aria-label="Transcript"] li').first().waitFor()
  check((await benPage.locator('section[aria-label="Transcript"] li').count()) >= 2, 'the page lists the transcript')
  await shot(benPage, '3-transcript')

  if (driveOn) {
    step('the notes are saved to Drive › Meetings › #standup')
    type Saved = { drive_file: { node_id: string; name: string; folder_id: string | null; path: string[] } | null }
    let saved: Saved = { drive_file: null }
    for (let i = 0; i < 20 && !saved.drive_file; i++) {
      saved = await ben<Saved>('GET', `${ws}/chat/huddle-notes/${notesId}`)
      if (!saved.drive_file) await sleep(1000)
    }
    const file = saved.drive_file
    check(file && file.path.join(' › ') === 'Meetings › #standup' && file.name.startsWith('#standup — ') && file.name.endsWith(' UTC.md'), `Ben sees the file "${file?.name}" in Meetings › #standup`)
    const content = await ben<{ text?: string | null }>('GET', `${ws}/drive/nodes/${file.node_id}/content`)
    const text = content.text ?? ''
    const firstLine = notes.summary.split('\n').find((line) => line.trim() !== '') ?? ''
    check(text.startsWith('# #standup — ') && text.includes(firstLine) && text.indexOf(firstLine) < text.indexOf('## Transcript') && text.includes('Ben Member:**'), 'the file has the title, the notes, then the transcript')
    console.log(`    file:\n${text.split('\n').slice(0, 14).map((line) => `      ${line}`).join('\n')}`)
    const withLink = await ben<{ items: { body: string }[] }>('GET', `${ws}/chat/conversations/${channelId}/messages`)
    check(withLink.items.some((message) => message.body.includes('[Saved to Drive › Meetings › #standup](')), 'the message links the Drive folder')
    await benPage.goto(`${BASE}/chat/${channelId}`)
    await card.getByText('Saved to Drive › Meetings › #standup', { exact: true }).click()
    await benPage.waitForURL((url) => url.pathname === `/drive/${file.folder_id}`)
    await benPage.getByText(file.name).first().click()
    await benPage.locator('[data-drive-preview="markdown"]').getByText('Transcript', { exact: true }).waitFor({ timeout: 15_000 })
    check(true, 'the card link opens the folder, and the file opens as a page')
    await shot(benPage, '4-drive-file')
  }
} catch (error) {
  failed = true
  console.error(error)
} finally {
  for (const browser of browsers) await browser.close()
}
console.log(failed ? 'NOTES E2E FAILED' : 'NOTES E2E PASSED')
process.exit(failed ? 1 : 0)
