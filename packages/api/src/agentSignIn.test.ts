import { describe, expect, test } from 'bun:test'
import { maySignIn, signedIn, signInCard, signInPagePath } from './agentSignIn'

const body = '<@u1> To go on, sign in to **CRM \\*EU\\***. Use **Sign in** below; I go on by myself after that.'

describe('sign-in card', () => {
  test('reads the integration, its name and the driver from the card message', () => {
    expect(signInCard('signin:i1:abc', body)).toEqual({ integrationId: 'i1', integration: 'CRM *EU*', driverId: 'u1' })
    // a member's note has no button; other nonces and a missing mention are not cards
    expect(signInCard('signin:i1:abc', '<@u1> **CRM** needs a sign-in, and only a workspace owner or admin can connect it')).toBeNull()
    expect(signInCard('approve:i1', body)).toBeNull()
    expect(signInCard('signin:', body)).toBeNull()
    expect(signInCard(null, body)).toBeNull()
    expect(signInCard('signin:i1:abc', 'To go on, sign in to **CRM**. <@u1>')).toBeNull()
  })

  test('only the driver gets the button, and the card is done after their sign-in', () => {
    const card = signInCard('signin:i1:abc', body)!
    expect(maySignIn(card, 'u1')).toBe(true)
    expect(maySignIn(card, 'u2')).toBe(false)
    expect(maySignIn(card, null)).toBe(false)
    expect(signedIn([{ elementId: 'sign_in' }])).toBe(true)
    expect(signedIn([{ elementId: 'go' }])).toBe(false)
    expect(signedIn(undefined)).toBe(false)
    expect(signInPagePath('w1', card, 'm1')).toBe('/agent-sign-in?workspace=w1&integration=i1&message=m1')
  })
})
