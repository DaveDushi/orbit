/**
 * Mentions in a text field, as on the web (`features/chat/lib/mentionTokens.ts`, `lib/useMentionAutocomplete.ts`):
 * the field shows `@Ada Lovelace` and `#general`. A chat body stores `<@id>` and `<#id>`, a task comment sends the
 * mentioned ids with its markdown, a page comment holds `mention` nodes, so the server notifies the person. No React,
 * so the tests drive it.
 */
import type { Person } from './chat'

/** Fenced and inline code: `@name` inside it is text, not a mention. */
const CODE = /(```[\s\S]*?```|`[^`\n]+`)/

const isBoundary = (char: string | undefined) => !char || /[\s.,!?;:()[\]{}"'`]/.test(char)

interface Candidate {
  /** The name in lower case. */
  label: string
  /** The length of the name as written: lower case can change the length of a string ("İ"). */
  length: number
  target: MentionTarget
}

/** What a typed mention names: a person, a conversation, or everyone (`@channel`, `@here`). */
export type MentionTarget = { kind: 'user'; id: string; name: string } | { kind: 'channel'; id: string; name: string } | { kind: 'global'; name: 'channel' | 'here' }

/** One mention in typed text: `[start, end)` holds the `@` or `#` and the name. */
export interface MentionMatch {
  start: number
  end: number
  target: MentionTarget
}

/** What `@…` and `#…` can match, longest name first so "Ann Lee" wins over "Ann". */
function candidates(people: readonly Person[], channels: readonly Person[]) {
  const byLength = (a: Candidate, b: Candidate) => b.label.length - a.label.length
  const everyone: Candidate[] = [
    { label: 'channel', length: 7, target: { kind: 'global', name: 'channel' } },
    { label: 'here', length: 4, target: { kind: 'global', name: 'here' } },
  ]
  const users = [
    ...everyone,
    ...people.map((person): Candidate => ({ label: person.name.toLowerCase(), length: person.name.length, target: { kind: 'user', id: person.id, name: person.name } })),
  ]
    .filter((item) => item.label)
    .sort(byLength)
  const rooms = channels
    .map((channel): Candidate => ({ label: channel.name.toLowerCase(), length: channel.name.length, target: { kind: 'channel', id: channel.id, name: channel.name } }))
    .filter((item) => item.label)
    .sort(byLength)
  return { users, rooms }
}

/**
 * Every `@Name`, `#name`, `@channel` and `@here` in typed text, in order. A name matches without regard to case, must
 * start after a word boundary and end at one, and the longest name wins ("@Ada Lovelace" before "@Ada"). Code is left
 * alone.
 */
export function findMentions(text: string, people: readonly Person[], channels: readonly Person[]): MentionMatch[] {
  const { users, rooms } = candidates(people, channels)
  const matches: MentionMatch[] = []
  let offset = 0
  text.split(CODE).forEach((part, partIndex) => {
    // `split` with a capturing group puts the code segments at the odd indexes
    if (partIndex % 2 === 0) {
      let index = 0
      while (index < part.length) {
        const char = part[index]
        const list = char === '@' ? users : char === '#' ? rooms : null
        const match =
          list && isBoundary(part[index - 1])
            ? list.find((item) => part.slice(index + 1, index + 1 + item.length).toLowerCase() === item.label && isBoundary(part[index + 1 + item.length]))
            : undefined
        if (match) {
          matches.push({ start: offset + index, end: offset + index + 1 + match.length, target: match.target })
          index += 1 + match.length
        } else {
          index += 1
        }
      }
    }
    offset += part.length
  })
  return matches
}

const token = (target: MentionTarget) => (target.kind === 'global' ? `<!${target.name}>` : target.kind === 'user' ? `<@${target.id}>` : `<#${target.id}>`)

/** Composer text to the stored chat body: `@Ada Lovelace` becomes `<@u1>`, `#general` `<#c1>`, `@here` `<!here>`. */
export function encodeMentions(text: string, people: readonly Person[], channels: readonly Person[]): string {
  let out = ''
  let cursor = 0
  for (const match of findMentions(text, people, channels)) {
    out += text.slice(cursor, match.start) + token(match.target)
    cursor = match.end
  }
  return out + text.slice(cursor)
}

/** The people a typed text names, each once, in order: a task comment sends them with its markdown, as the web does. */
export function mentionedUserIds(text: string, people: readonly Person[]): string[] {
  const ids: string[] = []
  for (const { target } of findMentions(text, people, [])) {
    if (target.kind === 'user' && !ids.includes(target.id)) ids.push(target.id)
  }
  return ids
}

