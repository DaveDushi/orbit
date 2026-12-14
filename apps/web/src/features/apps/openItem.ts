import type { MouseEvent } from 'react'
import { toast } from 'sonner'
import { type OpenPlan, openPlan } from '@orbit/api/apps'
import { desktopOpenApp, useDesktopApp } from '@/lib/desktopApp'

/** An app or bookmark as the sidebar opens it. `key` names its tab in the desktop app's browser panel. */
export interface OpenItem {
  key: string
  name: string
  url: string
  open_mode?: 'embed' | 'new_tab'
  frame?: 'allowed' | 'blocked' | 'unknown'
}

export const blockedNote = (name: string) => `${name} opens in a new tab: the site does not allow other sites to show it inside them.`

/**
 * How this person's Orbit opens an item, and the click that does it: the desktop app's panel, a new tab (with a note
 * when the site refuses frames), or the frame page (`frame`: the link navigates).
 */
export function useOpenItem(item: OpenItem): { plan: OpenPlan; onClick: (event: MouseEvent) => void } {
  const desktop = useDesktopApp()?.apps === true
  const plan = openPlan(item, desktop)
  const onClick = (event: MouseEvent) => {
    if (plan === 'desktop') {
      event.preventDefault()
      desktopOpenApp(item.key, item.name, item.url)
    } else if (plan === 'blocked') {
      event.preventDefault()
      window.open(item.url, '_blank', 'noopener,noreferrer')
      toast(blockedNote(item.name))
    }
  }
  return { plan, onClick }
}
