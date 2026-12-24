import { execFileSync } from 'node:child_process'
import { mkdirSync } from 'node:fs'
import { expect, test, type APIRequestContext, type Page } from '@playwright/test'

// Move into thread (.ai/move-to-thread.md) on a real server with the development seed (test@ and member@example.com,
// password "password"): ORBIT_THREAD_MOVE_E2E=1 ORBIT_E2E_URL=… bunx playwright test -c e2e/real-server.config.ts thread-move
// The related-messages check needs a model: its answer is stubbed here. With ORBIT_E2E_SQLITE (the server's SQLite
// file), one message gets a finished agent run's activity, as an agent's answer has (the API cannot post one).
const shots = process.env.ORBIT_E2E_SHOTS ?? '/tmp/thread-move-shots'

async function signIn(page: Page, email: string) {
  await page.goto('/login')
  await page.getByLabel('Email').fill(email)
  await page.getByLabel('Password', { exact: true }).fill('password')
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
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

  test('a member moves other people’s messages and an agent’s answer, reviews the related ones, undoes a move', async ({ page, browser }) => {
    // test@ (an owner) writes every message; member@ moves them: the author of neither message and no manager.
    const authorContext = await browser.newContext()
    const authorPage = await authorContext.newPage()
    await signIn(authorPage, 'test@example.com')
    const author = await api(authorPage)
    const conversations = (await (await authorPage.request.get(`/api/v1/workspaces/${author.workspace}/chat/conversations`)).json()) as { id: string; name: string }[]
    const general = conversations.find((conversation) => conversation.name === 'general')!.id
    const run = Date.now().toString(36)
    const root = await send(author, general, `Should we ship the release on Friday? (${run})`)
    const reply = await send(author, general, `Friday works for me, the release notes are almost done (${run})`)
    await send(author, general, `Anyone up for lunch? (${run})`)
    const agent = await send(author, general, `I checked the board: 3 of the 4 release blockers are closed (${run})`)
    const related = await send(author, general, `I will finish the release notes tonight (${run})`)
    if (process.env.ORBIT_E2E_SQLITE) {
      const activity = JSON.stringify([{ type: 'agent_activity', status: 'done', started_at: Date.now() - 5000, ended_at: Date.now(), steps: [{ tool: 'search_tasks', label: 'Searching tasks for “release”' }] }])
      execFileSync('sqlite3', [process.env.ORBIT_E2E_SQLITE, `UPDATE chat_messages SET blocks = '${activity}' WHERE id = '${agent.id}'`])
    }
    const records = (await (await authorPage.request.get(`/api/v1/workspaces/${author.workspace}/chat/conversations/${general}/messages`)).json()).items as { id: string }[]
    await authorContext.close()

    await signIn(page, 'member@example.com')
    const me = await api(page)
    await page.request.post(`/api/v1/workspaces/${me.workspace}/chat/conversations/${general}/join`, { headers: { Origin: me.origin } })
    // The check's answer: the agent's answer and the last message belong to the thread.
    const suggested = records.filter((item) => item.id === agent.id || item.id === related.id)
    await page.route('**/chat/threads/*/suggestions', (route) => route.fulfill({ json: { items: suggested, available: true } }))

    await page.setViewportSize({ width: 1400, height: 900 })
    await page.goto(`/chat/${general}`)
    const row = (id: string) => page.locator(`[data-message-row][data-message-id="${id}"]`)
    await expect(row(reply.id)).toBeVisible({ timeout: 60_000 })

    // Drag test@'s message onto test@'s other one: it leaves the main list, the root gets a thread.
    await row(agent.id).hover()
    await expect(row(agent.id).locator('[data-slot="thread-drag-handle"]')).toBeVisible()
    await shot(page, '01-drag-handle-agent')
    await row(reply.id).hover()
    // Real mouse steps: a native drag starts only after the pointer moves a little from the handle.
    const from = (await row(reply.id).locator('[data-slot="thread-drag-handle"]').boundingBox())!
    const to = (await row(root.id).boundingBox())!
    await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2)
    await page.mouse.down()
    await page.mouse.move(from.x - 20, from.y - 10, { steps: 5 })
    await page.mouse.move(to.x + 300, to.y + to.height / 2, { steps: 10 })
    await shot(page, '02-drop-target')
    // One more step after the screenshot: the drop goes where the last dragover was.
    await page.mouse.move(to.x + 310, to.y + to.height / 2, { steps: 2 })
    await page.mouse.up()
    await expect(page.getByText('Moved 1 message to thread')).toBeVisible()
    await expect(row(reply.id)).toHaveCount(0)
    await expect(row(root.id).getByText('1 reply')).toBeVisible()
    await shot(page, '03-moved-toast')

    // The check found two more: Review shows them ticked, with Select all; one click moves them.
    await page.getByRole('button', { name: 'Review' }).click()
    const dialog = page.getByRole('dialog', { name: 'Related messages' })
    const all = dialog.getByRole('checkbox', { name: 'Select all' })
    await expect(all).toBeChecked()
    await shot(page, '04-review')
    await all.click()
    await expect(dialog.getByRole('button', { name: 'Move 0 messages' })).toBeDisabled()
    await all.click()
    await dialog.getByRole('button', { name: 'Move 2 messages' }).click()
    await expect(row(related.id)).toHaveCount(0)
    await expect(row(agent.id)).toHaveCount(0)
    await expect(row(root.id).getByText('3 replies')).toBeVisible()

    // The thread has them, in their original order, with the mark of who moved them.
    await row(root.id).getByText('3 replies').click()
    const thread = page.locator('[data-slot="message-moved"]')
    await expect(thread).toHaveCount(3)
    await expect(thread.first()).toHaveText('Moved here by Orbit Member')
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
