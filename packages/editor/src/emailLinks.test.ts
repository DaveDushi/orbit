import { describe, expect, test } from 'bun:test'
import { mailtoHref, splitEmails } from './emailLinks'

const emails = (text: string) => splitEmails(text).filter((run) => run.email).map((run) => run.text)

describe('splitEmails', () => {
  test('a message with only an address is one address run', () => {
    expect(splitEmails('product.team@mail.wellrox.com')).toEqual([{ text: 'product.team@mail.wellrox.com', email: true }])
  })

  test('keeps the text around the address, without trailing punctuation', () => {
    expect(splitEmails('Write to a@b.com.')).toEqual([{ text: 'Write to ' }, { text: 'a@b.com', email: true }, { text: '.' }])
    expect(emails('(a@b.com), x@y.io! z@w.org?')).toEqual(['a@b.com', 'x@y.io', 'z@w.org'])
    expect(emails('<a@b.com>; "c@d.co":')).toEqual(['a@b.com', 'c@d.co'])
  })

  test('uppercase, subdomains, plus tags and dashes', () => {
    expect(emails('David.Dushi+orbit@Mail.Sub.WellRox.COM and o-k_1%x@my-host.co.uk')).toEqual([
      'David.Dushi+orbit@Mail.Sub.WellRox.COM',
      'o-k_1%x@my-host.co.uk',
    ])
  })

  test('no address inside a URL', () => {
    expect(emails('https://user@host.com/path and http://x.io/a@b.com')).toEqual([])
    expect(splitEmails('see https://user@host.com now')).toEqual([{ text: 'see https://user@host.com now' }])
    expect(emails('https://x.io/a then a@b.com')).toEqual(['a@b.com'])
  })

  test('no address in mentions, paths or broken forms', () => {
    expect(emails('@david hi @team.lead')).toEqual([])
    expect(emails('a@b @b.com a@.com a@b.c a@b.c0m a@-b.com .a@b.com x/a@b.com a@b.com-x')).toEqual([])
  })

  test('text without an address is one run', () => {
    expect(splitEmails('hello world')).toEqual([{ text: 'hello world' }])
    expect(splitEmails('')).toEqual([])
  })
})

describe('mailtoHref', () => {
  test('encodes the local part', () => {
    expect(mailtoHref('product.team@mail.wellrox.com')).toBe('mailto:product.team@mail.wellrox.com')
    expect(mailtoHref('a+tag%1@b.com')).toBe('mailto:a%2Btag%251@b.com')
  })

  test('refuses anything that is not a strict address', () => {
    for (const value of ['javascript:alert(1)//a@b.com', 'a@b.com?bcc=x@y.com', 'a@b.com&cc=x@y.com', 'a b@c.com', 'a@b.com\nBcc: x@y.com', 'mailto:a@b.com', 'a@b', '', `${'a'.repeat(250)}@b.com`]) {
      expect(mailtoHref(value)).toBeNull()
    }
  })
})
