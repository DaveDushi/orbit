import { findTaskIds } from '@orbit/api/taskIds'
import { taskPath } from '@/lib/taskLinks'

export { findTaskIds, findTypedTaskIds, type TaskIdMatch } from '@orbit/api/taskIds'

/** The URL of the task an identifier names: an identifier shows as that URL does, as a chip and a card. */
export function taskIdUrl(identifier: string, origin: string): string {
  return `${origin}${taskPath({ id: identifier })}`
}

/**
 * A body with each task identifier as its task URL, for `extractLinkUrls` and `standaloneLinkUrls`: an identifier then
 * shares the cards and their limit with the URLs. Never shown and never stored. A space ends a URL that text follows.
 */
export function linkTaskIds(body: string, keys: readonly string[], origin: string): string {
  let out = ''
  let cursor = 0
  for (const id of findTaskIds(body, keys)) {
    out += `${body.slice(cursor, id.start)}${taskIdUrl(id.identifier, origin)}${/^\s?$/.test(body.charAt(id.end)) ? '' : ' '}`
    cursor = id.end
  }
  return out + body.slice(cursor)
}
