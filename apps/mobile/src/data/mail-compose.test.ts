import { expect, test } from 'bun:test'

import type { MailDraft, MailFromAddress } from '@orbit/api/generated/types.gen'

import { commitTyped, draftChange, htmlToText, initialFields, isUntouched, isValidAddress, preSendWarnings, recipientSummary, sendLaterChoices, serverFields, splitRecipients, splitSignature, swapSignature, textToHtml } from './mail-compose'

const draft = (fields: Partial<MailDraft> = {}): MailDraft => ({
  id: 'd1',
  mailbox_id: 'm1',
  mode: 'new',
  from_address_id: 'a1',
  to: [],
  cc: [],
  bcc: [],
  subject: '',
  body_html: '',
  files: [],
  version: 1,
  created_at: '2026-11-20T10:00:00Z',
  updated_at: '2026-11-20T10:00:00Z',
  ...fields,
})
const address = (id: string, signature: string | null): MailFromAddress => ({ address_id: id, address: `${id}@orbit.test`, display_name: id, mailbox_id: 'm1', ready: 'ready', signature_html: signature })

test('plain text becomes paragraphs and line breaks, with HTML escaped', () => {
  expect(textToHtml('Hi Ana,\n\nThe <b>plan</b> & "dates":\nMonday\nTuesday\n\n\n-- \nBob')).toBe(
    '<p>Hi Ana,</p><p>The &lt;b&gt;plan&lt;/b&gt; &amp; &quot;dates&quot;:<br>Monday<br>Tuesday</p><p>-- <br>Bob</p>',
  )
  expect(textToHtml('')).toBe('')
  expect(textToHtml('\n\n  \n')).toBe('')
  expect(textToHtml('a\r\nb')).toBe('<p>a<br>b</p>')
})

test('mail HTML reads back as the text it was written from', () => {
  const text = 'Hi Ana,\n\nThe <b>plan</b> & "dates":\nMonday'
  expect(htmlToText(textToHtml(text))).toBe(text)
  expect(htmlToText('<div>One</div><div>Two<br/>three</div><ul><li>a</li><li>b</li></ul><p>&#169; &#x41; &nbsp;x</p>')).toBe('One\n\nTwo\nthree\n\n• a\n• b\n\n© A  x')
  expect(htmlToText('<style>p{color:red}</style><p>x</p>')).toBe('x')
})

test('recipients split like a paste and keep the address of Name <address>', () => {
  expect(splitRecipients('Ana <ana@x.test>, bob@y.test; "Lee, Kim" <lee@z.test>\ncat@w.test dan@v.test')).toEqual(['ana@x.test', 'bob@y.test', 'lee@z.test', 'cat@w.test', 'dan@v.test'])
  expect(commitTyped(['ana@x.test'], 'ANA@x.test, eve@x.test')).toEqual(['ana@x.test', 'eve@x.test'])
  expect(isValidAddress('ana@x.test')).toBe(true)
  expect(isValidAddress('ana@localhost')).toBe(false)
  expect(isValidAddress('a%b@x.test')).toBe(false)
  expect(isValidAddress('Ana <ana@x.test>')).toBe(false)
  expect(recipientSummary(['ana@x.test'], ['b@x.test'], [])).toBe('To ana@x.test +1')
  expect(recipientSummary([], [], [])).toBe('No recipients')
})

test('the first Send warns in the web order; suppressed recipients are named', () => {
  const base = { text: 'See the attached file', subject: '', fileCount: 0, mode: 'reply_all', to: [] as string[], cc: [] as string[], bcc: [] as string[], threadAddresses: ['ana@orbit.test'], workspaceDomains: ['orbit.test'], suppressed: [] }
  expect(preSendWarnings({ ...base, to: ['ana@orbit.test', 'out@else.test'], suppressed: [{ address: 'OUT@else.test', reason: 'hard_bounce', since: '2026-11-01T00:00:00Z' }] })).toEqual([
    'You mention an attachment, but no file is attached.',
    'The subject is empty.',
    'out@else.test is outside the workspace. This thread had only workspace addresses.',
    'out@else.test: the address does not take mail. Orbit will skip it.',
  ])
  const many = Array.from({ length: 11 }, (_, index) => `p${index}@orbit.test`)
  expect(preSendWarnings({ ...base, text: 'Hi {name}', subject: 'Plan', to: many })).toEqual(['{name} is still a placeholder.', 'Reply all goes to 11 people.'])
  expect(preSendWarnings({ ...base, text: 'Hi', subject: 'Plan', mode: 'new', threadAddresses: null, to: ['x@else.test'] })).toEqual([])
})

