import { describe, expect, test } from 'bun:test'
import { APPROVAL_LIFETIME_MS, approvalAnswerOf, approvalCardState, approvalQuestion, approvalText, alwaysRecipients, alwaysRecipientsButton, alwaysButton, mayAnswer, riskyNote, type ApprovalAnswer } from './agentApprovals'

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

  test('the card replaces the reply instructions and keeps what Always allow saves and why it is risky', () => {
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
    // a risky action offers Always allow too: the button says it is risky, the risk stays as information
    const risky = approvalText(`${question}${reply}\nThis is a risky action (sending to people outside Orbit).\nTo stop asking for “Wellrox: addproductcomment”, use **Always allow (risky)** on this question (you can remove it in Settings → Agentic → You).`)
    expect(risky).toEqual({ text: question, alwaysLabel: 'Wellrox: addproductcomment', risky: 'sending to people outside Orbit' })
    expect(alwaysButton(risky.risky)).toBe('Always allow (risky)')
    expect(alwaysButton(null)).toBe('Always allow')
    // an email's Always allow is per recipient
    const offer = approvalText(`${question}${reply}\nTo stop asking for “Send email to a@x.test, b@y.test”, use **Always allow** on this question (you can remove it in Settings → Agentic).`)
    expect(alwaysRecipients(offer.alwaysLabel)).toEqual(['a@x.test', 'b@y.test'])
    expect(alwaysRecipients('Shopify: POST /graphql.json')).toEqual([])
    expect(alwaysRecipientsButton(['a@x.test'], 2)).toBe('Always allow for a@x.test')
    expect(alwaysRecipientsButton(['a@x.test', 'b@y.test'], 2)).toBe('Always allow both')
    expect(alwaysRecipientsButton(['a', 'b', 'c'], 4)).toBe('Always allow these 3')
    expect(riskyNote('money, payments, orders, prices and stock')).toBe('Risky: money, payments, orders, prices and stock.')
    // a question in another form (a job's) stays whole
    const job = '<@u1> I need your approval for one job. Reply **yes** in this thread within 30 minutes to run all of it.'
    expect(approvalText(job)).toEqual({ text: job, alwaysLabel: null, risky: null })
  })

  test('an answered question shows its answer from the server, on every device, and no buttons', () => {
    const question = approvalQuestion('approve:a1:always', '<@u1> I need your approval')!
    const answer: ApprovalAnswer = { type: 'agent_approval', approval_id: 'a1', answer: 'allowed', by_id: 'u1', by_name: 'David Dusi', at: 5_000 }
    expect(approvalAnswerOf([{ type: 'ui' }, answer])).toEqual(answer)
    expect(approvalAnswerOf([{ type: 'ui' }])).toBeNull()
    expect(approvalAnswerOf(null)).toBeNull()
    // the driver on another device, and someone else, also after the question would have expired
    expect(approvalCardState(question, answer, 'u1', 1_000, 1_000)).toEqual({ kind: 'answered', answer: 'allowed', text: 'Allowed once by you', at: 5_000 })
    expect(approvalCardState(question, { ...answer, answer: 'always' }, 'u2', 1_000, 1_000 + APPROVAL_LIFETIME_MS)?.kind).toBe('answered')
    expect(approvalCardState(question, { ...answer, answer: 'denied' }, 'u2', 1_000, 1_000)).toMatchObject({ text: 'Denied by David Dusi' })
    // open: buttons for the driver only; past its time it is closed for everyone
    expect(approvalCardState(question, null, 'u1', 1_000, 1_000)).toEqual({ kind: 'open' })
    expect(approvalCardState(question, null, 'u2', 1_000, 1_000)).toBeNull()
    expect(approvalCardState(question, null, 'u1', 1_000, 1_000 + APPROVAL_LIFETIME_MS)?.kind).toBe('closed')
  })

  test("the answer that starts an answered question's body goes to the card, not the text", () => {
    const question = '<@u1> I need your approval to move a file to the Trash:\n```\nplan.pdf\n```'
    expect(approvalText(`✅ **Allowed once** by David Dusi\n\n${question}`).text).toBe(question)
    expect(approvalText(`🚫 **Denied** by A \\*B\n\n${question}`).text).toBe(question)
    expect(approvalText(`✅ **Always allowed** by David\n\n${question}`).text).toBe(question)
    // the old app hides its buttons: the body no longer starts with the driver's mention
    expect(approvalQuestion('approve:a1', `✅ **Allowed once** by David Dusi\n\n${question}`)?.driverId).toBeNull()
  })
})
