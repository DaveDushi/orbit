import { useEffect, useSyncExternalStore } from 'react'

/**
 * How the Ask bar shows: the full `bar`, a small round `button` at the bottom right (the person collapsed it), or
 * `hidden` while something else uses the bottom of the page (a mail composer, the task selection bar, uploads) or
 * the person types in another field. Mod+J (`peek`) shows the bar over all that until it loses the focus.
 */
export type AskBarMode = 'bar' | 'button' | 'hidden'

export function askBarMode({ collapsed, covered, peek }: { collapsed: boolean; covered: boolean; peek: boolean }): AskBarMode {
  if (peek) return 'bar'
  if (covered) return 'hidden'
  return collapsed ? 'button' : 'bar'
}

/** `--ask-bar-space`: the bar's height, its 16px offset from the bottom and an 8px gap above it. */
export const askBarSpace = (height: number) => `${Math.ceil(height) + 24}px`

/** Text fields where typing makes the bar step aside: text inputs, text areas and rich text editors. */
export function isTextField(element: Element | null): boolean {
  if (!element) return false
  if (element.tagName === 'TEXTAREA') return true
  if (element.tagName === 'INPUT') return TEXT_INPUTS.has((element as HTMLInputElement).type)
  return (element as HTMLElement).isContentEditable === true
}

const TEXT_INPUTS = new Set(['text', 'search', 'email', 'url', 'tel', 'password', 'number'])

// The parts of the page that use its bottom edge now; the bar hides while there is one.
let covers = 0
const listeners = new Set<() => void>()

function changeCovers(delta: number) {
  covers += delta
  for (const listener of listeners) listener()
}

const subscribe = (listener: () => void) => {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

/** Hides the Ask bar while `active`: for a part that sits at the bottom of the page (composers, action bars). */
export function useAskBarCover(active: boolean) {
  useEffect(() => {
    if (!active) return
    changeCovers(1)
    return () => changeCovers(-1)
  }, [active])
}

export const useAskBarCovered = () => useSyncExternalStore(subscribe, () => covers > 0)

/** The person's choice to collapse the bar to its round button, kept in this browser per person. */
export const collapsedKey = (userId: string) => `orbit:ask_bar_collapsed:${userId}`
