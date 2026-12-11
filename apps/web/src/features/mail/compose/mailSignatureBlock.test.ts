import { expect, test } from 'bun:test'
import { BlockNoteEditor } from '@blocknote/core'
import { htmlToMailBlocks, isBlankDocument, mailBlocksToHtml, mailEditorSchema, signatureBlock, signatureBlockIndex, type MailBlock, type MailEditorInstance } from './mailEditorSchema'
import { cleanSignatureHtml, needsHtmlEditing } from './signatureHtml'

const editor = () => BlockNoteEditor.create({ schema: mailEditorSchema, _tiptapOptions: { injectCSS: false } }) as unknown as MailEditorInstance

const styled = '<table cellpadding="0"><tbody><tr><td style="color: #00796b; font-weight: bold">Erol Dusi</td></tr><tr><td><img src="https://cdn.test/logo.png" width="120"></td></tr></tbody></table>'

test('a signature is one block that keeps its HTML, in and out of a saved draft', () => {
  const blocks = [{ type: 'paragraph', content: 'Hi' }, { type: 'paragraph' }, signatureBlock(styled)] as unknown as MailBlock[]
  const html = mailBlocksToHtml(editor(), blocks)
  // BlockNote adds the prop as data-html; the server drops it
  expect(html).toContain('<div class="orbit-signature"')
  expect(html).toContain('style="color: #00796b; font-weight: bold"')
  expect(html).toContain('width="120"')

  // the draft opens again with the same signature block
  const parsed = htmlToMailBlocks(html)
  const index = signatureBlockIndex(parsed)
  expect(index).toBe(parsed.length - 1)
  expect((parsed[index] as { props: { html: string } }).props.html).toContain('color: #00796b')
  // a signature alone is something to send, but not writing
  expect(isBlankDocument([parsed[index]!])).toBe(false)
})

test('signature HTML shown in the app has no scripts or handlers', () => {
  const clean = cleanSignatureHtml('<p style="color:red" onclick="x()">Ann</p><img src=x onerror="alert(1)"><script>alert(1)</script><style>*{}</style>')
  expect(clean).toContain('style="color:red"')
  expect(clean).not.toContain('onclick')
  expect(clean).not.toContain('onerror')
  expect(clean).not.toContain('<script')
  expect(clean).not.toContain('<style')
})

test('a signature with a table, an image or colours is edited as HTML', () => {
  expect(needsHtmlEditing(styled)).toBe(true)
  expect(needsHtmlEditing('<p style="color: red">Ann</p>')).toBe(true)
  expect(needsHtmlEditing('<p><b>Ann</b><br>Manager</p>')).toBe(false)
})
