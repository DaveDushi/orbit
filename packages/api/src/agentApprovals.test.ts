import { describe, expect, test } from 'bun:test'
import { APPROVAL_LIFETIME_MS, approvalQuestion, approvalText, mayAnswer } from './agentApprovals'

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

  test('the card replaces the reply instructions and keeps what Always allow saves or why it always asks', () => {
    const question = '<@u1> I need your approval to run this outside Orbit:\n**Shopify: POST /graphql.json**\n(The exact request is under Details.)'
    const reply = '\nReply **yes** in this thread within 30 minutes to allow it once. Any other answer does not allow it.'
    expect(approvalText(`${question}${reply}\nTo stop asking for “Shopify: POST /graphql.json mutation articleUpdate”, use **Always allow** on this question (you can remove it in Settings → Agentic).`)).toEqual({
      text: question,
      alwaysLabel: 'Shopify: POST /graphql.json mutation articleUpdate',
      risky: null,
    })
    expect(approvalText(`${question}${reply}\nThis is a risky action (money, payments, orders, prices and stock): it asks every time.`)).toEqual({
      text: question,
      alwaysLabel: null,
      risky: 'money, payments, orders, prices and stock',
    })
    expect(approvalText(`${question}${reply}`)).toEqual({ text: question, alwaysLabel: null, risky: null })
    // a question in another form (a job's) stays whole
    const job = '<@u1> I need your approval for one job. Reply **yes** in this thread within 30 minutes to run all of it.'
    expect(approvalText(job)).toEqual({ text: job, alwaysLabel: null, risky: null })
  })
})
