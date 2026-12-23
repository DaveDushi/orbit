import { describe, expect, test } from 'bun:test'
import { type AgentActivity, WORKING_TEXT, activityBody, activityOf, activitySummary, canStopRun, formatDuration, isWorkingComment, liveLine, stepView } from './agentActivity'

const activity = (change: Partial<AgentActivity>): AgentActivity => ({ type: 'agent_activity', status: 'done', started_at: 1_000, steps: [], ...change })

describe('agent activity', () => {
  test('finds the activity among the blocks', () => {
    const block = activity({})
    expect(activityOf([{ type: 'ui' }, block])).toBe(block)
    expect(activityOf([{ type: 'ui' }])).toBeNull()
    expect(activityOf(null)).toBeNull()
  })

  test('a step reads in plain words, with its target apart and in the past once done', () => {
    expect(stepView({ tool: 'search_tasks', label: 'Searching tasks for “onboarding”' })).toEqual({ text: 'Searched tasks', target: 'onboarding', kind: 'search', count: 1, failed: false })
    expect(stepView({ tool: 'read_page', label: 'Reading a page', count: 3 })).toMatchObject({ text: 'Read a page', target: null, kind: 'read', count: 3 })
    expect(stepView({ tool: 'create_page', label: 'Creating page “Wellrox onboarding”' })).toMatchObject({ text: 'Created page', target: 'Wellrox onboarding', kind: 'write' })
    expect(stepView({ tool: 'use_integration', label: 'Using shopify → api request', error: 'HTTP 500' })).toMatchObject({ text: 'Used shopify → api request', kind: 'integration', failed: true })
    // a quote in the middle is not a target; an unknown verb stays
    expect(stepView({ tool: 'create_label_rule', label: 'Adding the label rule “Bug” → Dana' }).target).toBeNull()
    expect(stepView({ tool: 'x', label: 'Frobnicating' }).text).toBe('Frobnicating')
    // a working run's last step is still going
    expect(stepView({ tool: 'drive_read', label: 'Reading a Drive file' }, false).text).toBe('Reading a Drive file')
  })

  test('the collapsed line counts every call, the failed ones and the time', () => {
    const steps = [
      { tool: 'search_tasks', label: 'Searching tasks' },
      { tool: 'read_page', label: 'Reading a page', count: 3 },
      { tool: 'use_integration', label: 'Using x', error: 'HTTP 500' },
    ]
    expect(activitySummary(activity({ steps, ended_at: 43_000 }))).toBe('5 steps · 1 failed · 42 s')
    expect(activitySummary(activity({ steps: steps.slice(0, 1), omitted: 2, ended_at: 1_000 }))).toBe('3 steps · 0 s')
    expect(activitySummary(activity({ steps: steps.slice(0, 1) }))).toBe('1 step')
  })

  test('durations', () => {
    expect(formatDuration(41_600)).toBe('42 s')
    expect(formatDuration(185_000)).toBe('3 min 5 s')
    expect(formatDuration(120_000)).toBe('2 min')
    expect(formatDuration(3_840_000)).toBe('1 h 4 min')
  })

  test('a working run shows one live line and not the placeholder text', () => {
    expect(liveLine(activity({ status: 'working' }))).toBe('Working…')
    expect(liveLine(activity({ status: 'working', steps: [{ tool: 'drive_read', label: 'Reading a Drive file' }] }))).toBe('Working · reading a Drive file…')
    const working = activity({ status: 'working' })
    expect(activityBody(WORKING_TEXT, working)).toBe('')
    expect(activityBody(`**Routine**\n\n${WORKING_TEXT}`, working)).toBe('**Routine**')
    expect(activityBody('Half of the answer', working)).toBe('Half of the answer')
    // a finished run, and a message without an activity, keep their text
    expect(activityBody(WORKING_TEXT, activity({}))).toBe(WORKING_TEXT)
    expect(activityBody(WORKING_TEXT, null)).toBe(WORKING_TEXT)
  })
})

describe('stopping a run', () => {
  test('Stop shows on a working run for its driver and for owners and admins only', () => {
    const working = activity({ status: 'working', driver_id: 'ann' })
    expect(canStopRun(working, 'ann', false)).toBe(true)
    expect(canStopRun(working, 'bob', false)).toBe(false)
    expect(canStopRun(working, 'bob', true)).toBe(true)
    expect(canStopRun(working, undefined, false)).toBe(false)
    // a run that names no driver: admins only; a finished run: nobody
    expect(canStopRun(activity({ status: 'working' }), 'ann', false)).toBe(false)
    expect(canStopRun(activity({ status: 'done', driver_id: 'ann' }), 'ann', true)).toBe(false)
    expect(canStopRun(null, 'ann', true)).toBe(false)
  })

  test('a task or doc comment is still being written while it starts with the working text', () => {
    expect(isWorkingComment(`${WORKING_TEXT}\n\n• Reading a page`)).toBe(true)
    expect(isWorkingComment('Done. ⏳ Working on it… was earlier')).toBe(false)
    expect(isWorkingComment('⏹ Stopped by Ann.')).toBe(false)
  })
})
