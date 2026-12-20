// The markdown renderer (plain functions, no hooks) needs to push routes when a channel
// mention or an in-app link is clicked. App mounts the router's navigate function here.
let navigateFn: ((to: string) => void) | null = null

export function setAppNavigate(fn: (to: string) => void) {
  navigateFn = fn
}

export function appNavigate(to: string) {
  if (navigateFn) navigateFn(to)
  else window.location.assign(to)
}

// The mail dock mounts its "new message to" here while the user has a mailbox; email links in text use it.
let composeFn: ((to: string) => void) | null = null

export function setEmailCompose(fn: ((to: string) => void) | null) {
  composeFn = fn
}

/** Opens a new Orbit Mail message to `to`. False when the user has no mailbox here (the link's `mailto:` then opens). */
export function composeEmail(to: string): boolean {
  if (!composeFn) return false
  composeFn(to)
  return true
}

/**
 * The in-app path of a link to this app: a root-relative path (`/mail/t/<id>`, as agents write) or a same-origin URL.
 * Null for any other link (`//host` is another server).
 */
export function internalPath(url: string): string | null {
  if (/^\/(?![/\\])/.test(url)) return url
  const origin = window.location.origin
  return url.startsWith(`${origin}/`) ? url.slice(origin.length) : null
}

/** A plain left click (no modifier asks for a new tab or window). */
export function isPlainClick(event: { button: number; metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean }): boolean {
  return event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey
}
