import { describe, expect, test } from 'bun:test'
import { APPROVAL_LIFETIME_MS, approvalQuestion, mayAnswer } from './agentApprovals'

describe('approval question card', () => {
  test('reads the approval, the offer and the driver from the question message', () => {
    expect(approvalQuestion('approve:a1:always', '<@u1> I need your approval')).toEqual({ approvalId: 'a1', offersAlways: true, driverId: 'u1' })
    expect(approvalQuestion('approve:a1', ' <@u1> I need')).toEqual({ approvalId: 'a1', offersAlways: false, driverId: 'u1' })
    // a question without a leading mention has no driver: nobody gets buttons
    expect(approvalQuestion('approve:a1', 'I need <@u1>')?.driverId).toBeNull()
    expect(approvalQuestion('egress:c1', '<@u1>')).toBeNull()
    expect(approvalQuestion('approve:', '<@u1>')).toBeNull()
    expect(approvalQuestion(null, '<@u1>')).toBeNull()
  })

  test('only the driver answers, and only before the question expires', () => {
    const question = approvalQuestion('approve:a1:always', '<@u1> I need your approval')!
    expect(mayAnswer(question, 'u1', 1_000, 1_000)).toBe(true)
    expect(mayAnswer(question, 'u2', 1_000, 1_000)).toBe(false)
    expect(mayAnswer(question, null, 1_000, 1_000)).toBe(false)
    expect(mayAnswer(question, 'u1', 1_000, 1_000 + APPROVAL_LIFETIME_MS)).toBe(false)
  })
})
