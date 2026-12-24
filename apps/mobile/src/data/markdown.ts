import { mailtoHref, splitEmails } from '@orbit/editor/emailLinks'

/**
 * Markdown (task descriptions, comments, chat) to readable plain text: paragraphs and list bullets stay, the markup
 * goes. Code keeps its text as written. `urls` keeps a link's address after its label (`Docs (https://…)`), for text
 * that leaves Orbit (Copy text).
 */
export function markdownToText(markdown: string, { urls = false }: { urls?: boolean } = {}): string {
  const out: string[] = []
  let inFence = false
  for (const line of markdown.replace(/\r\n?/g, '\n').split('\n')) {
    if (/^\s*(```|~~~)/.test(line)) {
      inFence = !inFence
      continue
    }
    if (inFence) {
      out.push(line)
      continue
    }
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) {
      out.push('')
      continue
    }
    out.push(inline(block(line), urls))
  }
  return out
    .join('\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

function block(line: string): string {
  const heading = /^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$/.exec(line)
  if (heading) return heading[1]!
  const quote = /^\s*>\s?(.*)$/.exec(line)
  if (quote) return block(quote[1]!)
  const task = /^(\s*)[-*+]\s+\[([ xX])\]\s+(.*)$/.exec(line)
  if (task) return `${task[1]}${task[2] === ' ' ? '☐' : '☑'} ${task[3]}`
  const bullet = /^(\s*)[-*+]\s+(.*)$/.exec(line)
  if (bullet) return `${bullet[1]}• ${bullet[2]}`
  return line
}

function inline(text: string, urls: boolean): string {
  // Code spans first, so nothing inside them is read as markup.
  return text
    .split(/(`[^`]+`)/)
    .map((part, index) =>
      index % 2 === 1
        ? part.slice(1, -1)
        : part
            .replace(/!\[([^\]]*)\]\([^)]*\)/g, (_match, alt: string) => alt || 'Image')
            .replace(/\[([^\]]+)\]\(([^)\s]*)[^)]*\)/g, (_match, label: string, url: string) => (urls && url && url !== label && !url.startsWith('/') ? `${label} (${url})` : label))
            .replace(/<((?:https?|mailto):[^>\s]+)>/g, '$1')
            .replace(/(\*\*|__)(?=\S)(.+?)(?<=\S)\1/g, '$2')
            .replace(/~~(?=\S)(.+?)(?<=\S)~~/g, '$1')
            .replace(/(^|[^\w*])\*(?=\S)(.+?)(?<=\S)\*(?![\w*])/g, '$1$2')
            .replace(/(^|[^\w])_(?=\S)(.+?)(?<=\S)_(?!\w)/g, '$1$2'),
    )
    .join('')
}

/** A GFM table of a message: its cells as Markdown, and which columns align right (`--:`). */
export interface MarkdownTable {
  kind: 'table'
  header: string[]
  rows: string[][]
  right: boolean[]
}

function tableCells(line: string): string[] | null {
  if (!line.includes('|')) return null
  return line.trim().replace(/^\|/, '').replace(/\|$/, '').split(/(?<!\\)\|/).map((cell) => cell.trim().replace(/\\\|/g, '|'))
}

/** A run of inline text with its styles. `href` is an http(s) address, a root path (`/mail/t/<id>`), or the `mailto:` link of a bare `email`. */
export interface Span {
  text: string
  bold?: boolean
  italic?: boolean
  underline?: boolean
  strike?: boolean
  code?: boolean
  href?: string
  email?: string
}

/** A list line: its nesting depth (0 = top) and its marker (`•`, `3.`, `☐`, `☑`). */
export interface ListItem {
  depth: number
  marker: string
  spans: Span[]
}

/** A block of a shown message, as the web's `renderMarkdownBlocks` reads it. A table keeps its cells as Markdown. */
export type MarkdownBlock =
  | { kind: 'text'; spans: Span[] }
  | { kind: 'heading'; level: number; spans: Span[] }
  | { kind: 'subtext'; spans: Span[] }
  | { kind: 'list'; items: ListItem[] }
  | { kind: 'quote'; spans: Span[] }
  | { kind: 'code'; text: string }
  | { kind: 'rule' }
  | { kind: 'gap' }
  | MarkdownTable

/**
 * The web's chat tokens (`renderMarkdownText`), less spoilers, emoji and images, and with bare http(s) links. A labeled
 * link goes to http(s) or to a root path of this server (`[View email](/mail/t/<id>)`, as agents write it).
 */
