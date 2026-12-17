import { expect, test } from 'bun:test'
import { findMentionQuery, mixSuggestions, taskSearchText, type MentionSuggestion } from './useMentionAutocomplete'

const person = (id: string): MentionSuggestion => ({ id, label: id, username: '', kind: 'channel' })
const task = (id: string): MentionSuggestion => ({ id, label: id, username: id, kind: 'task' })
const ids = (list: MentionSuggestion[]) => list.map((item) => item.id)

test('taskSearchText searches a short query, the recent tasks for none, nothing for a heading or plain text', () => {
  expect(taskSearchText('login')).toBe('login')
  expect(taskSearchText('fix login bug')).toBe('fix login bug')
  expect(taskSearchText('')).toBe('')
  expect(taskSearchText(' Heading')).toBeNull()
  expect(taskSearchText('can you check this one please')).toBeNull()
})

test('mixSuggestions lists channels first, tasks first for an ID, and shares ten rows', () => {
  const people = Array.from({ length: 10 }, (_, index) => person(`p${index}`))
  const tasks = Array.from({ length: 8 }, (_, index) => task(`t${index}`))
  expect(ids(mixSuggestions(people, [], 'a'))).toHaveLength(10)
  const mixed = mixSuggestions(people, tasks, 'a')
  expect(ids(mixed)).toEqual(['p0', 'p1', 'p2', 'p3', 't0', 't1', 't2', 't3', 't4', 't5'])
  expect(ids(mixSuggestions(people.slice(0, 1), tasks, 'eng-1'))).toEqual(['t0', 't1', 't2', 't3', 't4', 't5', 't6', 't7', 'p0'])
  expect(ids(mixSuggestions(people, tasks.slice(0, 2), 'a'))).toEqual(['p0', 'p1', 'p2', 'p3', 'p4', 'p5', 'p6', 'p7', 't0', 't1'])
})

const names = { '@': ['Ann', 'Ann Lee', 'channel'], '#': ['rachel-david-ai', 'general'] }

/** Types `value` (the cursor at its end) after the earlier state, as the composer's onChange does. */
function typeAll(steps: string[], dismissed: number | null = null) {
  let found = { state: null as ReturnType<typeof findMentionQuery>['state'], dismissed }
  for (const value of steps) found = findMentionQuery(value, value.length, names, found.dismissed)
  return found
}

test('findMentionQuery opens at a word-start trigger, not inside a word or after a new line', () => {
  expect(findMentionQuery('check #rach', 11, names, null).state).toEqual({ start: 6, end: 11, query: 'rach', trigger: '#' })
  expect(findMentionQuery('mail@x', 6, names, null).state).toBeNull()
  expect(findMentionQuery('#a\nb', 4, names, null).state).toBeNull()
  // "#" is not a trigger where only people are offered
  expect(findMentionQuery('#gen', 4, { '@': ['Ann'] }, null).state).toBeNull()
})

test('findMentionQuery: after a pick, typed text, a space or a backspace into the chip keep the popup closed', () => {
  // the composer inserted "#rachel-david-ai " and remembers the trigger at 6
  const picked = 'check #rachel-david-ai '
  expect(typeAll([picked, `${picked}f`], 6).state).toBeNull()
  expect(typeAll([picked, `${picked} `], 6).state).toBeNull()
  expect(typeAll([picked, 'check #rachel-david-ai', 'check #rachel-david-a'], 6).state).toBeNull()
  // a new "#" later opens it again
  expect(typeAll([picked, `${picked}f`, `${picked}f #`, `${picked}f #ge`], 6).state).toEqual({ start: 25, end: 28, query: 'ge', trigger: '#' })
  // the picked "#" deleted and typed again opens it again
  expect(typeAll([picked, 'check ', 'check #'], 6).state).toEqual({ start: 6, end: 7, query: '', trigger: '#' })
})

test('findMentionQuery: Escape keeps that trigger closed while typing goes on', () => {
  expect(typeAll(['#ra', '#rac', '#rach x'], 0).state).toBeNull()
  expect(typeAll(['#ra', '#ra @'], 0).state).toEqual({ start: 4, end: 5, query: '', trigger: '@' })
})

test('findMentionQuery: a finished mention in text from elsewhere (a draft, an edit) does not open the popup', () => {
  expect(findMentionQuery('check #rachel-david-ai f', 24, names, null).state).toBeNull()
  expect(findMentionQuery('hi @channel thanks', 18, names, null).state).toBeNull()
  // a longer name can still follow: "@Ann L" may become "@Ann Lee"
  expect(findMentionQuery('@Ann L', 6, names, null).state).toEqual({ start: 0, end: 6, query: 'Ann L', trigger: '@' })
  // a task searched by its title after "#"
  expect(findMentionQuery('#zoom teachers', 14, names, null).state).toEqual({ start: 0, end: 14, query: 'zoom teachers', trigger: '#' })
})
