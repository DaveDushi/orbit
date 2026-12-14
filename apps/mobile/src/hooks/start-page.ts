/** The app opens on the start page once per launch, and only when it opens on Home: a link or a notification that
 *  opens another page keeps that page, and a later tap on Home stays on Home (upstream 5de2f9fe). */
import { router, usePathname } from 'expo-router'
import { useEffect, useSyncExternalStore } from 'react'

import { START_PAGES, START_PATHS, startPageOf, type StartPage } from '../data/start-page'
import { storage } from '../storage'
import { useHomeLayout } from './home'
import { useMailEnabled } from './mail'

/** The start pages this app can open now. */
export function useStartChoices(): readonly StartPage[] {
  const mail = useMailEnabled()
  return START_PAGES.filter((page) => page !== 'mail' || mail)
}

let decided = false

/** Returns true while the launch on Home waits for the start page, or for the move to it: Home must not show then. */
export function useStartPage(enabled: boolean): boolean {
  const pathname = usePathname()
  const device = useDeviceStartPage()
  const layout = useHomeLayout()
  const choices = useStartChoices()
  const deciding = !decided && enabled && pathname === '/'
  // wait for this device's choice, then for the user's when the device has none
  const waiting = device === undefined || (device === null && layout.isPending)
  const start = deciding && !waiting ? startPageOf(device, layout.data?.start_page, choices) : 'home'
  useEffect(() => {
    if (decided) return
    if (!deciding) {
      decided = true
      return
    }
    if (waiting) return
    decided = true
    if (start !== 'home') router.replace(START_PATHS[start] as Parameters<typeof router.replace>[0])
  }, [deciding, waiting, start])
  return deciding && (waiting || start !== 'home')
}

const DEVICE_START_KEY = 'orbit.startPage'
/** `undefined` until the device storage is read; `null` follows the user's choice. */
let deviceStart: string | null | undefined
let reading = false
const listeners = new Set<() => void>()

const subscribe = (listener: () => void) => {
  listeners.add(listener)
  if (!reading) {
    reading = true
    void storage.get(DEVICE_START_KEY).then(
      (stored) => {
        if (deviceStart !== undefined) return // a choice made before the read ends wins
        deviceStart = stored
        listeners.forEach((each) => each())
      },
      () => {
        deviceStart ??= null
        listeners.forEach((each) => each())
      },
    )
  }
  return () => void listeners.delete(listener)
}

/** This device's own start page, which wins over the user's. */
export function useDeviceStartPage(): string | null | undefined {
  return useSyncExternalStore(subscribe, () => deviceStart)
}

export function setDeviceStartPage(page: string | null) {
  deviceStart = page
  listeners.forEach((each) => each())
  void (page === null ? storage.remove(DEVICE_START_KEY) : storage.set(DEVICE_START_KEY, page)).catch(() => {})
}