const INLINE =
  /(\\[!-/:-@[-`{-~]|<https?:\/\/[^\s<>]+>|!\[[^\]\n]*\]\(https?:\/\/[^\s)]+\)|\[[^\]\n]+\]\((?:https?:\/\/|\/(?![/\\]))[^\s)]*\)|`[^`]+`|\*\*\*[^*]+?\*\*\*|\*\*(?!\*)(?:[^*]|\*(?!\*))+?\*\*|__(?!_)(?:[^_]|_(?!_))+?__|~~[^~]+?~~|\*[^*\s](?:[^*]|\*\*[^*]+?\*\*)*?\*(?!\*)|\*[^*\s][^*]*?\*|(?<!\w)_[^_\s][^_]*?_(?!\w)|https?:\/\/[^\s<>]+)/g

type Style = Omit<Span, 'text'>

const sameStyle = (a: Style, b: Style) =>
  a.bold === b.bold && a.italic === b.italic && a.underline === b.underline && a.strike === b.strike && a.code === b.code && a.href === b.href

/** One line of inline Markdown as styled runs. Markup that is not closed stays text. */
export function inlineSpans(text: string, style: Style = {}): Span[] {
  const spans: Span[] = []
  const add = (span: Span) => {
    if (!span.text) return
    const last = spans[spans.length - 1]
    if (last && sameStyle(last, span)) last.text += span.text
    else spans.push(span)
  }
  const plain = (value: string, extra: Style = {}) => add({ ...style, ...extra, text: value })
  // A bare email address links too (as on the web), but not inside a link's label.
  const words = (value: string) => {
    if (style.href) return plain(value)
    for (const run of splitEmails(value)) plain(run.text, run.email ? { href: mailtoHref(run.text) ?? undefined, email: run.text } : {})
  }
  const nested = (value: string, extra: Style) => inlineSpans(value, { ...style, ...extra }).forEach(add)
  // A new regex for each call: the calls nest, and a shared one would share its `lastIndex`.
  const pattern = new RegExp(INLINE.source, 'g')
  let last = 0
  for (let match = pattern.exec(text); match; match = pattern.exec(text)) {
    const token = match[0]
    words(text.slice(last, match.index))
    last = match.index + token.length
    if (token.startsWith('\\')) plain(token.slice(1))
    else if (token.startsWith('<')) plain(token.slice(1, -1), { href: token.slice(1, -1) })
    // The phone loads no image of a message text: its description stands in.
    else if (token.startsWith('![')) plain(/^!\[([^\]]*)\]/.exec(token)![1] || 'Image')
    else if (token.startsWith('[')) {
      const link = /^\[([^\]\n]+)\]\((.+)\)$/.exec(token)!
      nested(link[1]!, { href: link[2]! })
    } else if (token.startsWith('`')) plain(token.slice(1, -1), { code: true })
    else if (token.startsWith('***')) nested(token.slice(3, -3), { bold: true, italic: true })
    else if (token.startsWith('**')) nested(token.slice(2, -2), { bold: true })
    // In chat, `__text__` underlines, as on the web (Discord).
    else if (token.startsWith('__')) nested(token.slice(2, -2), { underline: true })
    else if (token.startsWith('~~')) nested(token.slice(2, -2), { strike: true })
    else if (token.startsWith('*') || token.startsWith('_')) nested(token.slice(1, -1), { italic: true })
    else {
      // A bare link ends before trailing punctuation, as on the web.
      const url = token.replace(/[.,!?;:)}\]]+$/, '')
      plain(url, { href: url })
      last = match.index + url.length
      pattern.lastIndex = last
    }
  }
  words(text.slice(last))
  return spans
}

/** Lines of inline Markdown, each parsed alone (as the web does), joined by line breaks. */
const lineSpans = (lines: string[]) => lines.flatMap((line, index) => (index === 0 ? inlineSpans(line) : [{ text: '\n' }, ...inlineSpans(line)]))

function listLine(line: string) {
  const match = /^([ \t]*)([-*+]|\d+[.)])\s+(.+)$/.exec(line)
  return match ? { indent: match[1]!.replace(/\t/g, '    ').length, number: /^\d/.test(match[2]!) ? parseInt(match[2]!, 10) : null, content: match[3]! } : null
}

const isSeparator = (cells: string[] | null, width: number) => cells !== null && cells.length === width && cells.every((cell) => /^:?-+:?$/.test(cell))

/**
 * A message's Markdown as blocks, with the web's rules: code fences, headings, GFM tables, rules, quotes (`>` and
 * `>>>`), `-# ` small text, nested bullet, numbered and check lists, and paragraphs. Blank lines inside a paragraph
 * stay; between other blocks they make one gap.
 */
