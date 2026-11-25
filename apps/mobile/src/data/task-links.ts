import { findTypedTaskIds } from '@orbit/api/taskIds'

import type { ProjectRecord, TaskRecord } from './orbit'

/** Marks around a task identifier in a shown message: private-use characters, so no typed text has them. */
const OPEN = ''
const CLOSE = ''
const MARKED = /([^]*)/

/**
 * A stored body with each task identifier of `keys` marked, as the web links them: not in code, URLs or markdown
 * links. An escaped one (`\ENG-12`) stays text and loses its backslash. The marks outlast mentions and markdown, so
 * the shown text can link them (`splitTaskIds`).
 */
export function markTaskIds(body: string, keys: readonly string[]): string {
  let out = ''
  let cursor = 0
  for (const id of findTypedTaskIds(body, keys)) {
    out += id.escaped ? body.slice(cursor, id.start) : `${body.slice(cursor, id.start)}${OPEN}${body.slice(id.start, id.end)}${CLOSE}`
    cursor = id.escaped ? id.start + 1 : id.end
  }
  return out + body.slice(cursor)
}

/** A marked text as parts: plain text, and task identifiers as typed (`eng-12`). */
export function splitTaskIds(text: string): { text: string; task: boolean }[] {
  return text
    .split(MARKED)
    .map((part, index) => ({ text: part, task: index % 2 === 1 }))
    .filter((part) => part.text !== '')
}

/** A marked text as plain text. */
export const unmarkTaskIds = (text: string) => text.replace(/[]/g, '')

/** The loaded task of an identifier (`eng-12`, in any case), or `undefined` when the list does not have it. */
export function loadedTask(identifier: string, tasks: readonly TaskRecord[], projects: readonly ProjectRecord[]): TaskRecord | undefined {
  const match = /^([A-Za-z0-9_]{1,20})-([1-9][0-9]{0,14})$/.exec(identifier.trim())
  if (!match) return undefined
  const project = projects.find((item) => item.key.toUpperCase() === match[1]!.toUpperCase())
  return project ? tasks.find((task) => task.project_id === project.id && task.number === Number(match[2])) : undefined
}
