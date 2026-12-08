import { describe, expect, test } from 'bun:test'
import { agentRunStatusView, agentSummaryLine } from './agent'

describe('agentRunStatusView', () => {
  test('only a missing ChatGPT sign-in offers Connect; ready and workspace-paid agents run', () => {
    expect(agentRunStatusView('needs_signin')).toEqual({ label: 'Needs your ChatGPT sign-in', blocked: true, connect: true })
    expect(agentRunStatusView('ready')?.blocked).toBe(false)
    expect(agentRunStatusView('workspace')).toEqual({ label: 'Paid by the workspace', blocked: false, connect: false })
    expect(agentRunStatusView('budget_spent')).toEqual({ label: 'Budget used up', blocked: true, connect: false })
    expect(agentRunStatusView('no_workspace_key')?.connect).toBe(false)
    expect(agentRunStatusView(undefined)).toBeNull()
  })
})

describe('agentSummaryLine', () => {
  test('the summary first, else the first non-empty line of the instructions, cut at 140 characters', () => {
    expect(agentSummaryLine({ summary: 'Finds facts.', instructions: 'Long text' })).toBe('Finds facts.')
    expect(agentSummaryLine({ summary: '', instructions: '\n  You are Arthur.  \nMore' })).toBe('You are Arthur.')
    const line = agentSummaryLine({ instructions: 'x'.repeat(300) })
    expect(line.length).toBe(140)
    expect(line.endsWith('…')).toBe(true)
    expect(agentSummaryLine({ instructions: '' })).toBe('')
  })
})
