import { expect, test } from 'bun:test'
import { fireEvent, render, waitFor } from '@testing-library/react'
import { ConnectionIds } from './ConnectionIds'

test('connection fields copy the origin, workspace, agent profile and signed-in user independently', async () => {
  const agent = { id: 'profile', user_id: 'bot' }
  const view = render(<ConnectionIds agent={agent} workspaceId="workspace" userId="me" />)
  const clipboard = navigator.clipboard
  const originalWrite = clipboard.writeText
  let copied = ''
  try {
    clipboard.writeText = async (text) => { copied = text }
    for (const [label, value] of [
      ['Server URL', window.location.origin],
      ['Workspace ID', 'workspace'],
      ['Agent ID', 'profile'],
      ['Your User ID', 'me'],
    ]) {
      expect((view.getByLabelText(new RegExp(label)) as HTMLInputElement).value).toBe(value)
      const button = view.getByRole('button', { name: 'Copy ' + label.toLowerCase() })
      fireEvent.click(button)
      await waitFor(() => expect(button.textContent).toContain('Copied'))
      expect(copied).toBe(value)
    }
  } finally {
    clipboard.writeText = originalWrite
  }
})

test('uses the connection IDs returned by the card and waits for the current user', () => {
  const agent = {
    id: 'fallback-profile', user_id: 'bot',
    external: {
      workspace_id: 'push-team', agent_id: 'push-app',
      scopes: [], allow_dms: true, projects: [], last_seen_at: null, tokens: [], connections: [],
    },
  }
  const view = render(<ConnectionIds agent={agent} workspaceId="fallback-workspace" />)
  expect((view.getByLabelText(/Workspace ID/) as HTMLInputElement).value).toBe('push-team')
  expect((view.getByLabelText(/Agent ID/) as HTMLInputElement).value).toBe('push-app')
  expect(view.queryByLabelText(/Your User ID/)).toBeNull()
})
