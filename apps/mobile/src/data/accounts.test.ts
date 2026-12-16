import { expect, test } from 'bun:test'

import { accountKey, activeAccount, addAccount, NO_ACCOUNTS, parseAccounts, removeAccount, serializeAccounts, storedSlots, tokenChanges, updateAccount } from './accounts'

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
