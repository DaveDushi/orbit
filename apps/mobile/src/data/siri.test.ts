import { describe, expect, test } from 'bun:test'

import { sentDonation, sharedAccounts, siriCallOf, speakableName, vocabulary } from './siri'

const account = (userId: string | undefined, extra: object = {}) => ({ server: 'https://orbit.test', token: `t-${userId}`, slot: `slot${userId}aaaa`, userId, ...extra })

describe('sharedAccounts', () => {
  test('gives the confirmed accounts and the open one', () => {
    const shared = sharedAccounts({ list: [account('u1', { workspaceId: 'w1' }), account('u2'), account(undefined)], active: 'https://orbit.test u2' })
    expect(shared).toEqual({
      active: 'u2',
      accounts: [
        { server: 'https://orbit.test', userId: 'u1', token: 't-u1', workspaceId: 'w1' },
        { server: 'https://orbit.test', userId: 'u2', token: 't-u2' },
      ],
    })
  })

  test('keeps the service token of a server behind Cloudflare Access', () => {
    const access = { clientId: 'id', clientSecret: 'secret' }
    expect(sharedAccounts({ list: [account('u1', { access })], active: 'https://orbit.test u1' })?.accounts[0].access).toEqual(access)
  })

  test('has no open account when it is signed out, and nothing without accounts', () => {
    expect(sharedAccounts({ list: [account('u1')], active: null })?.active).toBeNull()
    expect(sharedAccounts({ list: [account(undefined)], active: 'https://orbit.test ' })).toBeNull()
    expect(sharedAccounts({ list: [], active: null })).toBeNull()
  })
})

describe('speakableName', () => {
  test('says a channel name as words', () => {
    expect(speakableName('eng-backend')).toBe('eng backend')
    expect(speakableName('#design_team')).toBe('design team')
    expect(speakableName('  q4.planning  ')).toBe('q4 planning')
    expect(speakableName('🚀 launch')).toBe('launch')
    expect(speakableName('équipe-café')).toBe('équipe café')
    expect(speakableName('---')).toBe('')
  })
})

describe('vocabulary', () => {
  const people = [
    { id: 'me', name: 'Olivia' },
    { id: 'a', name: 'Ada Lovelace' },
    { id: 'r', name: 'Rachel Green' },
    { id: 'r2', name: 'rachel green' },
    { id: 'j', name: 'José' },
    { id: 'j2', name: 'Jose' },
    { id: 'e', name: '  ' },
  ]
  test('puts the recent people first, each name once, without oneself', () => {
    const { people: names } = vocabulary(people, [], ['r', 'a'], 'me')
    expect(names.map((item) => item.name)).toEqual(['Rachel Green', 'Ada Lovelace', 'Jose'])
  })

  test('gives channels as spoken names', () => {
    const { channels } = vocabulary([], [{ id: 'c1', name: 'eng-backend' }, { id: 'c2', name: 'eng_backend' }, { id: 'c3', name: 'design' }], ['c3'], 'me')
    expect(channels).toEqual([
      { id: 'c3', name: 'design' },
      { id: 'c1', name: 'eng backend' },
    ])
  })

  test('keeps at most 100 of each kind', () => {
    const many = Array.from({ length: 150 }, (_, i) => ({ id: `p${i}`, name: `Person ${String(i).padStart(3, '0')}` }))
    expect(vocabulary(many, [], [], 'me').people).toHaveLength(100)
  })
})

describe('sentDonation', () => {
  const members = [
    { user_id: 'me', display_name: 'Olivia' },
    { user_id: 'r', display_name: 'Rachel Green' },
    { user_id: 'a', display_name: 'Ada' },
  ]
  test('names the other people of a DM', () => {
    expect(sentDonation({ id: 'c', kind: 'dm', name: '', member_ids: ['me', 'r', 'a'] }, members, 'me')).toEqual({
      conversationId: 'c',
      recipients: [
        { id: 'r', name: 'Rachel Green' },
        { id: 'a', name: 'Ada' },
      ],
    })
  })

  test('names a channel by its spoken name', () => {
    expect(sentDonation({ id: 'c', kind: 'public', name: 'eng-backend', member_ids: [] }, members, 'me')).toEqual({ conversationId: 'c', recipients: [], groupName: 'eng backend' })
  })

  test('donates nothing for a DM with oneself or with members not loaded', () => {
    expect(sentDonation({ id: 'c', kind: 'dm', name: '', member_ids: ['me'] }, members, 'me')).toBeNull()
    expect(sentDonation({ id: 'c', kind: 'dm', name: '', member_ids: ['me', 'x'] }, members, 'me')).toBeNull()
  })
})

describe('siriCallOf', () => {
  test('reads a call from Siri', () => {
    expect(siriCallOf({ user_id: 'u', workspace_id: 'w', person_id: 'p', other: 1 })).toEqual({ user_id: 'u', workspace_id: 'w', person_id: 'p' })
  })

  test('refuses anything else', () => {
    expect(siriCallOf(null)).toBeNull()
    expect(siriCallOf({ user_id: 'u', workspace_id: 'w' })).toBeNull()
    expect(siriCallOf({ user_id: 'u', workspace_id: 'w', person_id: '' })).toBeNull()
    expect(siriCallOf({ user_id: 'u', workspace_id: 3, person_id: 'p' })).toBeNull()
  })
})
