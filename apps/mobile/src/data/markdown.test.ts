import { expect, test } from 'bun:test'

import { inlineSpans, markdownBlocks, markdownToText } from './markdown'

test('keeps paragraphs and list structure, drops the markup', () => {
  const markdown = [
    '## Plan',
    '',
    'Ship **the importer** with _care_ and a [link](https://example.com).',
    '',
    '',
    '',
    '- first `snake_case` item',
    '  * nested ~~old~~',
    '- [ ] open',
    '- [x] done',
    '1. one',
    '> quoted *text*',
    '---',
    '```ts',
    'const **raw** = 1',
    '```',
    '![diagram](x.png) and file_name_here',
  ].join('\n')
  expect(markdownToText(markdown)).toBe(
    [
      'Plan',
      '',
      'Ship the importer with care and a link.',
      '',
      '• first snake_case item',
      '  • nested old',
      '☐ open',
      '☑ done',
      '1. one',
      'quoted text',
      '',
      'const **raw** = 1',
      'diagram and file_name_here',
    ].join('\n'),
  )
})

test('plain text passes through', () => {
  expect(markdownToText('A safe, idempotent development seed record.')).toBe('A safe, idempotent development seed record.')
})

test('copied text keeps link addresses; a bare or in-app link stays its label', () => {
  const markdown = 'See [the docs](https://example.com/a "Title"), [https://x.dev](https://x.dev), [mail](/mail/t/1) and <https://y.dev>.'
  expect(markdownToText(markdown, { urls: true })).toBe('See the docs (https://example.com/a), https://x.dev, mail and https://y.dev.')
  expect(markdownToText(markdown)).toBe('See the docs, https://x.dev, mail and https://y.dev.')
})

test('tables come apart from the text around them, with their cells and right-aligned columns', () => {
  const text = ['Open orders:', '', '| Order | Total |', '| --- | ---: |', '| **#SO-1** | 89.00 € |', '| #SO-2 |', 'Done.'].join('\n')
  expect(markdownBlocks(text)).toEqual([
    { kind: 'text', spans: [{ text: 'Open orders:' }] },
    { kind: 'gap' },
    { kind: 'table', header: ['Order', 'Total'], rows: [['**#SO-1**', '89.00 €'], ['#SO-2', '']], right: [false, true] },
    { kind: 'text', spans: [{ text: 'Done.' }] },
  ])
  expect(markdownBlocks('a | b\nno table here')).toEqual([{ kind: 'text', spans: [{ text: 'a | b' }, { text: '\n' }, { text: 'no table here' }] }])
  expect(markdownBlocks('')).toEqual([])
})

test('a GFM separator of one or two dashes per cell makes a table', () => {
  // An external agent's sales report (`|---|--:|--:|`) showed as raw text: the rule wanted 3+ dashes (2026-12-02).
  expect(markdownBlocks('| Day | Total |\n|---|--:|\n| Mon | 340 |')).toEqual([{ kind: 'table', header: ['Day', 'Total'], rows: [['Mon', '340']], right: [false, true] }])
  expect(markdownBlocks('| A | B |\n|-|:-:|')).toEqual([{ kind: 'table', header: ['A', 'B'], rows: [], right: [false, false] }])
  expect(markdownBlocks('| A | B |\n| x | - |')[0]!.kind).toBe('text')
})

