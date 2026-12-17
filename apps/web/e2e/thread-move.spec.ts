import { mkdirSync } from 'node:fs'
import { expect, test, type APIRequestContext, type Page } from '@playwright/test'

// Move into thread (.ai/move-to-thread.md) on a real server with the development seed (test@ and member@example.com,
// password "password"): ORBIT_THREAD_MOVE_E2E=1 ORBIT_E2E_URL=… bunx playwright test -c e2e/real-server.config.ts thread-move
// The related-messages check needs the agent sidecar and a ChatGPT sign-in: its answer is stubbed here.
const shots = process.env.ORBIT_E2E_SHOTS ?? '/tmp/thread-move-shots'

async function signIn(page: Page, email: string) {
  await page.goto('/login')
  await page.getByLabel('Email').fill(email)
  await page.getByLabel('Password', { exact: true }).fill('password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).not.toHaveURL(/\/login/)
}

async function shot(page: Page, name: string) {
  await page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== 'running'))
  await page.screenshot({ path: `${shots}/${name}.png` })
}

type Api = { request: APIRequestContext; origin: string; workspace: string }

async function api(page: Page): Promise<Api> {
  const origin = new URL(page.url()).origin
  const workspaces = (await (await page.request.get('/api/v1/workspaces')).json()) as { id: string }[]
  return { request: page.request, origin, workspace: workspaces[0].id }
}

let nonce = 0
async function send(a: Api, conversation: string, body: string): Promise<{ id: string }> {
  const answer = await a.request.post(`/api/v1/workspaces/${a.workspace}/chat/conversations/${conversation}/messages`, {
    data: { body, nonce: `e2e-${Date.now()}-${nonce++}` },
    headers: { Origin: a.origin },
  })
  expect(answer.ok()).toBe(true)
  return ((await answer.json()) as { result: { id: string } }).result
}

test.describe('Move into thread', () => {
  test.skip(!process.env.ORBIT_THREAD_MOVE_E2E, 'needs its own server: see the top of this file')
  test.beforeAll(() => mkdirSync(shots, { recursive: true }))

  test('drag a message onto another one, review the related ones, undo a move', async ({ page, browser }) => {
    await signIn(page, 'test@example.com')
    const me = await api(page)
    const conversations = (await (await page.request.get(`/api/v1/workspaces/${me.workspace}/chat/conversations`)).json()) as { id: string; name: string }[]
    const general = conversations.find((conversation) => conversation.name === 'general')!.id

    const memberContext = await browser.newContext()
    const memberPage = await memberContext.newPage()
    await signIn(memberPage, 'member@example.com')
    const member = await api(memberPage)
    await memberPage.request.post(`/api/v1/workspaces/${member.workspace}/chat/conversations/${general}/join`, { headers: { Origin: member.origin } })

    const run = Date.now().toString(36)
    const mine = await send(me, general, `Should we ship the release on Friday? (${run})`)
    const scott = await send(member, general, `Friday works for me, the release notes are almost done (${run})`)
    await send(me, general, `Anyone up for lunch? (${run})`)
    const related = await send(member, general, `I will finish the release notes tonight (${run})`)
    await memberContext.close()

    // The check's answer: the last message belongs to the thread.
    const relatedRecord = (await (await page.request.get(`/api/v1/workspaces/${me.workspace}/chat/conversations/${general}/messages`)).json()).items.find(
      (item: { id: string }) => item.id === related.id,
    )
    await page.route('**/chat/threads/*/suggestions', (route) => route.fulfill({ json: { items: [relatedRecord], available: true } }))

    await page.setViewportSize({ width: 1400, height: 900 })
    await page.goto(`/chat/${general}`)
    const row = (id: string) => page.locator(`[data-message-row][data-message-id="${id}"]`)
    await expect(row(scott.id)).toBeVisible({ timeout: 60_000 })

    // Drag Scott's message onto mine: it leaves the main list, mine gets a thread.
    await row(scott.id).hover()
    await shot(page, '01-drag-handle')
    // Real mouse steps: a native drag starts only after the pointer moves a little from the handle.
    const from = (await row(scott.id).locator('[data-slot="thread-drag-handle"]').boundingBox())!
    const to = (await row(mine.id).boundingBox())!
    await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2)
    await page.mouse.down()
    await page.mouse.move(from.x - 20, from.y - 10, { steps: 5 })
    await page.mouse.move(to.x + 300, to.y + to.height / 2, { steps: 10 })
    await shot(page, '02-drop-target')
    await page.mouse.up()
    await expect(page.getByText('Moved 1 message to thread')).toBeVisible()
    await expect(row(scott.id)).toHaveCount(0)
    await expect(row(mine.id).getByText('1 reply')).toBeVisible()
    await shot(page, '03-moved-toast')

    // The check found one more: Review shows it ticked, one click moves it.
    await page.getByRole('button', { name: 'Review' }).click()
    const dialog = page.getByRole('dialog', { name: 'Related messages' })
    await expect(dialog.getByRole('checkbox')).toBeChecked()
    await shot(page, '04-review')
    await dialog.getByRole('button', { name: 'Move 1 message' }).click()
    await expect(row(related.id)).toHaveCount(0)
    await expect(row(mine.id).getByText('2 replies')).toBeVisible()

    // The thread has both, in their original order, with the mark.
    await row(mine.id).getByText('2 replies').click()
    const thread = page.locator('[data-slot="message-moved"]')
    await expect(thread).toHaveCount(2)
    await expect(thread.first()).toHaveText('Moved here by Orbit Developer')
    await shot(page, '05-thread')

    // The menu's "Move to thread…" and Undo put a message back in the main list.
    await page.keyboard.press('Escape')
    const lunch = page.locator('[data-message-row]').filter({ hasText: `Anyone up for lunch? (${run})` })
    await lunch.click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Move to thread…' }).click()
    const picker = page.getByRole('dialog', { name: 'Move to thread' })
    await shot(page, '06-picker')
    await picker.getByRole('option').filter({ hasText: `Should we ship the release on Friday? (${run})` }).click()
    await expect(lunch).toHaveCount(0)
    // The newest "Moved" toast is the first one (the check's Review toast can be in front).
    await page.locator('[data-sonner-toast]').filter({ hasText: 'Moved 1 message to thread' }).first().getByRole('button', { name: 'Undo' }).dispatchEvent('click')
    await expect(lunch).toHaveCount(1)
    await shot(page, '07-undone')
  })
})