/** One line of a page comment as BlockNote inline content: text runs, and a `mention` node for each `@Name`. */
export function mentionInlineContent(line: string, people: readonly Person[]): Record<string, unknown>[] {
  const content: Record<string, unknown>[] = []
  const text = (value: string) => {
    if (value) content.push({ type: 'text', text: value, styles: {} })
  }
  let cursor = 0
  for (const { start, end, target } of findMentions(line, people, [])) {
    if (target.kind !== 'user') continue
    text(line.slice(cursor, start))
    content.push({ type: 'mention', props: { userId: target.id, name: target.name } })
    cursor = end
  }
  text(line.slice(cursor))
  return content
}

/** `@…` or `#…` being typed just before the cursor. */
export interface MentionQuery {
  trigger: '@' | '#'
  /** Where the `@` or `#` is. */
  start: number
  /** The cursor. */
  end: number
  query: string
}

/**
 * The text after a trigger names a mention that is already complete: a known name, then white space, and no longer
 * name goes on with what follows ("#general f" is done; "@Ann L" may still become "@Ann Lee").
 */
function isFinishedMention(query: string, names: readonly string[]): boolean {
  const typed = query.toLowerCase()
  const lower = names.map((name) => name.toLowerCase()).filter(Boolean)
  return lower.some((name) => typed.startsWith(name) && /\s/.test(typed[name.length] ?? '')) && !lower.some((name) => name.startsWith(typed))
}

/**
 * The mention typed before `cursor`, as the web's `findMentionQuery`: the later `@` or `#`, at the start or after
 * white space, without a new line, and not a finished mention of `names`. `dismissed` is the place of a trigger that
 * was picked from: it stays closed while that trigger is the one before the cursor, and is forgotten (the returned
 * `dismissed` is null) once another trigger or none is.
 */
export function findMentionQuery(
  text: string,
  cursor: number,
  names: Partial<Record<'@' | '#', readonly string[]>>,
  dismissed: number | null,
): { query: MentionQuery | null; dismissed: number | null } {
  const before = text.slice(0, cursor)
  const start = Math.max(before.lastIndexOf('@'), before.lastIndexOf('#'))
  if (start === -1) return { query: null, dismissed: null }
  if (start === dismissed) return { query: null, dismissed }
  const trigger = before[start] as '@' | '#'
  const query = before.slice(start + 1)
  if ((start > 0 && !/\s/.test(before[start - 1]!)) || query.includes('\n') || query.length > 48 || isFinishedMention(query, names[trigger] ?? [])) {
    return { query: null, dismissed: null }
  }
  return { query: { trigger, start, end: cursor, query }, dismissed: null }
}

/** The mention typed before `cursor`: the later `@` or `#`, at the start or after white space, without a new line. */
export function mentionQueryAt(text: string, cursor: number): MentionQuery | null {
  return findMentionQuery(text, cursor, {}, null).query
}

export interface MentionSuggestion {
  id: string
  /** What goes into the field after the trigger. */
  name: string
  /** A second line: "everyone here" for `@channel`, "Agent" for an agent. */
  note?: string
  /** An agent (it keeps its avatar). */
  agent?: boolean
}

/** What the picker lists for a query: names that contain it (people, then `@channel`/`@here`), at most `limit`. */
export function mentionSuggestions(query: MentionQuery, people: readonly Person[], channels: readonly Person[], options: { everyone: boolean; limit?: number }): MentionSuggestion[] {
  const text = query.query.trim().toLowerCase()
  const all: MentionSuggestion[] =
    query.trigger === '#'
      ? channels.map((channel) => ({ id: channel.id, name: channel.name }))
      : [
          ...[...people].sort((a, b) => a.name.localeCompare(b.name)).map((person) => ({ id: person.id, name: person.name, ...(person.agent ? { note: 'Agent', agent: true } : {}) })),
          ...(options.everyone
            ? [
                { id: '!channel', name: 'channel', note: 'everyone here' },
                { id: '!here', name: 'here', note: 'everyone online' },
              ]
            : []),
        ]
  return all.filter((item) => item.name && (!text || item.name.toLowerCase().includes(text))).slice(0, options.limit ?? 6)
}

/** The text with the query replaced by the picked name and a space; the cursor goes after the space. */
export function insertMention(text: string, query: MentionQuery, name: string): { text: string; cursor: number } {
  const insertion = `${query.trigger}${name} `
  return { text: `${text.slice(0, query.start)}${insertion}${text.slice(query.end)}`, cursor: query.start + insertion.length }
}

/** Whether a body notifies a whole channel: `@channel` asks first in a big one, as on the web. */
export const notifiesEveryone = (body: string) => /<!(channel|here)>/.test(body)
