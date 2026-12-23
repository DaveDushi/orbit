import { describe, expect, test } from 'bun:test'

import { decodeMentions } from './chat'
import { paragraphBlocks } from './docs'
import { encodeMentions, findMentionQuery, insertMention, mentionedUserIds, mentionQueryAt, mentionSuggestions } from './mentions'

const people = [
  { id: 'u1', name: 'Ada' },
  { id: 'u2', name: 'Ada Lovelace' },
  { id: 'u3', name: 'Bob' },
]
const channels = [{ id: 'c1', name: 'general' }]

describe('encodeMentions', () => {
  test('names become tokens, the longest name wins, case does not count', () => {
    expect(encodeMentions('hi @ada lovelace and @Bob, see #general', people, channels)).toBe('hi <@u2> and <@u3>, see <#c1>')
    expect(encodeMentions('@Ada!', people, channels)).toBe('<@u1>!')
  })

  test('@channel and @here are global mentions', () => {
    expect(encodeMentions('@channel and @here', people, channels)).toBe('<!channel> and <!here>')
  })

  test('a name inside a word or code stays text', () => {
    expect(encodeMentions('mail@Bob `@Bob` ```\n@Bob\n``` @Bobby', people, channels)).toBe('mail@Bob `@Bob` ```\n@Bob\n``` @Bobby')
  })

  test('decode then encode gives the stored body back (an edit keeps its mentions)', () => {
    const body = 'ping <@u2> in <#c1> <!here>'
    expect(encodeMentions(decodeMentions(body, people, channels), people, channels)).toBe(body)
  })
})

describe('mentionQueryAt', () => {
  test('the later trigger before the cursor, after white space only', () => {
    expect(mentionQueryAt('hi @ad', 6)).toEqual({ trigger: '@', start: 3, end: 6, query: 'ad' })
    expect(mentionQueryAt('#gen', 4)).toEqual({ trigger: '#', start: 0, end: 4, query: 'gen' })
    expect(mentionQueryAt('mail@x', 6)).toBeNull()
    expect(mentionQueryAt('@a\nb', 4)).toBeNull()
    expect(mentionQueryAt('no trigger', 10)).toBeNull()
  })
})

describe('mentionSuggestions and insertMention', () => {
  test('filters by name; @channel only where everyone may be named', () => {
    const query = mentionQueryAt('@ad', 3)!
    expect(mentionSuggestions(query, people, channels, { everyone: true }).map((item) => item.id)).toEqual(['u1', 'u2'])
    const all = mentionQueryAt('@', 1)!
    expect(mentionSuggestions(all, people, channels, { everyone: false, limit: 10 }).some((item) => item.id === '!channel')).toBe(false)
    expect(mentionSuggestions(mentionQueryAt('#g', 2)!, people, channels, { everyone: true }).map((item) => item.name)).toEqual(['general'])
  })

  test('marks agents (a doc comment that mentions one asks it)', () => {
    const withAgent = [...people, { id: 'donna', name: 'Donna', agent: true }]
    const found = mentionSuggestions(mentionQueryAt('@don', 4)!, withAgent, channels, { everyone: false })
    expect(found).toEqual([{ id: 'donna', name: 'Donna', note: 'Agent', agent: true }])
  })

  test('replaces the query and puts the cursor after the space', () => {
    expect(insertMention('hi @ad there', { trigger: '@', start: 3, end: 6, query: 'ad' }, 'Ada Lovelace')).toEqual({ text: 'hi @Ada Lovelace  there', cursor: 17 })
  })
})

describe('task and page comments', () => {
  test('a task comment names each mentioned person once, in order; @channel, code and unknown names are no person', () => {
    expect(mentionedUserIds('@Bob and @ada lovelace, @bob again, @channel `@Ada` @Nobody', people)).toEqual(['u3', 'u2'])
    expect(mentionedUserIds('no mentions', people)).toEqual([])
  })

  test('a page comment line holds a mention node for each @Name, between its text runs', () => {
    expect(paragraphBlocks('Hi @Ada Lovelace!\n@Bob', () => 'b', people).map((block) => block.content)).toEqual([
      [
        { type: 'text', text: 'Hi ', styles: {} },
        { type: 'mention', props: { userId: 'u2', name: 'Ada Lovelace' } },
        { type: 'text', text: '!', styles: {} },
      ],
      [{ type: 'mention', props: { userId: 'u3', name: 'Bob' } }],
    ])
    // without people (or for @here) the line stays text
    expect(paragraphBlocks('Hi @Ada @here', () => 'b')[0]!.content).toEqual([{ type: 'text', text: 'Hi @Ada @here', styles: {} }])
  })
})

describe('findMentionQuery', () => {
  const names = { '@': ['Ada', 'Ada Lovelace'], '#': ['general'] }
  const typeAll = (steps: string[], dismissed: number | null) => {
    let found: ReturnType<typeof findMentionQuery> = { query: null, dismissed }
    for (const value of steps) found = findMentionQuery(value, value.length, names, found.dismissed)
    return found.query
  }

  test('after a pick, typed text, a space or a backspace into the name keep the list closed; a new trigger opens it', () => {
    expect(typeAll(['hi #general ', 'hi #general f'], 3)).toBeNull()
    expect(typeAll(['hi #general ', 'hi #general  '], 3)).toBeNull()
    expect(typeAll(['hi #general ', 'hi #general', 'hi #genera'], 3)).toBeNull()
    expect(typeAll(['hi #general ', 'hi #general @', 'hi #general @Ad'], 3)).toEqual({ trigger: '@', start: 12, end: 15, query: 'Ad' })
    expect(typeAll(['hi #general ', 'hi ', 'hi #'], 3)).toEqual({ trigger: '#', start: 3, end: 4, query: '' })
  })

  test('a finished mention in a draft stays closed; a longer name can still follow', () => {
    expect(findMentionQuery('hi #general f', 13, names, null).query).toBeNull()
    expect(findMentionQuery('@Ada L', 6, names, null).query).toEqual({ trigger: '@', start: 0, end: 6, query: 'Ada L' })
  })
})
