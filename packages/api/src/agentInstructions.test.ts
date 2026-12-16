import { describe, expect, test } from 'bun:test'
import { servicesSummary } from './agentIntegrations'
import { instructionsLength, instructionsPreview, instructionsSummary, modelAccessSummary } from './agent'

describe('instructionsPreview', () => {
  test('keeps the first lines with text and the blank lines between them', () => {
    const text = '# Title\n\n## About\nOne line.\n\n## Voice\n- Warm\n- Clear'
    expect(instructionsPreview(text)).toEqual({ text: '# Title\n\n## About\nOne line.\n\n## Voice', cut: true })
  })

  test('short text is not cut', () => {
    expect(instructionsPreview('Answer in German.\r\n\r\nSprints start on Mondays.\n\n')).toEqual({ text: 'Answer in German.\n\nSprints start on Mondays.', cut: false })
  })

  test('closes a code fence that the cut leaves open', () => {
    expect(instructionsPreview('Intro\n```\nline 1\nline 2\nline 3\n```', 3)).toEqual({ text: 'Intro\n```\nline 1\n```', cut: true })
  })
})

test('instructionsLength counts code points of the trimmed text, as the server does', () => {
  expect(instructionsLength('  héllo 👋\r\n')).toBe(7)
})

test('instructionsSummary', () => {
  expect(instructionsSummary({ instructions: '  ', updated_at: null })).toBe('None yet')
  expect(instructionsSummary({ instructions: 'x'.repeat(4812), updated_at: null })).toBe(`${(4812).toLocaleString()} characters`)
})

test('modelAccessSummary', () => {
  const models = [{ id: 'claude-sonnet-5-5', name: 'Claude Sonnet 5.5', input_usd_per_mtok: 3, output_usd_per_mtok: 15, cache_read_usd_per_mtok: 0.3, cache_write_usd_per_mtok: 3.75 }]
  expect(modelAccessSummary({ configured: false, key_last4: null, model: 'claude-sonnet-5-5', models, budget_usd: null, spent_usd: 0 })).toBe('No key')
  expect(modelAccessSummary({ configured: true, key_last4: 'abcd', model: 'claude-sonnet-5-5', models, budget_usd: 100, spent_usd: 12.4 }))
    .toBe(`Claude Sonnet 5.5 · key …abcd · ${(12.4).toLocaleString(undefined, { style: 'currency', currency: 'USD' })} of ${(100).toLocaleString(undefined, { style: 'currency', currency: 'USD' })} this month`)
})

test('servicesSummary', () => {
  const tool = (enabled: boolean) => ({ name: 'x', title: null, description: '', enabled, read_only: false })
  expect(servicesSummary([], 0)).toBe('None yet')
  expect(servicesSummary([{ tools: [tool(true), tool(false)] }, { tools: null }], 1)).toBe('2 services · 1 needs sign-in · 1 tool on')
})
