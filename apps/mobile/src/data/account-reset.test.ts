import { expect, test } from 'bun:test'

import { readDraft, writeDraft } from './pull-drafts'
import { applyBrowserEvent, browserFrame } from './agent-browser'
import { resetAccountState } from './account-reset'

test('another account opens without the drafts and agent frames of the one before', () => {
  writeDraft('pr:acme/repo/1', 'half a comment')
  applyBrowserEvent({ type: 'frame', conversation_id: 'c1', url: 'https://example.com' })
  resetAccountState()
  expect(readDraft('pr:acme/repo/1')).toBe('')
  expect(browserFrame('c1', null)).toBeNull()
})
