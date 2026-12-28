import { describe, expect, test } from 'bun:test'
import { fromAddressesFromText, heartbeatTimes, heartbeatWhy, limitPausedLabel, toggleDay, topicsFromText, triggerEventLabel, triggerFormProblem, triggerVerifyLabel } from './scheduled'

describe('heartbeatTimes', () => {
  test('lists each beat from the first hour to the last, by the step', () => {
    expect(heartbeatTimes({ every_hours: 3, start_hour: 9, end_hour: 16, work_days_text: 'Sun–Thu' })).toBe('Sun–Thu at 9:00, 12:00 and 15:00')
    expect(heartbeatTimes({ every_hours: 1, start_hour: 9, end_hour: 9, work_days_text: 'every day' })).toBe('Every day at 9:00')
    expect(heartbeatTimes({ every_hours: 4, start_hour: 8, end_hour: 12, work_days_text: 'Mon–Fri' })).toBe('Mon–Fri at 8:00 and 12:00')
  })
})

describe('heartbeatWhy', () => {
  const beat = { source: 'default' as const, enabled: true, default_on: true, personal: true, team_pa: false }
  test('says who gives the person their check-ins and why', () => {
    expect(heartbeatWhy(beat)).toBe('On by default: your personal PA.')
    expect(heartbeatWhy({ ...beat, team_pa: true })).toContain('the Team PA gives you your personal check-ins')
    expect(heartbeatWhy({ ...beat, enabled: false, personal: false })).toBe('Off: another agent is your personal PA.')
    expect(heartbeatWhy({ ...beat, enabled: false, personal: false, team_pa: true })).toContain('checks in on the team')
    expect(heartbeatWhy({ ...beat, source: 'user', enabled: false })).toBe('Your choice.')
  })
})

describe('toggleDay', () => {
  test('adds and removes a day, sorted, and never leaves no day', () => {
    expect(toggleDay([1, 2, 3, 4, 5], 0)).toEqual([0, 1, 2, 3, 4, 5])
    expect(toggleDay([0, 1, 2, 3, 4, 5], 5)).toEqual([0, 1, 2, 3, 4])
    expect(toggleDay([3], 3)).toEqual([3])
  })
})

describe('routine triggers', () => {
  test('topicsFromText takes one topic per line or comma, once each', () => {
    expect(topicsFromText(' FULFILLMENT_ORDERS_FULFILLMENT_REQUEST_REJECTED,\nRETURNS_REQUEST\n\n RETURNS_REQUEST ')).toEqual([
      'FULFILLMENT_ORDERS_FULFILLMENT_REQUEST_REJECTED',
      'RETURNS_REQUEST',
    ])
    expect(topicsFromText('  ')).toEqual([])
  })

  test('fromAddressesFromText and fromAddressesProblem take exact addresses only', () => {
    expect(fromAddressesFromText(' Orders@Example.com,\nboss@x.com  orders@example.com ')).toEqual(['orders@example.com', 'boss@x.com'])
    expect(triggerFormProblem({ name: 'M', verify: 'orbit-mail', mailbox_id: 'b', from_addresses: ['a@b.com'] })).toBeNull()
    expect(triggerFormProblem({ name: 'M', verify: 'orbit-mail', mailbox_id: 'b', from_addresses: ['*@b.com'] })).toContain('not a mail address')
    expect(triggerFormProblem({ name: 'M', verify: 'orbit-mail', mailbox_id: 'b', from_addresses: ['"Boss" <a@b.com>'] })).toContain('not a mail address')
    const many = Array.from({ length: 21 }, (_, n) => `a${n}@b.com`)
    expect(triggerFormProblem({ name: 'M', verify: 'orbit-mail', mailbox_id: 'b', from_addresses: many })).toContain('at most 20')
  })

  test('triggerFormProblem asks for what is missing', () => {
    expect(triggerFormProblem({ name: ' ', verify: 'token-only' })).toBe('Give the trigger a name.')
    expect(triggerFormProblem({ name: 'Shop', verify: 'shopify' })).toContain('Shopify integration')
    expect(triggerFormProblem({ name: 'Shop', verify: 'shopify', integration_id: 'i1' })).toBeNull()
    expect(triggerFormProblem({ name: 'Shop', verify: 'hmac-sha256', secret: 'short' })).toContain('16')
    expect(triggerFormProblem({ name: 'Shop', verify: 'hmac-sha256' })).toBeNull()
    expect(triggerFormProblem({ name: 'Mail', verify: 'orbit-mail' })).toBe('Pick the mailbox.')
    expect(triggerFormProblem({ name: 'Mail', verify: 'orbit-mail', mailbox_id: 'm1' })).toBeNull()
  })

  test('labels say how a trigger checks and what happened to an event', () => {
    expect(triggerVerifyLabel({ verify: 'shopify', integration_name: 'Shopify', signature_header: null, mailbox_name: null })).toBe('Shopify signature (Shopify app secret)')
    expect(triggerVerifyLabel({ verify: 'hmac-sha256', integration_name: null, signature_header: 'X-Signature', mailbox_name: null })).toBe('HMAC-SHA256 in X-Signature')
    expect(triggerEventLabel('started')).toBe('Ran')
    expect(triggerEventLabel('filtered')).toBe('Other topic')
  })
})

test('an active routine paused by a used budget says until when; a routine that runs or one a person paused does not', () => {
  const january = Date.UTC(2027, 0, 1)
  expect(limitPausedLabel({ status: 'active', limit_paused_until: january })).toBe('Paused until Jan 1 — budget used')
  expect(limitPausedLabel({ status: 'active', limit_paused_until: null })).toBeNull()
  expect(limitPausedLabel({ status: 'active' })).toBeNull()
  expect(limitPausedLabel({ status: 'paused', limit_paused_until: january })).toBeNull()
})
