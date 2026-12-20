/**
 * Links to Orbit's web app (a push's `url`, or a link in a message such as an agent's `[View email](/mail/t/<id>)`) as
 * screens of this app. No React, so a Bun test checks the same functions.
 */
import { parsePullParam } from '@orbit/api/github'
import { mailRoute } from './mail'
import { pullRoute } from './pull-route'

/** A path of this server: root-relative, not `//host` (another server). */
const isRootPath = (href: string) => /^\/(?![/\\])/.test(href)

/**
 * The app screen for a path of the web app (`/mail/t/<id>?workspace=…`): a conversation or a thread reply in it, a mail
 * thread or folder, a task, a task view, a doc, a Drive folder, Activity and some settings. Null when the app has no
 * screen for it.
 */
export function appRoute(url: string): string | null {
  if (!isRootPath(url)) return null
  const [path = '', query = ''] = url.split('#')[0]!.split('?')
  const params = new URLSearchParams(query)
  const parts = path.split('/').filter(Boolean)
  const id = (value: string | undefined) => (value && /^[\w-]+$/.test(value) ? value : null)
  if (parts.length === 0) return '/'
  const [area, first, second, third] = parts
  switch (area) {
    case 'chat': {
      if (parts.length === 1) return '/chat'
      if (parts.length === 2 && (first === 'unreads' || first === 'threads')) return `/chat/${first}`
      const conversation = id(first)
      if (!conversation) return null
      // `/chat/<conversation>/thread/<message>`, or a push's `?thread=<message>`
      const thread = parts.length === 4 && second === 'thread' ? id(third) : parts.length === 2 ? id(params.get('thread') ?? undefined) : null
      if (thread) return `/chat/thread/${thread}`
      if (parts.length !== 2) return null
      // a new huddle: the conversation opens with its Join card
      return params.get('huddle') === 'join' ? `/chat/${conversation}?huddle=join` : `/chat/${conversation}`
    }
    case 'activity':
    case 'inbox': {
      if (parts.length !== 1) return null
      // a pull request notice (`?pr=owner/repo/n`) opens the pull request over the current tab
      const pull = parsePullParam(params.get('pr'))
      return pull ? pullRoute(pull) : '/activity'
    }
    // a mail push (`/mail/t/<thread>`) opens the thread; another mail path its folder
    case 'mail':
      try {
        return mailRoute(parts.slice(1).map(decodeURIComponent))
      } catch {
        return null
      }
    case 'tasks':
      if (parts.length === 1) return '/tasks'
      if (parts.length === 2) return id(first) ? `/tasks/${first}` : null
      if (parts.length === 4 && first === 'projects' && third === 'pulls' && id(second)) return `/tasks/project/${second}/pulls`
      return null
    case 'tasks-trash':
      return parts.length === 1 ? '/tasks/trash' : null
    case 'views':
      if (parts.length === 1) return '/tasks/views'
      if (parts.length === 2) return id(first) ? `/tasks/views/${first}` : null
      return parts.length === 3 && id(second) ? `/tasks/${second}` : null
    case 'docs':
    case 'drive':
      if (parts.length === 1) return `/${area}`
      if (parts.length === 2 && first === 'trash') return `/${area}/trash`
      return parts.length === 2 && id(first) ? `/${area}/${first}` : null
  }
  if (path === '/profile/notifications') return '/settings/notifications'
  if (path === '/profile/github') return '/settings/github-account'
  // a status change of the user's own suggestion
  if (path === '/profile/suggestions') return '/settings/suggestions'
  // a member's suggestion that waits for an installation admin's approval
  if (path === '/admin/feedback') return '/settings/admin/feedback'
  return null
}

export type LinkTarget = { kind: 'app'; route: string } | { kind: 'web'; url: string }

/**
 * What a tap on a link in a text opens. A link to this server (root-relative, or an absolute link to `server`) opens
 * its app screen, else that page of the web app in the in-app browser. Another http(s) link opens in the in-app
 * browser. Any other scheme (`javascript:`, `data:`…) is null: no link.
 */
export function linkTarget(href: string, server: string): LinkTarget | null {
  const origin = server.replace(/\/+$/, '')
  let path: string | null = null
  if (isRootPath(href)) path = href
  else if (/^https?:\/\//i.test(href)) {
    const rest = href.toLowerCase().startsWith(origin.toLowerCase()) ? href.slice(origin.length) : null
    if (rest === '') path = '/'
    else if (rest !== null && /^[/?#]/.test(rest)) path = rest.startsWith('/') ? rest : `/${rest}`
    else return { kind: 'web', url: href }
  } else return null
  const route = appRoute(path)
  return route ? { kind: 'app', route } : { kind: 'web', url: `${origin}${path}` }
}
