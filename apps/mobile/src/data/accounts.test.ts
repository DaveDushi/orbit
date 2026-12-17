import { expect, test } from 'bun:test'

import { accessChanges, accountKey, activeAccount, addAccount, NO_ACCOUNTS, parseAccess, parseAccounts, removeAccount, serializeAccounts, sessionHeaders, storedSlots, tokenChanges, updateAccount } from './accounts'

const cloud = { server: 'https://app.orbit.so', token: 't1', slot: 'slotcloud1', userId: 'u1', name: 'Ada', email: 'ada@example.com' }
const own = { server: 'https://orbit.example.com', token: 't2', slot: 'slotown001', userId: 'u9' }

test('the stored list holds no token; each token is read by its slot', () => {
  const accounts = addAccount(addAccount(NO_ACCOUNTS, cloud), own)
  const raw = serializeAccounts(accounts)
  expect(raw).not.toContain('t1')
  expect(raw).not.toContain('t2')
  expect(storedSlots(raw)).toEqual(['slotcloud1', 'slotown001'])
  expect(parseAccounts(raw, { slotcloud1: 't1', slotown001: 't2' }, null, null)).toEqual(accounts)
  // an account whose token is gone from the keychain is left out
  expect(parseAccounts(raw, { slotown001: 't2' }, null, null)).toEqual({ list: [own], active: accountKey(own) })
})

test('reads the session an older version saved as the one open account', () => {
  const accounts = parseAccounts(null, {}, JSON.stringify({ server: cloud.server, token: 'old' }), 'w1', 'legacyslot1')
  expect(accounts.list).toEqual([{ server: cloud.server, token: 'old', slot: 'legacyslot1', workspaceId: 'w1' }])
  expect(activeAccount(accounts)?.token).toBe('old')
})

test('reads bad or missing data as no accounts', () => {
  expect(parseAccounts(null, {}, null, null)).toEqual(NO_ACCOUNTS)
  expect(parseAccounts('{', {}, null, null)).toEqual(NO_ACCOUNTS)
  expect(parseAccounts(null, {}, '{"server":1}', null)).toEqual(NO_ACCOUNTS)
  // a slot that could leave its keychain key or file name is refused
  expect(storedSlots(JSON.stringify({ list: [{ server: 's', slot: '../../x' }], active: null }))).toEqual([])
  // an open key that matches no account opens none
  const raw = JSON.stringify({ list: [{ ...cloud, token: undefined }, { server: 2 }], active: 'gone' })
  expect(parseAccounts(raw, { slotcloud1: 't1' }, null, null)).toEqual({ list: [cloud], active: null })
})

test('a new sign-in opens its account; the same user again replaces the old session and keeps its slot', () => {
  let accounts = addAccount(NO_ACCOUNTS, cloud)
  accounts = addAccount(accounts, own)
  expect(activeAccount(accounts)).toEqual(own)
  accounts = addAccount(accounts, { ...cloud, token: 't3', slot: 'newslot001' })
  expect(accounts.list.map((item) => [item.token, item.slot])).toEqual([['t2', 'slotown001'], ['t3', 'slotcloud1']])
  expect(activeAccount(accounts)?.token).toBe('t3')
})

test('removing the open account leaves none open, removing another keeps it', () => {
  const both = addAccount(addAccount(NO_ACCOUNTS, cloud), own)
  expect(removeAccount(both, accountKey(cloud))).toEqual({ list: [own], active: accountKey(own) })
  expect(removeAccount(both, accountKey(own))).toEqual({ list: [cloud], active: null })
})

test('the keychain stores new and changed tokens and deletes only the removed account', () => {
  const both = addAccount(addAccount(NO_ACCOUNTS, cloud), own)
  expect(tokenChanges(NO_ACCOUNTS, both)).toEqual({ set: [['slotcloud1', 't1'], ['slotown001', 't2']], remove: [] })
  expect(tokenChanges(both, removeAccount(both, accountKey(own)))).toEqual({ set: [], remove: ['slotown001'] })
  expect(tokenChanges(both, updateAccount(both, accountKey(cloud), { workspaceId: 'w2' }))).toEqual({ set: [], remove: [] })
  expect(tokenChanges(both, addAccount(both, { ...cloud, token: 't3', slot: 'other00001' }))).toEqual({ set: [['slotcloud1', 't3']], remove: [] })
})

test('an older session that learns its user moves the open key and drops a duplicate', () => {
  const legacy = parseAccounts(null, {}, JSON.stringify({ server: cloud.server, token: 'old' }), null, 'legacyslot1')
  const withDuplicate = { list: [cloud, ...legacy.list], active: legacy.active }
  const next = updateAccount(withDuplicate, legacy.active!, { userId: 'u1', name: 'Ada' })
  expect(next.list).toEqual([{ server: cloud.server, token: 'old', slot: 'legacyslot1', userId: 'u1', name: 'Ada' }])
  expect(next.active).toBe(accountKey(cloud))
  // the duplicate's token goes from the keychain
  expect(tokenChanges(withDuplicate, next).remove).toEqual(['slotcloud1'])
})

const access = { clientId: 'id.access', clientSecret: 'cf-secret' }
const storedAccess = JSON.stringify(access)

test('the stored list holds no service token; it is read from the keychain by its slot', () => {
  const accounts = addAccount(addAccount(NO_ACCOUNTS, cloud), { ...own, access })
  const raw = serializeAccounts(accounts)
  expect(raw).not.toContain('id.access')
  expect(raw).not.toContain('cf-secret')
  expect(parseAccounts(raw, { slotcloud1: 't1', slotown001: 't2' }, null, null, undefined, { slotown001: storedAccess })).toEqual(accounts)
  // a broken stored service token reads as none, and the account stays
  expect(parseAccounts(raw, { slotcloud1: 't1', slotown001: 't2' }, null, null, undefined, { slotown001: '{"clientId":"x"}' }).list[1]).toEqual(own)
  expect(parseAccess('{')).toBeUndefined()
})

test('the keychain stores a new service token and deletes it with its account or a sign-in without one', () => {
  const one = addAccount(NO_ACCOUNTS, { ...own, access })
  expect(accessChanges(NO_ACCOUNTS, one)).toEqual({ set: [['slotown001', storedAccess]], remove: [] })
  expect(accessChanges(one, updateAccount(one, accountKey(own), { workspaceId: 'w2' }))).toEqual({ set: [], remove: [] })
  expect(accessChanges(one, removeAccount(one, accountKey(own)))).toEqual({ set: [], remove: ['slotown001'] })
  // the same user signs in again without a service token: the old one goes, the slot stays
  const again = addAccount(one, { ...own, token: 't3', slot: 'other00001' })
  expect(again.list[0]?.slot).toBe('slotown001')
  expect(accessChanges(one, again)).toEqual({ set: [], remove: ['slotown001'] })
  // a changed service token is stored again
  const rotated = addAccount(one, { ...own, access: { ...access, clientSecret: 'new' } })
  expect(accessChanges(one, rotated).set).toEqual([['slotown001', JSON.stringify({ ...access, clientSecret: 'new' })]])
})

test('sends the service token only when the account has one', () => {
  expect(sessionHeaders({ token: 't' })).toEqual({ Authorization: 'Bearer t' })
  expect(sessionHeaders({ token: 't', access })).toEqual({
    Authorization: 'Bearer t',
    'CF-Access-Client-Id': 'id.access',
    'CF-Access-Client-Secret': 'cf-secret',
    'X-Orbit-No-Redirect': '1',
  })
})
