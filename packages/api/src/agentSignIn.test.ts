import { describe, expect, test } from 'bun:test'
import { mayAskAdmin, maySignIn, signedIn, signInCard, signInEnded, signInPagePath } from './agentSignIn'

const body = '<@u1> To go on, sign in to **CRM \\*EU\\***. Use **Sign in** below; I go on by myself after that.'

describe('sign-in card', () => {
  test('reads the integration, its name and the driver from the card message', () => {
    expect(signInCard('signin:i1:abc', body)).toEqual({ integrationId: 'i1', catalogId: null, integration: 'CRM *EU*', driverId: 'u1', canSignIn: true })
    // a member's card: no Connect, but Ask an admin
    expect(signInCard('signin:i1:abc', '<@u1> **CRM** needs a sign-in, and only a workspace owner or admin can connect it')).toEqual({ integrationId: 'i1', catalogId: null, integration: 'CRM', driverId: 'u1', canSignIn: false })
    // a catalog entry the workspace has not added (Connectors)
    expect(signInCard('connect:klaviyo:abc', '<@u1> To go on, add and connect **Klaviyo**. It is not set up')).toEqual({ integrationId: '', catalogId: 'klaviyo', integration: 'Klaviyo', driverId: 'u1', canSignIn: true })
    expect(signInCard('connect:klaviyo:abc', '<@u1> **Klaviyo** is not set up in this workspace yet, and only')?.canSignIn).toBe(false)
    // other nonces and a missing mention are not cards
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
    const member = signInCard('signin:i1:abc', '<@u1> **CRM** needs a sign-in to the team')!
    expect(maySignIn(member, 'u1')).toBe(false)
    expect(mayAskAdmin(member, 'u1')).toBe(true)
    expect(mayAskAdmin(member, 'u2')).toBe(false)
    expect(mayAskAdmin(card, 'u1')).toBe(false)
    const catalog = signInCard('connect:klaviyo:abc', '<@u1> To go on, add and connect **Klaviyo**.')!
    expect(signInPagePath('w1', catalog, 'm1')).toBe('/agent-sign-in?workspace=w1&integration=&message=m1&catalog=klaviyo')
    expect(signInEnded('<@u1> To go on, sign in to **CRM**. The sign-in has ended. Use')).toBe(true)
    expect(signInEnded(body)).toBe(false)
  })
})
