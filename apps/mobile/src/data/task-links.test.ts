import { expect, test } from 'bun:test'
import { decodeMentions } from './chat'
import { markdownToText } from './markdown'
import type { ProjectRecord, TaskRecord } from './orbit'
import { loadedTask, markTaskIds, splitTaskIds, unmarkTaskIds } from './task-links'

const KEYS = ['GEN', 'OPS_2']
/** A body as a message row shows it: marked, mentions as names, markdown as plain text. */
const shown = (body: string) => splitTaskIds(markdownToText(decodeMentions(markTaskIds(body, KEYS), [{ id: 'u1', name: 'Ada' }], [])))

test('typed task identifiers of the workspace show as links, the rest as text', () => {
  expect(shown('GEN-32 and gen-33.')).toEqual([
    { text: 'GEN-32', task: true },
    { text: ' and ', task: false },
    { text: 'gen-33', task: true },
    { text: '.', task: false },
  ])
  expect(shown('**OPS_2-4** for <@u1>, not WEB-1')).toEqual([
    { text: 'OPS_2-4', task: true },
    { text: ' for @Ada, not WEB-1', task: false },
  ])
})

test('code, links and URLs stay text, and an escaped identifier loses its backslash', () => {
  expect(shown('`GEN-1` [GEN-2](https://x.test/GEN-3) https://x.test/GEN-4')).toEqual([{ text: 'GEN-1 GEN-2 https://x.test/GEN-4', task: false }])
  expect(shown('\\GEN-1 C:\\GEN-2')).toEqual([{ text: 'GEN-1 C:\\GEN-2', task: false }])
  expect(unmarkTaskIds(markTaskIds('see GEN-5', KEYS))).toBe('see GEN-5')
})

test('an identifier names the loaded task of its project and number, in any case', () => {
  const projects = [{ id: 'p1', key: 'GEN' }, { id: 'p2', key: 'OPS' }] as ProjectRecord[]
  const tasks = [
    { id: 't1', project_id: 'p1', number: 32 },
    { id: 't2', project_id: 'p2', number: 32 },
  ] as TaskRecord[]
  expect(loadedTask('gen-32', tasks, projects)?.id).toBe('t1')
  expect(loadedTask('OPS-32', tasks, projects)?.id).toBe('t2')
  expect(loadedTask('GEN-33', tasks, projects)).toBeUndefined()
  expect(loadedTask('WEB-32', tasks, projects)).toBeUndefined()
  expect(loadedTask('nonsense', tasks, projects)).toBeUndefined()
})
