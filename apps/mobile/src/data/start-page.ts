/** The pages the app can open on (upstream 5de2f9fe): the same list as the web's `features/home/startPage.ts`, saved
 *  in the person's Home layout. No React. */
export const START_PAGES = ['home', 'tasks', 'docs', 'chat', 'mail', 'inbox'] as const
export type StartPage = (typeof START_PAGES)[number]

export const START_PAGE_LABELS: Record<StartPage, string> = {
  home: 'Home',
  tasks: 'Tasks',
  docs: 'Docs',
  chat: 'Chat',
  mail: 'Mail',
  inbox: 'Activity',
}

export const START_PATHS: Record<StartPage, string> = { home: '/', tasks: '/tasks', docs: '/docs', chat: '/chat', mail: '/mail', inbox: '/activity' }

/** The page to open on: this device's choice when it has one, else the user's. A page this app cannot open is Home. */
export function startPageOf(device: string | null, saved: string | undefined, available: readonly StartPage[]): StartPage {
  const choice = device ?? saved ?? 'home'
  return available.find((page) => page === choice) ?? 'home'
}
