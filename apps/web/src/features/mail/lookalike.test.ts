import { expect, test } from 'bun:test'
import { codeDigits, lookalikeOffer } from './lookalike'

const from = { name: 'David Dusi', address: 'ddusi@easytomanage.com' }

test('the named member adds the address; anyone else hides the banner for this sender', () => {
  expect(lookalikeOffer({ lookalike_member: 'David Dusi', lookalike_self: true, from })).toBe('add')
  expect(lookalikeOffer({ lookalike_member: 'David Dusi', lookalike_self: false, from })).toBe('hide')
})

test('no banner, or no sender address: nothing to offer', () => {
  expect(lookalikeOffer({ lookalike_member: null, lookalike_self: false, from })).toBeNull()
  expect(lookalikeOffer({ lookalike_member: 'David Dusi', lookalike_self: true, from: null })).toBeNull()
})

test('a pasted code keeps its 6 digits', () => {
  expect(codeDigits(' 123 456 ')).toBe('123456')
  expect(codeDigits('Code: 9876543')).toBe('987654')
})
