/** Pure rules of Suggest a change, shared by its views (and tested without a DOM). */
import type { ImprovementRequest } from '@orbit/api/improvements'

/** The first image of a paste (a screenshot copied to the clipboard), or null. */
export function pastedImage(items: ArrayLike<{ kind: string; type: string; getAsFile: () => File | null }>): File | null {
  for (const item of Array.from(items)) {
    if (item.kind === 'file' && item.type.startsWith('image/')) return item.getAsFile()
  }
  return null
}

/** The requests that wait for an installation admin come first, then the others; each group newest first (the
 *  server's order). */
export function adminOrder(requests: readonly ImprovementRequest[]): ImprovementRequest[] {
  return [...requests.filter((request) => request.status === 'pending_approval'), ...requests.filter((request) => request.status !== 'pending_approval')]
}

/** Whether the author may still take a request back: before the agent picked it up. */
export function mayWithdraw(request: Pick<ImprovementRequest, 'status'>): boolean {
  return request.status === 'pending_approval' || request.status === 'new'
}