export function markdownBlocks(text: string): MarkdownBlock[] {
  const lines = text.replace(/\r\n?/g, '\n').split('\n')
  const blocks: MarkdownBlock[] = []
  let paragraph: string[] = []
  const gap = () => {
    if (blocks.length > 0 && blocks[blocks.length - 1]!.kind !== 'gap') blocks.push({ kind: 'gap' })
  }
  const flush = () => {
    let end = paragraph.length
    while (end > 0 && paragraph[end - 1]!.trim() === '') end -= 1
    if (end > 0) blocks.push({ kind: 'text', spans: lineSpans(paragraph.slice(0, end)) })
    if (end < paragraph.length) gap()
    paragraph = []
  }
  let i = 0
  while (i < lines.length) {
    const line = lines[i]!
    const fence = /^```([A-Za-z0-9_-]+)?\s*(.*)$/.exec(line)
    const heading = /^(#{1,6})\s+(.+)$/.exec(line)
    const header = tableCells(line)
    const separator = tableCells(lines[i + 1] ?? '')
    const quote = /^>>>(?: (.*))?$/.exec(line) ?? (/^>\s?(.*)$/.test(line) ? [] : null)
    const subtext = /^-# (.+)$/.exec(line)
    if (line.trim() === '') {
      if (paragraph.length > 0) paragraph.push(line)
      else gap()
      i += 1
      continue
    }
    if (!fence && !heading && !(header && isSeparator(separator, header.length)) && !/^ {0,3}(?:(?:\*\s*){3,}|(?:-\s*){3,}|(?:_\s*){3,})$/.test(line) && !quote && !subtext && !listLine(line)) {
      paragraph.push(line)
      i += 1
      continue
    }
    flush()
    if (fence) {
      const first = fence[2] ?? ''
      const code: string[] = []
      i += 1
      if (first.endsWith('```')) code.push(first.slice(0, -3).trimEnd())
      else {
        if (first) code.push(first)
        while (i < lines.length && !lines[i]!.startsWith('```')) code.push(lines[i++]!)
        i += 1
      }
      blocks.push({ kind: 'code', text: code.join('\n') })
    } else if (heading) {
      blocks.push({ kind: 'heading', level: heading[1]!.length, spans: inlineSpans(heading[2]!) })
      i += 1
    } else if (header && separator && isSeparator(separator, header.length)) {
      const rows: string[][] = []
      i += 2
      for (let cells = tableCells(lines[i] ?? ''); cells; cells = tableCells(lines[++i] ?? '')) rows.push(header.map((_, index) => cells![index] ?? ''))
      blocks.push({ kind: 'table', header, rows, right: separator.map((cell) => cell.endsWith(':') && !cell.startsWith(':')) })
    } else if (quote && /^>>>/.test(line)) {
      // `>>>` quotes all that is left, as in Discord.
      blocks.push({ kind: 'quote', spans: lineSpans([...(quote[1] === undefined ? [] : [quote[1]!]), ...lines.slice(i + 1)]) })
      i = lines.length
    } else if (quote) {
      const quoted: string[] = []
      for (let item = /^>\s?(.*)$/.exec(lines[i] ?? ''); item; item = /^>\s?(.*)$/.exec(lines[++i] ?? '')) quoted.push(item[1]!)
      blocks.push({ kind: 'quote', spans: lineSpans(quoted) })
    } else if (subtext) {
      blocks.push({ kind: 'subtext', spans: inlineSpans(subtext[1]!) })
      i += 1
    } else if (listLine(line)) {
      blocks.push({ kind: 'list', items: listItems(lines, i, (next) => (i = next)) })
    } else {
      blocks.push({ kind: 'rule' })
      i += 1
    }
  }
  flush()
  while (blocks[blocks.length - 1]?.kind === 'gap') blocks.pop()
  return blocks
}

/** The list at `lines[start]`, also across blank lines before a further item. Numbers count on from a level's first one. */
function listItems(lines: string[], start: number, done: (next: number) => void): ListItem[] {
  const items: ListItem[] = []
  const indents: number[] = []
  const counters: (number | null)[] = []
  let i = start
  while (i < lines.length) {
    let next = i
    while (next < lines.length && lines[next]!.trim() === '') next += 1
    const item = listLine(lines[next] ?? '')
    if (!item) break
    i = next + 1
    while (indents.length > 0 && item.indent < indents[indents.length - 1]!) {
      indents.pop()
      counters.pop()
    }
    if (indents.length === 0 || item.indent > indents[indents.length - 1]!) {
      indents.push(item.indent)
      counters.push(null)
    }
    const depth = indents.length - 1
    const check = item.number === null ? /^\[([ xX])\](?:\s+|$)(.*)$/.exec(item.content) : null
    let marker = check ? (check[1] === ' ' ? '☐' : '☑') : '•'
    if (item.number !== null) {
      counters[depth] = counters[depth] === null ? item.number : counters[depth]! + 1
      marker = `${counters[depth]}.`
    } else counters[depth] = null
    items.push({ depth, marker, spans: inlineSpans(check ? check[2]! : item.content) })
  }
  done(i)
  return items
}
