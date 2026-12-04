import { describe, expect, test } from 'bun:test'

import { sheetAction } from './sheet-action'

describe('sheetAction', () => {
  test('a tapped row runs only once the sheet has gone, not while it closes', () => {
    const runs: string[] = []
    const action = sheetAction()
    action.hold(() => runs.push('photo library'))
    expect(runs).toEqual([])
    action.closed()
    expect(runs).toEqual(['photo library'])
  })

  test('the action runs once, and a close without a tap runs nothing', () => {
    const runs: string[] = []
    const action = sheetAction()
    action.closed()
    action.hold(() => runs.push('file'))
    action.closed()
    action.closed()
    expect(runs).toEqual(['file'])
  })

  test('the last tap before the sheet has gone wins', () => {
    const runs: string[] = []
    const action = sheetAction()
    action.hold(() => runs.push('camera'))
    action.hold(() => runs.push('file'))
    action.closed()
    expect(runs).toEqual(['file'])
  })
})
