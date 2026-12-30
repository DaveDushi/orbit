import { afterEach, expect, test } from 'bun:test'
import { waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ChatContext } from '../../api/chatContext'
import { renderWithWorkspace } from '@/test/renderWithWorkspace'
import { GithubConnectCard } from './GithubConnectCard'

const originalFetch = globalThis.fetch
const originalAssign = window.location.assign
afterEach(() => { globalThis.fetch = originalFetch; window.location.assign = originalAssign; sessionStorage.clear() })

function serve(status: string, login: string | null = null) {
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    if (request.method === 'POST') return Response.json({ authorize_url: 'https://github.com/login/oauth/authorize?client_id=Iv1.abc' })
    return Response.json({ status, login })
  }) as typeof fetch
}

function renderCard(viewer: string, reconnect = false) {
  return renderWithWorkspace(<ChatContext.Provider value={{ client: null, workspaceId: 'workspace-1', currentUserId: viewer }}>
    <GithubConnectCard card={{ driverId: 'ann', reconnect }} />
  </ChatContext.Provider>)
}

test('the driver connects GitHub from the card, and the flow comes back to this chat', async () => {
  serve('disconnected')
  let opened = ''
  window.location.assign = ((url: string) => { opened = url }) as typeof window.location.assign
  const view = renderCard('ann')
  await userEvent.click(await view.findByRole('button', { name: 'Connect GitHub' }))
  await waitFor(() => expect(opened).toBe('https://github.com/login/oauth/authorize?client_id=Iv1.abc'))
  expect(sessionStorage.getItem('orbit:github-return')).toBe(`${window.location.pathname}${window.location.search}`)
})

test('the card says connected once the driver is connected', async () => {
  serve('connected', 'octo')
  const view = renderCard('ann')
  expect(await view.findByText('GitHub connected as octo')).toBeTruthy()
})

test('other people see only the message', async () => {
  let asked = false
  globalThis.fetch = (async () => { asked = true; return Response.json({ status: 'disconnected', login: null }) }) as unknown as typeof fetch
  const view = renderCard('bob')
  await new Promise((resolve) => setTimeout(resolve, 20))
  expect(view.queryByRole('button')).toBeNull()
  expect(asked).toBe(false)
})