test('inline Markdown becomes styled runs; unclosed markup and snake_case stay text', () => {
  expect(inlineSpans('**Sales** are *up* ~~down~~ `code_x` and __under__')).toEqual([
    { text: 'Sales', bold: true },
    { text: ' are ' },
    { text: 'up', italic: true },
    { text: ' ' },
    { text: 'down', strike: true },
    { text: ' ' },
    { text: 'code_x', code: true },
    { text: ' and ' },
    { text: 'under', underline: true },
  ])
  expect(inlineSpans('**bold _both_**')).toEqual([{ text: 'bold ', bold: true }, { text: 'both', bold: true, italic: true }])
  expect(inlineSpans('see [the **report**](https://x.test/r) or https://x.test/a.')).toEqual([
    { text: 'see ' },
    { text: 'the ', href: 'https://x.test/r' },
    { text: 'report', href: 'https://x.test/r', bold: true },
    { text: ' or ' },
    { text: 'https://x.test/a', href: 'https://x.test/a' },
    { text: '.' },
  ])
  expect(inlineSpans('file_name_here, 2 * 3 and **open')).toEqual([{ text: 'file_name_here, 2 * 3 and **open' }])
  expect(inlineSpans('\\*not italic\\*')).toEqual([{ text: '*not italic*' }])
  // Only http(s) links; an image shows its description.
  expect(inlineSpans('[x](javascript:alert(1)) ![chart](https://x.test/c.png)')).toEqual([{ text: '[x](javascript:alert(1)) chart' }])
  // An agent's in-app link is a root path; `//host` and other schemes stay text.
  expect(inlineSpans('[View email](/mail/t/01a2-b) [y](//evil.test/a) [z](data:text/html,a)')).toEqual([
    { text: 'View email', href: '/mail/t/01a2-b' },
    { text: ' [y](//evil.test/a) [z](data:text/html,a)' },
  ])
})

test('headings, quotes, code, rules and nested lists as blocks', () => {
  const text = [
    '# Daily report',
    '## Totals',
    '-# as of 9:00',
    '> quoted **line**',
    '> second',
    '```ts',
    'const **raw** = 1',
    '```',
    '---',
    '- [ ] open',
    '- [x] done',
    '  1. first',
    '  1. second',
    '',
    '- after a blank',
    'Closing words',
  ].join('\n')
  expect(markdownBlocks(text)).toEqual([
    { kind: 'heading', level: 1, spans: [{ text: 'Daily report' }] },
    { kind: 'heading', level: 2, spans: [{ text: 'Totals' }] },
    { kind: 'subtext', spans: [{ text: 'as of 9:00' }] },
    { kind: 'quote', spans: [{ text: 'quoted ' }, { text: 'line', bold: true }, { text: '\n' }, { text: 'second' }] },
    { kind: 'code', text: 'const **raw** = 1' },
    { kind: 'rule' },
    {
      kind: 'list',
      items: [
        { depth: 0, marker: '☐', spans: [{ text: 'open' }] },
        { depth: 0, marker: '☑', spans: [{ text: 'done' }] },
        { depth: 1, marker: '1.', spans: [{ text: 'first' }] },
        { depth: 1, marker: '2.', spans: [{ text: 'second' }] },
        { depth: 0, marker: '•', spans: [{ text: 'after a blank' }] },
      ],
    },
    { kind: 'text', spans: [{ text: 'Closing words' }] },
  ])
  expect(markdownBlocks('>>> all\nthe rest')).toEqual([{ kind: 'quote', spans: [{ text: 'all' }, { text: '\n' }, { text: 'the rest' }] }])
  expect(markdownBlocks('one\n\ntwo')).toEqual([{ kind: 'text', spans: [{ text: 'one' }, { text: '\n' }, { text: '\n' }, { text: 'two' }] }])
})

test('bare email addresses link to mailto:, but not in code, URLs or link labels', () => {
  expect(inlineSpans('product.team@mail.wellrox.com')).toEqual([
    { text: 'product.team@mail.wellrox.com', href: 'mailto:product.team@mail.wellrox.com', email: 'product.team@mail.wellrox.com' },
  ])
  expect(inlineSpans('to **A+b@X.io**, `c@d.com` https://u@h.com [e@f.com](https://x.test)')).toEqual([
    { text: 'to ' },
    { text: 'A+b@X.io', bold: true, href: 'mailto:A%2Bb@X.io', email: 'A+b@X.io' },
    { text: ', ' },
    { text: 'c@d.com', code: true },
    { text: ' ' },
    { text: 'https://u@h.com', href: 'https://u@h.com' },
    { text: ' ' },
    { text: 'e@f.com', href: 'https://x.test' },
  ])
})
