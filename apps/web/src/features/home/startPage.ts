import { useState } from 'react'

/** The pages Orbit can open on (upstream 5de2f9fe). Each app maps them to its own paths; the iPhone app has the same
 *  list in `apps/mobile/src/data/start-page.ts`. */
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

/** The page to open on: this device's choice when it has one, else the user's. A page this build cannot open is Home. */
export function startPageOf(device: string | null, saved: string | undefined, available: readonly StartPage[]): StartPage {
  const choice = device ?? saved ?? 'home'
  return available.find((page) => page === choice) ?? 'home'
}

/** Orbit opens on the start page once per page load, and only when it opens on Home (`/`): a link to another page,
 *  or a later click on Home, keeps the page. The shell marks the decision as soon as it shows another page. */
let decided = false

export const startPageDecided = () => decided

export function decideStartPage() {
  decided = true
}

const DEVICE_START_KEY = 'orbit:start-page'

function readDeviceStart(): string | null {
  try {
    return localStorage.getItem(DEVICE_START_KEY)
  } catch {
    return null
  }
}

/** This browser's own start page, which wins over the user's. `null` follows the user's choice. */
export function useDeviceStartPage() {
  const [device, setDevice] = useState(readDeviceStart)
  const set = (page: string | null) => {
    try {
      if (page === null) localStorage.removeItem(DEVICE_START_KEY)
      else localStorage.setItem(DEVICE_START_KEY, page)
    } catch {
      /* private mode: the choice lasts this page */
    }
    setDevice(page)
  }
  return [device, set] as const
}