test('a new draft gets the styled signature block; a written one keeps its own', () => {
  const styled = '<table><tr><td style="color:#f2458f">Bob</td></tr></table>'
  const addresses = [address('a1', styled)]
  expect(initialFields(draft(), addresses)).toMatchObject({ body: '', signature: styled })
  expect(initialFields(draft({ body_html: '<p>Hello</p>' }), addresses)).toMatchObject({ body: 'Hello', signature: null })
  // a saved draft opens with the signature it has, not the address's newer one
  expect(initialFields(draft({ body_html: '<p>Hi</p><div class="orbit-signature"><p>Old</p></div>' }), addresses)).toMatchObject({ body: 'Hi', signature: '<p>Old</p>' })
})

test('the signature block is cut off the end of a draft, nested blocks and all', () => {
  expect(splitSignature('<p>Hi</p><div class="orbit-signature"><div><b>Bob</b></div></div>')).toEqual({ body: '<p>Hi</p>', signature: '<div><b>Bob</b></div>' })
  expect(splitSignature('<p>Hi</p>')).toEqual({ body: '<p>Hi</p>', signature: null })
  // a block that does not end the draft is text, not the signature
  expect(splitSignature('<div class="orbit-signature">Bob</div><p>PS</p>').signature).toBeNull()
})

test('the signature follows the From address unless the user changed or removed it', () => {
  const one = address('a1', '<p>Bob</p>')
  const two = address('a2', '<p>Support team</p>')
  expect(swapSignature('<p>Bob</p>', one, two)).toBe('<p>Support team</p>')
  expect(swapSignature('<p>Bob, edited</p>', one, two)).toBe('<p>Bob, edited</p>')
  expect(swapSignature('<p>Bob</p>', one, address('a3', null))).toBeNull()
  expect(swapSignature(null, one, two)).toBeNull()
})

test('a save sends only what changed; an untouched new draft can go', () => {
  const opened = initialFields(draft(), [address('a1', '<p>Bob</p>')])
  const saved = serverFields(draft())
  expect(draftChange(saved, opened)).toEqual({ body_html: '<div class="orbit-signature"><p>Bob</p></div>' })
  expect(draftChange(saved, { ...saved, to: ['ana@x.test'], subject: 'Hi' })).toEqual({ to: ['ana@x.test'], subject: 'Hi' })
  expect(draftChange(opened, { ...opened, body: 'Hello\n\nBye' })).toEqual({ body_html: '<p>Hello</p><p>Bye</p><div class="orbit-signature"><p>Bob</p></div>' })
  expect(isUntouched(draft(), opened, opened)).toBe(true)
  expect(isUntouched(draft(), opened, { ...opened, subject: 'Hi' })).toBe(false)
  expect(isUntouched(draft({ version: 2 }), opened, opened)).toBe(false)
})

test('a body written elsewhere keeps its formatting while only the signature changes', () => {
  const opened = serverFields(draft({ body_html: '<p><b>Bold</b> text</p><div class="orbit-signature">Bob</div>' }))
  expect(draftChange(opened, { ...opened, signature: null })).toEqual({ body_html: '<p><b>Bold</b> text</p>' })
})

test('send later offers future times in local time', () => {
  // a Sunday afternoon: tomorrow is Monday, and Monday morning is the same day
  const now = new Date(2026, 11, 13, 15, 20)
  const choices = sendLaterChoices(now)
  expect(choices.map((choice) => choice.key)).toEqual(['hour', 'tomorrow', 'monday'])
  expect(choices[0]!.at.getHours()).toBe(16)
  expect(choices[1]!.at).toEqual(new Date(2026, 11, 14, 8, 0))
  expect(choices[2]!.at).toEqual(new Date(2026, 11, 14, 8, 0))
  // on a Monday, Monday morning is the next week's
  expect(sendLaterChoices(new Date(2026, 11, 14, 9, 0))[2]!.at).toEqual(new Date(2026, 11, 21, 8, 0))
  for (const choice of choices) expect(choice.at.getTime()).toBeGreaterThan(now.getTime())
})

test('after a save, a signature change sends the body the server has now', () => {
  const opened = serverFields(draft({ body_html: '<p>Old</p><div class="orbit-signature">Bob</div>' }))
  // the screen saved "New" text: the server copy is now that body
  const saved = { ...opened, body: 'New', bodyHtml: '<p>New</p>' }
  expect(draftChange(saved, { ...saved, signature: null })).toEqual({ body_html: '<p>New</p>' })
})
